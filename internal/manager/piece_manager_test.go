package manager

import (
	"bitTorrent/internal/torrent"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"net"
	"sync"
	"testing"
	"time"

	"bitTorrent/internal/peer"
)

func TestPieceManagerAddPeer(t *testing.T) {
	// 创建一个模拟的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			PieceLength: 16 * 1024,                // 16KB
			Pieces:      string(make([]byte, 40)), // 2个区块的哈希
			Name:        "test",
		},
	}

	// 填充两个区块的哈希
	_, err := rand.Read([]byte(metaInfo.Info.Pieces[:20]))
	if err != nil {
		t.Fatalf("Failed to generate random hash: %v", err)
	}
	_, err = rand.Read([]byte(metaInfo.Info.Pieces[20:40]))
	if err != nil {
		t.Fatalf("Failed to generate random hash: %v", err)
	}

	// 创建PieceManager
	pm := NewPieceManager(metaInfo, nil)

	// 创建一个模拟的Peer
	ip := net.ParseIP("192.168.1.1")
	p := peer.NewPeer(ip, 6881, [20]byte{})

	// 添加Peer
	pm.AddPeer(p)

	// 验证Peer是否被正确添加
	pm.mutex.RLock()
	found := false
	for _, p1 := range pm.peers {
		if p1 == p {
			found = true
			break
		}
	}
	pm.mutex.RUnlock()

	if !found {
		t.Errorf("Peer was not added to PieceManager")
	}

	// 清理
	close(p.Done())
}

func TestPieceManagerRequestPiece(t *testing.T) {
	// 创建一个模拟的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			PieceLength: 16 * 1024,                // 16KB
			Pieces:      string(make([]byte, 20)), // 1个区块的哈希
			Name:        "test",
		},
	}

	// 填充区块的哈希
	hash := [20]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	copy([]byte(metaInfo.Info.Pieces), hash[:])

	// 创建一个模拟的回调函数
	var _ bool
	onPieceComplete := func(index uint32, data []byte) error {
		if index == 0 {
			_ = true
		}
		return nil
	}

	// 创建PieceManager
	pm := NewPieceManager(metaInfo, onPieceComplete)

	// 创建一个模拟的Peer
	ip := net.ParseIP("192.168.1.1")
	p := peer.NewPeer(ip, 6881, [20]byte{})

	// 模拟Peer拥有区块0
	p.SetHasPiece(0, true)

	// 添加Peer并设置为未阻塞和感兴趣状态
	pm.AddPeer(p)
	// 注意：在实际代码中，这里应该通过peer的方法来设置状态，而不是直接修改

	// 启动区块请求
	pm.RequestPieces()

	// 等待一会儿让请求处理
	time.Sleep(100 * time.Millisecond)

	// 验证是否有请求被发送（在实际测试中，这里应该有更复杂的验证逻辑）
	pm.mutex.RLock()
	hasRequests := false
	for _, requests := range pm.requested {
		if len(requests) > 0 {
			hasRequests = true
			break
		}
	}
	pm.mutex.RUnlock()

	if !hasRequests {
		t.Errorf("No piece requests were made")
	}

	// 清理
	close(p.Done())
}

func TestPieceProcessing(t *testing.T) {
	// 创建一个模拟的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			PieceLength: 32 * 1024,                // 32KB，这样会分成2个16KB的数据块
			Pieces:      string(make([]byte, 20)), // 1个区块的哈希
			Name:        "test",
		},
	}

	// 创建测试数据和计算哈希
	pieceData := make([]byte, 32*1024)
	_, err := rand.Read(pieceData)
	if err != nil {
		t.Fatalf("Failed to generate random data: %v", err)
	}
	hash := sha1.Sum(pieceData)
	copy([]byte(metaInfo.Info.Pieces), hash[:])

	// 创建一个模拟的回调函数
	var pieceProcessed bool
	var processedIndex uint32
	var processedData []byte
	var mu sync.Mutex
	onPieceComplete := func(index uint32, data []byte) error {
		mu.Lock()
		defer mu.Unlock()
		pieceProcessed = true
		processedIndex = index
		processedData = make([]byte, len(data))
		copy(processedData, data)
		return nil
	}

	// 创建PieceManager
	pm := NewPieceManager(metaInfo, onPieceComplete)

	// 模拟两个数据块的接收
	// 第一个数据块（前16KB）
	pm.processPieceData(nil, 0, 0, pieceData[:16*1024])

	// 检查是否创建了部分下载的区块
	pm.mutex.RLock()
	partialPiece, exists := pm.partialPieces[0]
	pm.mutex.RUnlock()

	if !exists {
		t.Error("Partial piece was not created after receiving first block")
	}

	// 验证已接收的数据块
	if len(partialPiece.ReceivedBlocks) != 1 {
		t.Errorf("Expected 1 received block, got %d", len(partialPiece.ReceivedBlocks))
	}

	// 第二个数据块（后16KB）
	pm.processPieceData(nil, 0, 16*1024, pieceData[16*1024:])

	// 等待回调处理完成
	time.Sleep(100 * time.Millisecond)

	// 验证区块是否处理完成
	mu.Lock()
	defer mu.Unlock()

	if !pieceProcessed {
		t.Error("Piece was not processed after receiving all blocks")
	}

	if processedIndex != 0 {
		t.Errorf("Expected processed index 0, got %d", processedIndex)
	}

	if !bytes.Equal(processedData, pieceData) {
		t.Error("Processed data does not match original data")
	}

	// 验证部分下载的区块是否被清理
	pm.mutex.RLock()
	_, exists = pm.partialPieces[0]
	pm.mutex.RUnlock()

	if exists {
		t.Error("Partial piece was not cleaned up after processing")
	}

	// 验证区块是否被标记为已下载
	pm.mutex.RLock()
	downloaded := pm.downloaded[0]
	pm.mutex.RUnlock()

	if !downloaded {
		t.Error("Piece was not marked as downloaded")
	}
}
