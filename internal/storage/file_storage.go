package storage

import (
	"bitTorrent/internal/torrent"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// FileStorage 表示文件存储
type FileStorage struct {
	rootDir     string
	metaInfo    *torrent.MetaInfo
	openFiles   map[string]*os.File
	filesMutex  sync.RWMutex
	isMultiFile bool
}

// NewFileStorage 创建一个新的文件存储实例
// rootDir: 根目录路径
// metaInfo: torrent文件的元数据
// 返回值: 文件存储实例和可能的错误
func NewFileStorage(rootDir string, metaInfo *torrent.MetaInfo) (*FileStorage, error) {
	// 确保rootDir存在
	if err := os.MkdirAll(rootDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create root directory: %w", err)
	}

	// 创建FileStorage实例
	storage := &FileStorage{
		rootDir:     rootDir,
		metaInfo:    metaInfo,
		openFiles:   make(map[string]*os.File),
		isMultiFile: metaInfo.IsMultiFile(),
	}

	// 初始化文件结构
	if err := storage.initializeFileStructure(); err != nil {
		return nil, err
	}

	return storage, nil
}

// initializeFileStructure 初始化文件存储结构
func (fs *FileStorage) initializeFileStructure() error {
	// 如果是多文件模式，创建子目录
	if fs.isMultiFile {
		for _, file := range fs.metaInfo.Info.Files {
			// 构建完整路径
			fullPath := fs.getFilePath(&file)
			// 创建目录
			dir := filepath.Dir(fullPath)
			if err := os.MkdirAll(dir, 0755); err != nil {
				return fmt.Errorf("failed to create directory %s: %w", dir, err)
			}
		}
	} else {
		// 单文件模式：确保父目录存在
		fullPath := fs.getSingleFilePath()
		dir := filepath.Dir(fullPath)
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", dir, err)
		}
	}

	return nil
}

// getFilePath 获取多文件模式下文件的完整路径
// file: 文件信息
// 返回值: 文件的完整路径
func (fs *FileStorage) getFilePath(file *torrent.FileInfo) string {
	// 构建文件路径，将路径片段连接起来
	path := filepath.Join(fs.rootDir, fs.metaInfo.Info.Name)
	for _, pathPart := range file.Path {
		path = filepath.Join(path, pathPart)
	}
	return path
}

// getSingleFilePath 获取单文件模式下文件的完整路径
func (fs *FileStorage) getSingleFilePath() string {
	// 单文件模式：直接返回根目录下的文件名
	return filepath.Join(fs.rootDir, fs.metaInfo.Info.Name)
}

// openFile 打开文件，如果不存在则创建（如果已打开则返回缓存的文件）
// filePath: 文件路径
// 返回值: 文件句柄和可能的错误
func (fs *FileStorage) openFile(filePath string) (*os.File, error) {
	// 检查文件是否已打开
	fs.filesMutex.Lock()
	defer fs.filesMutex.Unlock()
	if f, ok := fs.openFiles[filePath]; ok {
		return f, nil
	}

	// 打开或创建文件
	f, err := os.OpenFile(filePath, os.O_RDWR|os.O_CREATE, 0644)
	if err != nil {
		return nil, fmt.Errorf("failed to open file %s: %w", filePath, err)
	}

	// 存储到openFiles
	fs.openFiles[filePath] = f

	return f, nil
}

