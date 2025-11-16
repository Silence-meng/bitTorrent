package peer

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"strconv"
	"time"
)

type Peer struct {
	IP   net.IP
	Port uint16
	ID   [20]byte // 可选的节点ID

	conn           net.Conn
	choked         bool
	interested     bool
	peerChoked     bool
	peerInterested bool

	// 用于发送和接收消息的channel
	outgoingMessages chan Message
	incomingMessages chan Message
	done             chan struct{}

	// 用于跟踪对方拥有的区块
	hasPieces map[uint32]bool
}

// Address 返回Peer的IP地址和端口号，格式为"IP:Port"
func (p *Peer) Address() string {
	return net.JoinHostPort(p.IP.String(), strconv.Itoa(int(p.Port)))
}

// 定义BitTorrent协议中的消息类型
const (
	MsgChoke         = 0
	MsgUnchoke       = 1
	MsgInterested    = 2
	MsgNotInterested = 3
	MsgHave          = 4
	MsgBitfield      = 5
	MsgRequest       = 6
	MsgPiece         = 7
	MsgCancel        = 8
	MsgKeepAlive     = 255
)

// Message 表示BitTorrent协议中的消息
type Message struct {
	ID      byte
	Payload []byte
}

// NewPeer 创建一个新的Peer实例
func NewPeer(ip net.IP, port uint16, peerID [20]byte) *Peer {
	return &Peer{
		IP:               ip,
		Port:             port,
		ID:               peerID,
		choked:           true,
		peerChoked:       true,
		hasPieces:        make(map[uint32]bool),
		outgoingMessages: make(chan Message, 64),
		incomingMessages: make(chan Message, 256),
		done:             make(chan struct{}),
	}
}

// HasPiece 检查对方是否拥有指定索引的区块
func (p *Peer) HasPiece(index uint32) bool {
	return p.hasPieces[index]
}

// SetHasPiece 更新对方拥有的区块信息
func (p *Peer) SetHasPiece(index uint32, has bool) {
	p.hasPieces[index] = has
}

// GetAvailablePieces 返回对方拥有的所有区块索引
func (p *Peer) GetAvailablePieces() []uint32 {
	var availablePieces []uint32
	for index, has := range p.hasPieces {
		if has {
			availablePieces = append(availablePieces, index)
		}
	}
	return availablePieces
}

// Connect 连接到对等节点并执行握手
func (p *Peer) Connect(infoHash [20]byte, peerID [20]byte) error {
	// 连接到Peer
	conn, err := net.DialTimeout("tcp", p.Address(), 5*time.Second)
	if err != nil {
		return fmt.Errorf("failed to connect to peer %s: %w", p.Address(), err)
	}
	p.conn = conn

	// 发送握手消息
	err = p.handshake(infoHash, peerID)
	if err != nil {
		closeErr := p.conn.Close()
		if closeErr != nil {
			return closeErr
		}
		return fmt.Errorf("handshake failed with peer %s: %w", p.Address(), err)
	}

	// 启动消息处理协程
	go p.handleMessages()
	go p.sendMessages()

	return nil
}

// handshake 执行BitTorrent协议的握手
func (p *Peer) handshake(infoHash [20]byte, peerID [20]byte) error {
	// 构建握手消息
	// 握手格式：<pstrlen><pstr><reserved><info_hash><peer_id>
	handshake := make([]byte, 68)
	handshake[0] = 19
	copy(handshake[1:20], []byte("BitTorrent protocol"))
	// [20:28] 保留位：启用扩展协议（BEP 10）
	handshake[25] = handshake[25] | 0x10
	copy(handshake[28:48], infoHash[:])
	copy(handshake[48:68], peerID[:])

	// 发送握手消息
	written, err := p.conn.Write(handshake)
	if err != nil {
		return fmt.Errorf("failed to send handshake to peer %s: %w", p.Address(), err)
	}
	if written != len(handshake) {
		return fmt.Errorf("failed to send complete handshake to peer %s: expected %d bytes, wrote %d", p.Address(), len(handshake), written)
	}

	// 读取对等节点的握手响应
	response := make([]byte, 68)
	_, err = io.ReadFull(p.conn, response)
	if err != nil {
		return fmt.Errorf("failed to read handshake response from peer %s: %w", p.Address(), err)
	}

	// 验证握手响应
	if response[0] != 19 {
		return fmt.Errorf("invalid pstrlen in handshake response from peer %s", p.Address())
	}
	if !bytes.Equal(response[1:20], []byte("BitTorrent protocol")) {
		return fmt.Errorf("invalid pstr in handshake response from peer %s", p.Address())
	}
	if !bytes.Equal(response[28:48], infoHash[:]) {
		return fmt.Errorf("invalid info_hash in handshake response from peer %s", p.Address())
	}

	// 保存对方的peer ID
	copy(p.ID[:], response[48:68])

	return nil
}

// handleMessages 处理从对等节点接收的消息
func (p *Peer) handleMessages() {
	for {
		select {
		case <-p.done:
			return
		default:
			msg, err := p.readMessage()
			if err != nil {
				p.Disconnect()
				return
			}
			// 处理接收到的消息
			p.handleMessage(msg)
		}
	}
}

