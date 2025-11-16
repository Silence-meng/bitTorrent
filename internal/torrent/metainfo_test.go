package torrent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseMetaInfo(t *testing.T) {
	// 注意：这个测试需要一个实际的.torrent文件
	// 这里使用一个示例的.torrent文件路径
	torrentPath := "test.torrent"

	// 检查文件是否存在
	if _, err := os.Stat(torrentPath); os.IsNotExist(err) {
		t.Skipf("Skipping test: %s does not exist. Please provide a valid torrent file.", torrentPath)
	}

	// 解析元信息
	metaInfo, err := ParseFile(torrentPath)
	if err != nil {
		t.Fatalf("ParseMetaInfo failed: %v", err)
	}

	// 验证解析结果
	if metaInfo.Announce == "" {
		t.Error("Announce URL is empty")
	}

	if metaInfo.Info == nil {
		t.Fatal("Info is nil")
	}

	if metaInfo.Info.Name == "" {
		t.Error("Info name is empty")
	}

	if metaInfo.Info.PieceLength <= 0 {
		t.Error("Info piece length is not positive")
	}

	if len(metaInfo.Info.Pieces) == 0 || len(metaInfo.Info.Pieces)%20 != 0 {
		t.Error("Info pieces is empty or not a multiple of 20")
	}

	// 检查是否是单文件或多文件模式
	if metaInfo.Info.Length <= 0 && len(metaInfo.Info.Files) == 0 {
		t.Error("Info is neither single file nor multi-file mode")
	}

	// 检查info_hash是否有效
	if metaInfo.InfoHash == [20]byte{} {
		t.Error("Info hash is empty")
	}

	// 测试获取区块哈希值
	hashes := metaInfo.GetPieceHashes()
	expectedCount := len(metaInfo.Info.Pieces) / 20
	if len(hashes) != expectedCount {
		t.Errorf("Expected %d piece hashes, but got %d", expectedCount, len(hashes))
	}

	// 测试获取总大小
	totalSize := metaInfo.GetTotalSize()
	if totalSize < 0 {
		t.Errorf("Invalid total size %d", totalSize)
	}

	// 测试输出路径计算
	saveDir := "/tmp"
	outputPath := metaInfo.GetOutputPath(saveDir)
	expectedBaseName := filepath.Base(outputPath)
	if expectedBaseName != metaInfo.Info.Name {
		t.Errorf("Expected output path to end with %s, got %s", expectedBaseName, metaInfo.Info.Name)
	}
}

func TestCreateOutputDirectory(t *testing.T) {
	// 创建一个临时目录用于测试
	tempDir, err := os.MkdirTemp("", "torrent-test")
	if err != nil {
		t.Fatalf("Failed to create temp directory: %v", err)
	}
	defer func(path string) {
		err := os.RemoveAll(path)
		if err != nil {

		}
	}(tempDir) // 测试结束后清理

	// 创建一个测试用的MetaInfo
	metaInfo := &MetaInfo{
		Info: &Info{
			Name: "test-directory",
			Files: []FileInfo{
				{Length: 100, Path: []string{"file1.txt"}},
			},
		},
	}

	// 测试创建目录
	err = metaInfo.CreateOutputDirectory(tempDir)
	if err != nil {
		t.Fatalf("Failed to create output directory: %v", err)
	}

	// 验证目录是否创建成功
	dirPath := filepath.Join(tempDir, metaInfo.Info.Name)
	if _, err := os.Stat(dirPath); os.IsNotExist(err) {
		t.Errorf("Output directory %s was not created", dirPath)
	}
}
