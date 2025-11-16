package manager

import (
	"bitTorrent/internal/logx"
	"bitTorrent/internal/peer"
	"bitTorrent/internal/protocol"
	"bitTorrent/internal/storage"
	"bitTorrent/internal/torrent"
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// PieceManager 管理Torrent的所有区块
type PieceManager struct {
	metaInfo   *torrent.MetaInfo
	peers      []*peer.Peer
	pieces     []Piece
	downloaded map[uint32]bool
	requested  map[uint32]map[*peer.Peer]map[uint32]bool
	inflight   map[*peer.Peer]int

	// 区块选择策略相关
	rarestFirst *RarestFirstSelector

	// 同步锁
	mutex sync.RWMutex

	// 区块完成回调
	onPieceComplete func(index uint32, data []byte) error

	// 临时存储部分下载的区块数据
	partialPieces  map[uint32]*PartialPiece
	blocksPerPiece int    // 每个区块的数据块数量
	blockSize      uint32 // 每个数据块的大小(通常为16KB)

	// 文件存储
	fileStorage *storage.FileStorage

	// 存储目录
	storageDir  string
	maxInFlight int

	done       chan struct{}
	completed  bool
	bytesDone  int64
	utPexIDs   map[*peer.Peer]byte
	onNewPeers func([]peer.Addr)
	blacklist  map[string]time.Time
	droppedCB  func([]peer.Addr)
	rateKBps   int
	buckets    map[*peer.Peer]bucket
	statePath  string
}

// PartialPiece 表示部分下载的区块数据
type PartialPiece struct {
	Index          uint32          // 区块索引
	Data           []byte          // 区块数据
	ReceivedBlocks map[uint32]bool // 已接收的数据块
	TotalBlocks    int             // 总数据块数量
	mutex          sync.RWMutex    // 同步锁，保护对ReceivedBlocks的并发访问
}

// Piece 表示Torrent的一个区块
type Piece struct {
	Index  uint32
	Hash   [20]byte
	Length uint32
}

// RarestFirstSelector 实现了基于最少下载数的区块选择策略
type RarestFirstSelector struct {
	pieceCounts map[uint32]int
	mutex       sync.RWMutex
}

// NewPieceManager 创建一个新的PieceManager实例
// metaInfo: Torrent的元数据
// storageDir: 存储目录路径
// onPieceComplete: 当一个区块完成下载时调用的回调函数
func NewPieceManager(metaInfo *torrent.MetaInfo, storageDir string, onPieceComplete func(index uint32, data []byte) error) (*PieceManager, error) {
	pieces := make([]Piece, len(metaInfo.Info.Pieces)/20)
	for i := 0; i < len(pieces); i++ {
		var hash [20]byte
		copy(hash[:], metaInfo.Info.Pieces[i*20:(i+1)*20])
		pieceLength := metaInfo.Info.PieceLength
		if i == len(pieces)-1 && metaInfo.GetTotalSize() > 0 {
			// 最后一个区块可能小于标准大小
			pieceLength = int64(uint64(metaInfo.GetTotalSize()) - uint64(i)*uint64(metaInfo.Info.PieceLength))
		}
		pieces[i] = Piece{
			Index:  uint32(i),
			Hash:   hash,
			Length: uint32(pieceLength),
		}
	}

	blockSize := uint32(16 * 1024) // 16KB，BitTorrent的标准块大小
	// 计算每个区块的数据块数量
	blocksPerPiece := int((metaInfo.Info.PieceLength + int64(blockSize) - 1) / int64(blockSize))

	// 确保存储目录存在
	if err := os.MkdirAll(storageDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create storage directory: %w", err)
	}

	// 创建文件存储
	fileStorage, err := storage.NewFileStorage(storageDir, metaInfo)
	if err != nil {
		return nil, fmt.Errorf("failed to create file storage: %w", err)
	}

	return &PieceManager{
			metaInfo:        metaInfo,
			pieces:          pieces,
			downloaded:      make(map[uint32]bool),
			requested:       make(map[uint32]map[*peer.Peer]map[uint32]bool),
			inflight:        make(map[*peer.Peer]int),
			rarestFirst:     &RarestFirstSelector{pieceCounts: make(map[uint32]int)},
			onPieceComplete: onPieceComplete,
			partialPieces:   make(map[uint32]*PartialPiece),
			blockSize:       blockSize,
			blocksPerPiece:  blocksPerPiece,
			fileStorage:     fileStorage,
			storageDir:      storageDir,
			maxInFlight:     5,
			done:            make(chan struct{}),
			utPexIDs:        make(map[*peer.Peer]byte),
			blacklist:       make(map[string]time.Time),
			buckets:         make(map[*peer.Peer]bucket),
			statePath:       filepath.Join(storageDir, ".btstate-"+metaInfo.InfoHashHex+".json"),
		},
		nil
}

// AddPeer 添加一个Peer到PieceManager
// p: 要添加的Peer
func (pm *PieceManager) AddPeer(p *peer.Peer) {
	pm.mutex.Lock()
	defer pm.mutex.Unlock()
	pm.peers = append(pm.peers, p)
	go pm.handlePeerMessages(p)
	hs := protocol.BencodeDict{"m": protocol.BencodeDict{"ut_pex": protocol.BencodeInt(1)}}
	b, _ := hs.Encode()
	p.SendMessage(peer.Message{ID: 20, Payload: append([]byte{0}, b...)})
}

// handlePeerMessages 处理来自对等节点的消息
// p: 要处理消息的Peer
func (pm *PieceManager) handlePeerMessages(p *peer.Peer) {
	for {
		select {
		case <-p.Done():
			// 节点断开连接
			pm.removePeer(p)
			return
		case msg := <-p.IncomingMessages():
			// 处理消息
			pm.handleMessage(p, msg)
		}
	}
}

// handleMessage 处理来自对等节点的消息
// p: 发送消息的Peer
// msg: 要处理的消息
func (pm *PieceManager) handleMessage(p *peer.Peer, msg peer.Message) {
	// 处理消息
	switch msg.ID {
	case peer.MsgHave:
		// 处理Have消息，更新区块稀有度计数
		if len(msg.Payload) != 4 {
			return
		}
		index := binary.BigEndian.Uint32(msg.Payload)
		pm.rarestFirst.mutex.Lock()
		pm.rarestFirst.pieceCounts[index]++
		pm.rarestFirst.mutex.Unlock()

	case peer.MsgBitfield:
		// 处理Bitfield消息，更新区块稀有度计数
		pm.updateRarityFromPeer(p)
	case peer.MsgPiece:
		pm.handlePieceMessage(p, msg)
	case 20:
		pm.handleExtensionMessage(p, msg)
	}
}

// handleExtensionMessage 处理扩展消息
// p: 发送消息的Peer
// msg: 要处理的消息
func (pm *PieceManager) handleExtensionMessage(p *peer.Peer, msg peer.Message) {
	if len(msg.Payload) == 0 {
		return
	}
	sid := msg.Payload[0]
	if sid == 0 {
		val, err := protocol.Decode(msg.Payload[1:])
		if err != nil {
			return
		}
		dict, ok := val.(protocol.BencodeDict)
		if !ok {
			return
		}
		if mv, ok := dict["m"]; ok {
			if md, ok2 := mv.(protocol.BencodeDict); ok2 {
				if idv, ok3 := md["ut_pex"]; ok3 {
					if idint, ok4 := idv.(protocol.BencodeInt); ok4 {
						pm.mutex.Lock()
						if pm.utPexIDs == nil {
							pm.utPexIDs = make(map[*peer.Peer]byte)
						}
						pm.utPexIDs[p] = byte(idint)
						pm.mutex.Unlock()
					}
				}
			}
		}
		return
	}
	pm.mutex.RLock()
	ut := pm.utPexIDs[p]
	pm.mutex.RUnlock()
	if ut == 0 || sid != ut {
		return
	}
	val, err := protocol.Decode(msg.Payload[1:])
	if err != nil {
		return
	}
	dict, ok := val.(protocol.BencodeDict)
	if !ok {
		return
	}
	added, ok := dict["added"]
	if !ok {
		return
	}
	as, ok := added.(protocol.BencodeString)
	if !ok {
		return
	}
	bs := []byte(as)
	addrs := make([]peer.Addr, 0)
	for i := 0; i+6 <= len(bs); i += 6 {
		ip := fmt.Sprintf("%d.%d.%d.%d", bs[i], bs[i+1], bs[i+2], bs[i+3])
		port := uint16(bs[i+4])<<8 | uint16(bs[i+5])
		addrKey := fmt.Sprintf("%s:%d", ip, port)
		// skip blacklisted
		if pm.blacklist != nil {
			if until, ok := pm.blacklist[addrKey]; ok && time.Now().Before(until) {
				continue
			}
		}
		// skip existing peers
		exists := false
		for _, ep := range pm.peers {
			if ep.Address() == addrKey {
				exists = true
				break
			}
		}
		if exists {
			continue
		}
		addrs = append(addrs, peer.Addr{IP: ip, Port: port})
	}
	if pm.onNewPeers != nil && len(addrs) > 0 {
		pm.onNewPeers(addrs)
	}
	if dv, ok := dict["dropped"]; ok {
		ds, ok2 := dv.(protocol.BencodeString)
		if ok2 {
			b := []byte(ds)
			dro := make([]peer.Addr, 0)
			for i := 0; i+6 <= len(b); i += 6 {
				ip := fmt.Sprintf("%d.%d.%d.%d", b[i], b[i+1], b[i+2], b[i+3])
				port := uint16(b[i+4])<<8 | uint16(b[i+5])
				k := fmt.Sprintf("%s:%d", ip, port)
				if pm.blacklist == nil {
					pm.blacklist = make(map[string]time.Time)
				}
				pm.blacklist[k] = time.Now().Add(30 * time.Minute)
				dro = append(dro, peer.Addr{IP: ip, Port: port})
			}
			if pm.droppedCB != nil && len(dro) > 0 {
				pm.droppedCB(dro)
			}
		}
	}
}

// handlePieceMessage 处理Piece消息
// p: 发送消息的Peer
// msg: 要处理的消息
func (pm *PieceManager) handlePieceMessage(p *peer.Peer, msg peer.Message) {
	if len(msg.Payload) < 8 {
		// 格式不正确，忽略
		return
	}

	// 解析区块索引和偏移量
	index := binary.BigEndian.Uint32(msg.Payload[:4])
	begin := binary.BigEndian.Uint32(msg.Payload[4:8])
	data := msg.Payload[8:]

	// 验证数据长度
	if uint32(len(data)) == 0 {
		return
	}

	// 处理区块数据
	pm.processPieceData(p, index, begin, data)
	pm.mutex.Lock()
	if pm.inflight[p] > 0 {
		pm.inflight[p]--
	}
	// 清理该块的请求标记
	if reqs, ok := pm.requested[index]; ok {
		if per, ok2 := reqs[p]; ok2 {
			blockIndex := begin / pm.blockSize
			delete(per, blockIndex)
			if len(per) == 0 {
				delete(reqs, p)
			}
			if len(reqs) == 0 {
				delete(pm.requested, index)
			}
		}
	}
	pm.mutex.Unlock()
}

// processPieceData 处理收到的区块数据
// p: 发送消息的Peer
// index: 区块索引
// begin: 数据偏移量
// data: 区块数据
func (pm *PieceManager) processPieceData(p *peer.Peer, index, begin uint32, data []byte) {
	// 这里是简化版实现，实际应该有区块数据的临时存储和组装逻辑
	// 假设我们已经收集了整个区块的数据
	pm.mutex.Lock()

	// 检查区块是否已下载完成
	if pm.downloaded[index] {
		// 区块已下载完成，忽略
		pm.mutex.Unlock()
		return
	}

	// 获取或创建部分下载的区块
	partialPiece, exists := pm.partialPieces[index]
	if !exists {
		// 创建新的部分下载区块
		// 计算该区块的总数据块数
		piece := pm.pieces[index]
		totalBlocks := int((int64(piece.Length) + int64(pm.blockSize) - 1) / int64(pm.blockSize))

		partialPiece = &PartialPiece{
			Index:          index,
			Data:           make([]byte, pm.pieces[index].Length),
			ReceivedBlocks: make(map[uint32]bool),
			TotalBlocks:    totalBlocks,
		}
		pm.partialPieces[index] = partialPiece
	}

	pm.mutex.Unlock()

	// 存储接收到的数据块
	blockIndex := begin / pm.blockSize

	partialPiece.mutex.Lock()
	// 复制数据到正确的位置
	copy(partialPiece.Data[begin:begin+uint32(len(data))], data)
	// 标记数据块为已接收
	partialPiece.ReceivedBlocks[blockIndex] = true
	pm.bytesDone += int64(len(data))
	// 检查是否所有数据块都已接收
	isComplete := len(partialPiece.ReceivedBlocks) == partialPiece.TotalBlocks
	partialPiece.mutex.Unlock()

	// 如果区块完整，验证并处理
	if isComplete {
		pm.finalizePiece(index, partialPiece.Data)
	}
}

// finalizePiece 处理完整的区块数据
// index: 区块索引
// data: 完整的区块数据
func (pm *PieceManager) finalizePiece(index uint32, data []byte) {
	pm.mutex.Lock()
	defer pm.mutex.Unlock()

	// 再次检查区块是否已下载（可能在处理过程中被其他节点完成）
	if pm.downloaded[index] {
		// 清理部分下载的区块数据
		delete(pm.partialPieces, index)
		return
	}

	// 验证区块哈希
	piece := pm.pieces[index]
	hash := sha1.Sum(data)
	if !bytes.Equal(hash[:], piece.Hash[:]) {
		// 哈希值不匹配，删除部分下载的区块数据，需要重新下载
		fmt.Printf("Piece %d hash mismatch, discarding\n", index)
		delete(pm.partialPieces, index)
		// 清除该区块的所有请求记录，以便可以重新请求
		delete(pm.requested, index)
		return
	}

	// 区块有效，标记为已下载
	pm.downloaded[index] = true
	// 清理部分下载的区块数据
	delete(pm.partialPieces, index)
	// 清除该区块的所有请求记录
	delete(pm.requested, index)

	// 写入区块数据到文件存储
	err := pm.fileStorage.WritePiece(int(index), data)
	if err != nil {
		fmt.Printf("Failed to write piece %d to storage: %v\n", index, err)
		// 标记区块为未下载，以便重新下载
		pm.downloaded[index] = false
		return
	}

	// 调用回调函数处理完成的区块
	if pm.onPieceComplete != nil {
		go func() {
			err := pm.onPieceComplete(index, data)
			if err != nil {
				fmt.Printf("Error processing piece %d: %v\n", index, err)
			}
		}()
	}

	downloadedCount := len(pm.downloaded)
	totalCount := len(pm.pieces)
	progress := float64(downloadedCount) / float64(totalCount) * 100
	logx.Infof("Downloaded progress: %.2f%% (%d/%d pieces)\n", progress, downloadedCount, totalCount)
	pm.persistState()
	if downloadedCount == totalCount && !pm.completed {
		pm.completed = true
		close(pm.done)
	}
}

// updateRarityFromPeer 更新基于Peer的区块稀有度计数
// p: 发送消息的Peer
func (pm *PieceManager) updateRarityFromPeer(p *peer.Peer) {
	pm.rarestFirst.mutex.Lock()
	defer pm.rarestFirst.mutex.Unlock()

	for _, index := range p.GetAvailablePieces() {
		pm.rarestFirst.pieceCounts[index]++
	}
}

// removePeer 移除断开连接的节点
// p: 要移除的Peer
func (pm *PieceManager) removePeer(p *peer.Peer) {
	pm.mutex.Lock()
	defer pm.mutex.Unlock()

	// 从peers列表中移除Peer
	for i, peer := range pm.peers {
		if peer == p {
			pm.peers = append(pm.peers[:i], pm.peers[i+1:]...)
			break
		}
	}

	// 更新区块稀有度计数
	for _, index := range p.GetAvailablePieces() {
		pm.rarestFirst.mutex.Lock()
		pm.rarestFirst.pieceCounts[index]--
		if pm.rarestFirst.pieceCounts[index] <= 0 {
			delete(pm.rarestFirst.pieceCounts, index)
		}
		pm.rarestFirst.mutex.Unlock()
	}

	// 清除该Peer的所有请求记录
	for index, requests := range pm.requested {
		delete(requests, p)
		if len(requests) == 0 {
			delete(pm.requested, index)
		}
	}
}

// RequestPieces 请求缺失的区块
func (pm *PieceManager) RequestPieces() {
	go func() {
		pm.restoreState()
		for {
			pm.mutex.RLock()
			// 检查是否所有区块都已下载
			if len(pm.downloaded) == len(pm.pieces) {
				pm.mutex.RUnlock()
				fmt.Println("Download complete!")
				if !pm.completed {
					pm.completed = true
					close(pm.done)
				}
				return
			}

			// 复制peers列表以避免在锁外修改
			peersCopy := make([]*peer.Peer, len(pm.peers))
			copy(peersCopy, pm.peers)
			pm.mutex.RUnlock()

			// 向每个未阻塞的节点请求区块
			for _, p := range peersCopy {
				if !p.IsChoked() && p.IsInterested() {
					pm.requestPieceFromPeer(p)
				}
			}

			// 短暂休眠以避免CPU占用过高
			time.Sleep(100 * time.Millisecond)
		}
	}()
}

// persistState 持久化下载状态
func (pm *PieceManager) persistState() {
	completed := make([]uint32, 0, len(pm.downloaded))
	for idx := range pm.downloaded {
		completed = append(completed, idx)
	}
	s := &DownloadState{Completed: completed}
	_ = saveState(pm.statePath, s)
}

// restoreState 从文件恢复下载状态
func (pm *PieceManager) restoreState() {
	s, err := loadState(pm.statePath)
	if err == nil && s != nil {
		pm.mutex.Lock()
		for _, idx := range s.Completed {
			if int(idx) < len(pm.pieces) {
				pm.downloaded[idx] = true
			}
		}
		pm.mutex.Unlock()
		return
	}
	for i := range pm.pieces {
		data, err := pm.fileStorage.ReadPiece(i)
		if err != nil {
			continue
		}
		h := sha1.Sum(data)
		if bytes.Equal(h[:], pm.pieces[i].Hash[:]) {
			pm.mutex.Lock()
			pm.downloaded[uint32(i)] = true
			pm.mutex.Unlock()
		}
	}
}

// Done 返回一个通道，当所有区块下载完成时关闭
// 调用者可以通过监听该通道来知道下载是否完成
func (pm *PieceManager) Done() <-chan struct{} {
	return pm.done
}

// Progress 返回当前下载进度
// 返回值：
// completedPieces: 已完成的区块数
// totalPieces: 总区块数
// completedBytes: 已完成的字节数
// totalBytes: 总字节数
func (pm *PieceManager) Progress() (completedPieces int, totalPieces int, completedBytes int64, totalBytes int64) {
	pm.mutex.RLock()
	defer pm.mutex.RUnlock()
	totalPieces = len(pm.pieces)
	for i, piece := range pm.pieces {
		totalBytes += int64(piece.Length)
		if pm.downloaded[uint32(i)] {
			completedPieces++
			completedBytes += int64(piece.Length)
			continue
		}
		if partial, ok := pm.partialPieces[uint32(i)]; ok {
			for blockIndex := range partial.ReceivedBlocks {
				begin := uint32(blockIndex) * pm.blockSize
				size := pm.blockSize
				if begin+size > piece.Length {
					size = piece.Length - begin
				}
				completedBytes += int64(size)
			}
		}
	}
	if completedBytes < pm.bytesDone {
		completedBytes = pm.bytesDone
	}
	return
}

// requestPieceFromPeer 向指定节点请求一个区块
// p: 要请求区块的Peer
func (pm *PieceManager) requestPieceFromPeer(p *peer.Peer) {
	// 选择一个该节点拥有但尚未下载的稀有区块
	pm.mutex.RLock()
	defer pm.mutex.RUnlock()

	// 获取该节点拥有的所有区块
	availablePieces := p.GetAvailablePieces()
	if len(availablePieces) == 0 {
		return // 该节点没有可用的区块
	}

	// 选择合适的区块进行请求
	for _, index := range availablePieces {
		// 检查该区块是否已下载
		if pm.downloaded[index] {
			continue
		}

		// 若该 piece 已全部接收则跳过
		if partial, ok := pm.partialPieces[index]; ok {
			if len(partial.ReceivedBlocks) == partial.TotalBlocks {
				continue
			}
		}

		// 选择一个尚未请求的数据块
		piece := pm.pieces[index]
		totalBlocks := int((piece.Length + pm.blockSize - 1) / pm.blockSize)

		for blockIndex := 0; blockIndex < totalBlocks && pm.inflight[p] < pm.maxInFlight; blockIndex++ {
			// 计算数据块的偏移量和大小
			begin := uint32(blockIndex) * pm.blockSize
			size := pm.blockSize
			if begin+size > piece.Length {
				size = piece.Length - begin
			}

			// 已接收则跳过
			if partial, ok := pm.partialPieces[index]; ok {
				partial.mutex.RLock()
				if partial.ReceivedBlocks[uint32(blockIndex)] {
					partial.mutex.RUnlock()
					continue
				}
				partial.mutex.RUnlock()
			}
			// 已在该 peer 上请求则跳过
			if reqs, ok := pm.requested[index]; ok {
				if per, ok2 := reqs[p]; ok2 {
					if per[uint32(blockIndex)] {
						continue
					}
				}
			}

			if pm.rateKBps > 0 {
				b := pm.buckets[p]
				now := time.Now()
				if b.last.IsZero() {
					b.last = now
					b.cap = float64(pm.rateKBps) * 1024
					b.tokens = b.cap
				}
				dt := now.Sub(b.last).Seconds()
				b.tokens = min(b.cap, b.tokens+dt*b.cap)
				if b.tokens < float64(size) {
					pm.buckets[p] = b
					continue
				}
				b.tokens -= float64(size)
				b.last = now
				pm.buckets[p] = b
			}
			p.SendRequest(index, begin, size)

			// 记录这个请求
			if _, exists := pm.requested[index]; !exists {
				pm.requested[index] = make(map[*peer.Peer]map[uint32]bool)
			}
			if _, exists := pm.requested[index][p]; !exists {
				pm.requested[index][p] = make(map[uint32]bool)
			}
			pm.requested[index][p][uint32(blockIndex)] = true
			pm.inflight[p]++

			if pm.inflight[p] >= pm.maxInFlight {
				break
			}
		}

		if pm.inflight[p] >= pm.maxInFlight {
			break
		}
	}
}

// min 返回两个浮点数中的较小值
func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// Close 关闭区块管理器和相关资源
func (pm *PieceManager) Close() error {
	pm.persistState()
	return pm.fileStorage.Close()
}

// SetMaxInFlight 设置最大并发请求数
func (pm *PieceManager) SetMaxInFlight(n int) {
	pm.maxInFlight = n
}

// SetOnNewPeers 设置新节点连接回调函数
func (pm *PieceManager) SetOnNewPeers(cb func([]peer.Addr)) {
	pm.onNewPeers = cb
}

// SetOnDroppedPeers 设置节点断开回调函数
// cb: 节点断开回调函数，参数为断开的节点地址列表
func (pm *PieceManager) SetOnDroppedPeers(cb func([]peer.Addr)) {
	pm.droppedCB = cb
}

// bucket 用于实现按节点限速
type bucket struct {
	tokens float64
	cap    float64
	last   time.Time
}

// SetPerPeerRateKBps 设置每个节点的下载速度限制（KBps）
// kbps: 每个节点的下载速度限制（KBps）
func (pm *PieceManager) SetPerPeerRateKBps(kbps int) {
	pm.rateKBps = kbps
}