// readMessage 从对等节点读取消息
func (p *Peer) readMessage() (Message, error) {
	// 读取消息长度前缀（4字节）
	lengthBuf := make([]byte, 4)
	_, err := io.ReadFull(p.conn, lengthBuf)
	if err != nil {
		return Message{}, fmt.Errorf("failed to read message length prefix from peer %s: %w", p.Address(), err)
	}

	length := binary.BigEndian.Uint32(lengthBuf)

	// 长度为0表示keep-alive消息
	if length == 0 {
		return Message{ID: MsgKeepAlive}, nil
	}

	// 读取消息ID和负载
	messageBuf := make([]byte, length)
	_, err = io.ReadFull(p.conn, messageBuf)
	if err != nil {
		return Message{}, fmt.Errorf("failed to read message payload from peer %s: %w", p.Address(), err)
	}

	msg := Message{
		ID: messageBuf[0],
	}

	// 如果有负载，复制到消息结构体
	if length > 1 {
		msg.Payload = messageBuf[1:]
	}

	return msg, nil
}

func (p *Peer) handleMessage(msg Message) {
	if msg.ID == MsgKeepAlive {
		return
	}

	// 处理消息
	switch msg.ID {
	case MsgChoke:
		p.peerChoked = true
	case MsgUnchoke:
		p.peerChoked = false
	case MsgInterested:
		p.peerInterested = true
	case MsgNotInterested:
		p.peerInterested = false
	case MsgHave:
		// 解析Have消息的负载（4字节整数）
		if len(msg.Payload) != 4 {
			log.Printf("Invalid payload length for Have message from peer %s: expected 4, got %d", p.Address(), len(msg.Payload))
			return
		}
		index := binary.BigEndian.Uint32(msg.Payload)
		p.hasPieces[index] = true
	case MsgBitfield:
		// 处理bitfield消息（包含对方拥有的所有区块索引）
		for i := 0; i < len(msg.Payload)*8; i++ {
			byteIndex := i / 8
			bitIndex := i % 8
			if byteIndex >= len(msg.Payload) {
				break
			}
			if (msg.Payload[byteIndex]>>(7-bitIndex))&1 == 1 {
				p.hasPieces[uint32(i)] = true
			}
		}
	case MsgRequest:
		//p.handleRequest(msg.Payload)
	case MsgPiece:
		//p.handlePiece(msg.Payload)
	case MsgCancel:
		//p.handleCancel(msg.Payload)
	default:
		log.Printf("Unhandled message ID %d from peer %s", msg.ID, p.Address())
	}

	// 将消息发送到incomingMessage通道供上层处理
	p.incomingMessages <- msg
}

// sendMessages 发送消息到对等节点
func (p *Peer) sendMessages() {
	for {
		select {
		case <-p.done:
			return
		case msg := <-p.outgoingMessages:
			// 发送消息到对等节点
			err := p.sendMessage(msg)
			if err != nil {
				log.Printf("Failed to send message to peer %s: %v", p.Address(), err)
				continue
			}
		}
	}
}

// sendMessage 发送一条消息到对等节点
func (p *Peer) sendMessage(msg Message) error {
	// 构建消息
	// 消息格式：<length><message_id><payload>
	// 计算消息长度（4字节前缀 + 负载长度）
	length := uint32(1 + len(msg.Payload))
	message := make([]byte, 4+length)
	binary.BigEndian.PutUint32(message[:4], length)
	message[4] = msg.ID
	copy(message[5:], msg.Payload)

	// 发送消息
	_, err := p.conn.Write(message)

	return err
}

// SendMessage 发送消息的公共方法
func (p *Peer) SendMessage(msg Message) {
	p.outgoingMessages <- msg
}

// Disconnect 断开与对等节点的连接
func (p *Peer) Disconnect() {
	if p.conn != nil {
		err := p.conn.Close()
		if err != nil {
			return
		}
	}
	close(p.done)
}

// SendInterested 发送interested消息
func (p *Peer) SendInterested() {
	p.SendMessage(Message{ID: MsgInterested})
	p.interested = true
}

// SendNotInterested 发送not interested消息
func (p *Peer) SendNotInterested() {
	p.SendMessage(Message{ID: MsgNotInterested})
	p.interested = false
}

// SendRequest 发送请求块的消息
func (p *Peer) SendRequest(index, begin, length uint32) {
	payload := make([]byte, 12)
	binary.BigEndian.PutUint32(payload[:4], index)
	binary.BigEndian.PutUint32(payload[4:8], begin)
	binary.BigEndian.PutUint32(payload[8:12], length)
	p.SendMessage(Message{ID: MsgRequest, Payload: payload})
}

// IncomingMessages 返回消息接收通道（为了简化示例添加的方法）
func (p *Peer) IncomingMessages() chan Message {
	return p.incomingMessages
}

// Done 返回一个通道，当Peer断开连接时会关闭该通道
func (p *Peer) Done() chan struct{} {
	return p.done
}

// IsChoked 检查是否被对方阻塞
func (p *Peer) IsChoked() bool {
	return p.peerChoked
}

// IsInterested 检查是否对对方感兴趣
func (p *Peer) IsInterested() bool {
	return p.interested
}
