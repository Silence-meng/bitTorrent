package util

import (
	"crypto/sha1"
	"io"
	"log"
	"os"
	"path/filepath"
)

// CalculateFileHash 计算文件的SHA1哈希值
// filePath: 文件路径
// 返回值: 文件的SHA1哈希值和可能的错误
func CalculateFileHash(filePath string) ([]byte, error) {
	file, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func(file *os.File) {
		err := file.Close()
		if err != nil {
			log.Printf("Error closing file %s: %v", filePath, err)
		}
	}(file)

	hasher := sha1.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return nil, err
	}
	return hasher.Sum(nil), nil
}

// GetFileSize 获取文件大小
// filePath: 文件路径
// 返回值: 文件大小和可能的错误
func GetFileSize(filePath string) (int64, error) {
	info, err := os.Stat(filePath)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

// EnsureDirectoryExists 确保目录存在
// dirPath: 目录路径
// 返回值: 可能的错误
func EnsureDirectoryExists(dirPath string) error {
	return os.MkdirAll(dirPath, 0755)
}

// ListFilesRecursive 递归列出目录下的所有文件
// dirPath: 目录路径
// 返回值: 文件路径列表和可能的错误
func ListFilesRecursive(dirPath string) ([]string, error) {
	var files []string

	err := filepath.Walk(dirPath, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			files = append(files, path)
		}
		return nil
	})

	if err != nil {
		return nil, err
	}

	return files, nil
}

// PercentEncodeBytes 将字节切片转换为URL编码字符串
// b: 要编码的字节切片
// 返回值: URL编码后的字符串
func PercentEncodeBytes(b []byte) string {
	const hexdigits = "0123456789ABCDEF"
	out := make([]byte, 0, len(b)*3)
	for _, v := range b {
		out = append(out, '%', hexdigits[v>>4], hexdigits[v&0x0F])
	}
	return string(out)
}
