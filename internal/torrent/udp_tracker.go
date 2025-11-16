package torrent

import (
	"bitTorrent/internal/logx"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

// udpAnnounce 向UDP Tracker节点发送announce请求，获取peer列表
// addr: Tracker节点的UDP地址
// infoHash: Torrent的Info Hash
// peerID: 客户端的peer ID
// port: 客户端监听端口号
// uploaded: 已上传字节数
// downloaded: 已下载字节数
// left: 剩余字节数
// event: 事件类型，例如"started", "completed", "stopped", "empty"等
// numwant: 请求的peer数量
// timeout: 超时时间
// 返回值: Tracker响应结构体和可能的错误
func udpAnnounce(addr string, infoHash [20]byte, peerID string, port uint16, uploaded, downloaded, left int64, event string, numwant int, timeout time.Duration) (*TrackerResponse, error) {
	a, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	c, err := net.DialUDP("udp", nil, a)
	if err != nil {
		return nil, err
	}
	defer func(c *net.UDPConn) {
		err := c.Close()
		if err != nil {
			logx.Debugf("Failed to close UDP connection: %v", err)
		}
	}(c)
	_ = c.SetDeadline(time.Now().Add(timeout))
	connID := make([]byte, 8)
	binary.BigEndian.PutUint64(connID, 0x41727101980)
	txn := make([]byte, 4)
	_, _ = rand.Read(txn)
	req := make([]byte, 16)
	binary.BigEndian.PutUint32(req[0:4], 0)
	copy(req[4:12], connID)
	copy(req[12:16], txn)
	if _, err = c.Write(req); err != nil {
		return nil, err
	}
	resp := make([]byte, 16)
	if _, err = c.Read(resp); err != nil {
		return nil, err
	}
	if binary.BigEndian.Uint32(resp[0:4]) != 0 {
		return nil, errors.New("invalid connect action")
	}
	if string(resp[4:8]) != string(txn) {
	}
	copy(connID, resp[8:16])
	buf := make([]byte, 98)
	binary.BigEndian.PutUint32(buf[0:4], 1)
	copy(buf[4:12], connID)
	copy(buf[12:16], txn)
	copy(buf[16:36], infoHash[:])
	copy(buf[36:56], []byte(peerID))
	binary.BigEndian.PutUint64(buf[56:64], uint64(downloaded))
	binary.BigEndian.PutUint64(buf[64:72], uint64(left))
	binary.BigEndian.PutUint64(buf[72:80], uint64(uploaded))
	binary.BigEndian.PutUint32(buf[80:84], mapEvent(event))
	binary.BigEndian.PutUint32(buf[84:88], 0)
	binary.BigEndian.PutUint32(buf[88:92], uint32(numwant))
	binary.BigEndian.PutUint16(buf[96:98], port)
	if _, err = c.Write(buf); err != nil {
		return nil, err
	}
	r := make([]byte, 2048)
	n, err := c.Read(r)
	if err != nil {
		return nil, err
	}
	if n < 20 {
		return nil, errors.New("short announce response")
	}
	if binary.BigEndian.Uint32(r[0:4]) != 1 {
		return nil, errors.New("invalid announce action")
	}
	interval := int(binary.BigEndian.Uint32(r[8:12]))
	leechers := int(binary.BigEndian.Uint32(r[12:16]))
	seeders := int(binary.BigEndian.Uint32(r[16:20]))
	peers := make([]Peer, 0)
	for i := 20; i+6 <= n; i += 6 {
		ip := net.IPv4(r[i], r[i+1], r[i+2], r[i+3]).String()
		port := binary.BigEndian.Uint16(r[i+4 : i+6])
		peers = append(peers, Peer{IP: ip, Port: port})
	}
	return &TrackerResponse{Interval: interval, Incomplete: leechers, Complete: seeders, Peers: peers}, nil
}

// mapEvent 将事件字符串映射为事件ID
// e: 事件字符串，例如"completed", "started", "stopped", "empty"等
// 返回值: 事件ID
func mapEvent(e string) uint32 {
	switch e {
	case "completed":
		return 1
	case "started":
		return 2
	case "stopped":
		return 3
	default:
		return 0
	}
}
