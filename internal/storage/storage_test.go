package storage

import (
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"bitTorrent/internal/torrent"
)

// TestFileStorage_WriteAndReadPiece 测试写入和读取区块功能
func TestFileStorage_WriteAndReadPiece(t *testing.T) {
	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "bittorrent-test")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer func(path string) {
		err := os.RemoveAll(path)
		if err != nil {

		}
	}(tempDir)

	// 创建一个模拟的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			Name:        "test-file.txt",
			PieceLength: 1024,
			Pieces:      string(make([]byte, 20)), // 单个区块的SHA1哈希（模拟值）
			Length:      1500,                     // 总大小大于一个区块，小于两个区块
		},
	}

	// 创建文件存储
	storage, err := NewFileStorage(tempDir, metaInfo)
	if err != nil {
		t.Fatalf("Failed to create file storage: %v", err)
	}
	defer func(storage *FileStorage) {
		err := storage.Close()
		if err != nil {

		}
	}(storage)

	// 生成随机测试数据
	testData := make([]byte, 1500)
	_, err = rand.Read(testData)
	if err != nil {
		t.Fatalf("Failed to generate test data: %v", err)
	}

	// 写入区块
	if err := storage.WritePiece(0, testData); err != nil {
		t.Fatalf("Failed to write piece: %v", err)
	}

	// 读取区块
	readData, err := storage.ReadPiece(0)
	if err != nil {
		t.Fatalf("Failed to read piece: %v", err)
	}

	// 验证数据一致性
	if len(readData) != len(testData) {
		t.Errorf("Data length mismatch: expected %d, got %d", len(testData), len(readData))
	}

	for i := 0; i < len(testData); i++ {
		if readData[i] != testData[i] {
			t.Errorf("Data mismatch at index %d: expected %d, got %d", i, testData[i], readData[i])
		}
	}

	// 验证文件是否存在
	expectedFilePath := filepath.Join(tempDir, "test-file.txt")
	if _, err := os.Stat(expectedFilePath); os.IsNotExist(err) {
		t.Fatalf("Expected file does not exist: %s", expectedFilePath)
	}
}

// TestFileStorage_MultiFile 测试多文件模式
func TestFileStorage_MultiFile(t *testing.T) {
	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "bittorrent-test-multi")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer func(path string) {
		err := os.RemoveAll(path)
		if err != nil {

		}
	}(tempDir)

	// 创建一个多文件的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			Name:        "test-folder",
			PieceLength: 1024,
			Pieces:      string(make([]byte, 40)), // 两个区块的SHA1哈希（模拟值）
			Files: []torrent.FileInfo{
				{
					Length: 800,
					Path:   []string{"subfolder1", "file1.txt"},
				},
				{
					Length: 900,
					Path:   []string{"subfolder2", "file2.txt"},
				},
			},
		},
	}

	// 创建文件存储
	storage, err := NewFileStorage(tempDir, metaInfo)
	if err != nil {
		t.Fatalf("Failed to create file storage: %v", err)
	}
	defer func(storage *FileStorage) {
		err := storage.Close()
		if err != nil {

		}
	}(storage)

	// 生成测试数据
	piece1Data := make([]byte, 1024)
	piece2Data := make([]byte, 676) // 800 + 900 - 1024 = 676
	_, err = rand.Read(piece1Data)
	if err != nil {
		t.Fatalf("Failed to generate test data for piece 1: %v", err)
	}
	_, err = rand.Read(piece2Data)
	if err != nil {
		t.Fatalf("Failed to generate test data for piece 2: %v", err)
	}

	// 写入区块
	if err := storage.WritePiece(0, piece1Data); err != nil {
		t.Fatalf("Failed to write piece 1: %v", err)
	}
	if err := storage.WritePiece(1, piece2Data); err != nil {
		t.Fatalf("Failed to write piece 2: %v", err)
	}

	// 读取并验证区块
	readPiece1, err := storage.ReadPiece(0)
	if err != nil {
		t.Fatalf("Failed to read piece 1: %v", err)
	}
	readPiece2, err := storage.ReadPiece(1)
	if err != nil {
		t.Fatalf("Failed to read piece 2: %v", err)
	}

	// 验证数据一致性
	if len(readPiece1) != len(piece1Data) || len(readPiece2) != len(piece2Data) {
		t.Errorf("Piece length mismatch")
	}

	// 验证目录结构是否正确创建
	expectedFile1 := filepath.Join(tempDir, "test-folder", "subfolder1", "file1.txt")
	expectedFile2 := filepath.Join(tempDir, "test-folder", "subfolder2", "file2.txt")

	if _, err := os.Stat(expectedFile1); os.IsNotExist(err) {
		t.Fatalf("Expected file does not exist: %s", expectedFile1)
	}
	if _, err := os.Stat(expectedFile2); os.IsNotExist(err) {
		t.Fatalf("Expected file does not exist: %s", expectedFile2)
	}
}

// TestFileStorage_InvalidPieceIndex 测试无效的区块索引
func TestFileStorage_InvalidPieceIndex(t *testing.T) {
	// 创建临时目录
	tempDir, err := os.MkdirTemp("", "bittorrent-test-invalid")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer func(path string) {
		err := os.RemoveAll(path)
		if err != nil {

		}
	}(tempDir)

	// 创建一个模拟的MetaInfo
	metaInfo := &torrent.MetaInfo{
		Info: &torrent.Info{
			Name:        "test-file.txt",
			PieceLength: 1024,
			Pieces:      string(make([]byte, 20)),
			Length:      1500,
		},
	}

	// 创建文件存储
	storage, err := NewFileStorage(tempDir, metaInfo)
	if err != nil {
		t.Fatalf("Failed to create file storage: %v", err)
	}
	defer func(storage *FileStorage) {
		err := storage.Close()
		if err != nil {

		}
	}(storage)

	// 测试无效的区块索引
	testData := make([]byte, 1024)
	if err := storage.WritePiece(1, testData); err == nil {
		t.Errorf("Expected error for invalid piece index, but got nil")
	}

	_, err = storage.ReadPiece(1)
	if err == nil {
		t.Errorf("Expected error for invalid piece index, but got nil")
	}
}