// WritePiece 写入一个完整的区块数据到文件
// pieceIndex: 区块索引
// pieceData: 区块数据
// 返回值: 可能的错误
func (fs *FileStorage) WritePiece(pieceIndex int, pieceData []byte) error {
	if pieceIndex < 0 || pieceIndex >= fs.metaInfo.Info.NumPieces() {
		return fmt.Errorf("invalid piece index %d", pieceIndex)
	}

	if len(pieceData) != fs.metaInfo.Info.GetPieceLength(pieceIndex) {
		return fmt.Errorf("invalid piece data length %d, expected %d", len(pieceData), fs.metaInfo.Info.PieceLength)
	}

	// 计算区块在文件系统中的起始位置和结束位置
	pieceOffset := int64(pieceIndex) * fs.metaInfo.Info.PieceLength
	remaining := int64(len(pieceData))
	dataOffset := 0

	// 处理多文件模式
	if fs.isMultiFile {
		for _, file := range fs.metaInfo.Info.Files {
			// 跳过不在当前区块范围内的文件
			if pieceOffset >= file.Length {
				pieceOffset -= file.Length
				continue
			}

			// 计算文件中的写入长度
			writeLength := min(remaining, file.Length-pieceOffset)

			// 获取文件路径
			filePath := fs.getFilePath(&file)

			// 打开文件
			f, err := fs.openFile(filePath)
			if err != nil {
				return fmt.Errorf("failed to open file %s: %w", filePath, err)
			}

			// 写入数据
			_, err = f.WriteAt(pieceData[dataOffset:dataOffset+int(writeLength)], pieceOffset)
			if err != nil {
				return fmt.Errorf("failed to write to file %s: %w", filePath, err)
			}

			// 更新偏移量和剩余长度
			pieceOffset = 0
			remaining -= writeLength
			dataOffset += int(writeLength)

			// 如果所有数据都已写入，跳出循环
			if remaining <= 0 {
				break
			}
		}
	} else {
		// 处理单文件模式
		filePath := fs.getSingleFilePath()

		// 打开文件
		f, err := fs.openFile(filePath)
		if err != nil {
			return fmt.Errorf("failed to open file %s: %w", filePath, err)
		}

		// 写入数据
		_, err = f.WriteAt(pieceData, pieceOffset)
		if err != nil {
			return fmt.Errorf("failed to write to file %s: %w", filePath, err)
		}
	}

	return nil
}

// ReadPiece 读取一个完整的区块数据从文件
// pieceIndex: 区块索引
// 返回值: 区块数据和可能的错误
func (fs *FileStorage) ReadPiece(pieceIndex int) ([]byte, error) {
	if pieceIndex < 0 || pieceIndex >= fs.metaInfo.Info.NumPieces() {
		return nil, fmt.Errorf("invalid piece index %d", pieceIndex)
	}

	// 计算区块在文件系统中的起始位置和结束位置
	pieceOffset := int64(pieceIndex) * fs.metaInfo.Info.PieceLength
	pieceLength := fs.metaInfo.Info.GetPieceLength(pieceIndex)
	pieceData := make([]byte, pieceLength)
	remaining := int64(len(pieceData))
	dataOffset := 0

	// 处理多文件模式
	if fs.isMultiFile {
		for _, file := range fs.metaInfo.Info.Files {
			// 跳过不在当前区块范围内的文件
			if pieceOffset >= file.Length {
				pieceOffset -= file.Length
				continue
			}

			// 计算文件中的读取长度
			readLength := min(remaining, file.Length-pieceOffset)

			// 获取文件路径
			filePath := fs.getFilePath(&file)

			// 打开文件
			f, err := fs.openFile(filePath)
			if err != nil {
				return nil, fmt.Errorf("failed to open file %s: %w", filePath, err)
			}

			// 读取数据
			_, err = f.ReadAt(pieceData[dataOffset:dataOffset+int(readLength)], pieceOffset)
			if err != nil {
				return nil, fmt.Errorf("failed to read from file %s: %w", filePath, err)
			}

			// 更新偏移量和剩余长度
			pieceOffset = 0
			remaining -= readLength
			dataOffset += int(readLength)

			// 如果所有数据都已读取，跳出循环
			if remaining <= 0 {
				break
			}
		}
	} else {
		// 处理单文件模式
		filePath := fs.getSingleFilePath()

		// 打开文件
		f, err := fs.openFile(filePath)
		if err != nil {
			return nil, fmt.Errorf("failed to open file %s: %w", filePath, err)
		}

		// 读取数据
		_, err = f.ReadAt(pieceData, pieceOffset)
		if err != nil {
			return nil, fmt.Errorf("failed to read from file %s: %w", filePath, err)
		}
	}

	return pieceData, nil
}

// Close 关闭所有打开的文件
// 返回值: 可能的错误
func (fs *FileStorage) Close() error {
	fs.filesMutex.Lock()
	defer fs.filesMutex.Unlock()

	var lastErr error
	for _, f := range fs.openFiles {
		err := f.Close()
		if err != nil {
			lastErr = err
		}
	}

	fs.openFiles = make(map[string]*os.File)

	return lastErr
}
