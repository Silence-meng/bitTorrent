package torrent

import (
	"bitTorrent/internal/protocol"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
)

// FileInfo 表示Torrent中的单个文件信息
type FileInfo struct {
	Length int64    `json:"length"`
	Path   []string `json:"path"`
}

// Info 表示Torrent文件中的info部分
type Info struct {
	Name        string     `json:"name"`             // 目录名（多文件模式）或文件名（单文件模式）
	PieceLength int64      `json:"piece length"`     // 每个区块的大小
	Pieces      string     `json:"pieces"`           // 所有区块的SHA-1哈希值连接
	Length      int64      `json:"length,omitempty"` // 单文件模式下的文件大小
	Files       []FileInfo `json:"files,omitempty"`  // 多文件模式下的文件列表
}

// MetaInfo 表示完整的Torrent元信息
type MetaInfo struct {
	Announce     string                `json:"announce"`                // Tracker服务器URL
	AnnounceList [][]string            `json:"announce-list,omitempty"` // 备用Tracker服务器列表
	CreationDate int64                 `json:"creation date,omitempty"` // 创建时间戳
	Comment      string                `json:"comment,omitempty"`       // 备注信息
	CreatedBy    string                `json:"created by,omitempty"`    // 创建者信息
	Info         *Info                 `json:"info"`                    // 核心信息部分
	InfoHash     [20]byte              `json:"info_hash"`               // Info部分的SHA-1哈希值
	InfoHashHex  string                `json:"info_hash_hex"`           // Info哈希值的十六进制字符串表示
	RawInfo      protocol.BencodeValue `json:"raw_info"`                // 原始info部分Bencode数据
}

// ParseFile 从Torrent文件路径解析元信息
// filePath: Torrent文件路径
// 返回值: Torrent元信息结构体和可能的错误
func ParseFile(filePath string) (*MetaInfo, error) {
	// 从文件路径解析Torrent元信息
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, err
	}

	return Parse(data)
}

// Parse 从字节数组解析Torrent元信息
// data: Torrent文件的字节数组
// 返回值: Torrent元信息结构体和可能的错误
func Parse(data []byte) (*MetaInfo, error) {
	// 使用Bencode解码器解码整个Torrent文件
	root, err := protocol.Decode(data)
	if err != nil {
		return nil, err
	}

	// 转换为Go原生数据类型
	dict, ok := root.(protocol.BencodeDict)
	if !ok {
		return nil, errors.New("invalid torrent file: root element is not a dictionary")
	}

	// 创建MetaInfo结构体
	metaInfo := &MetaInfo{}

	// 解析announce字段
	announce, ok := dict["announce"]
	if !ok {
		return nil, errors.New("missing announce field")
	}
	announceStr, ok := announce.(protocol.BencodeString)
	if !ok {
		return nil, errors.New("invalid torrent file: announce field is not a string")
	}
	metaInfo.Announce = string(announceStr)

	// 解析announce-list字段(可选)
	announceList, ok := dict["announce-list"]
	if ok {
		list, ok := announceList.(protocol.BencodeList)
		if !ok {
			return nil, errors.New("invalid torrent file: announce-list field is not a list")
		}
		metaInfo.AnnounceList = parseAnnounceList(list)
	}

	// 解析creation date字段(可选)
	creationDate, ok := dict["creation date"]
	if ok {
		date, ok := creationDate.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("invalid torrent file: creation date field is not an integer")
		}
		metaInfo.CreationDate = int64(date)
	}

	// 解析comment字段（可选）
	comment, ok := dict["comment"]
	if ok {
		commentStr, ok := comment.(protocol.BencodeString)
		if !ok {
			return nil, errors.New("invalid torrent file: comment field is not a string")
		}
		metaInfo.Comment = string(commentStr)
	}

	// 解析created by字段（可选）
	createdBy, ok := dict["created by"]
	if ok {
		createdByStr, ok := createdBy.(protocol.BencodeString)
		if !ok {
			return nil, errors.New("invalid torrent file: created by field is not a string")
		}
		metaInfo.CreatedBy = string(createdByStr)
	}

	// 解析info字段(必需)
	info, ok := dict["info"]
	if !ok {
		return nil, errors.New("missing info field")
	}
	// 保存原始info字段用于计算info_hash
	metaInfo.RawInfo = info

	// 计算info_hash
	hash, err := calculateInfoHash(info)
	if err != nil {
		return nil, err
	}
	metaInfo.InfoHash = hash
	metaInfo.InfoHashHex = hex.EncodeToString(hash[:])

	// 解析info结构
	infoDict, ok := info.(protocol.BencodeDict)
	if !ok {
		return nil, errors.New("invalid torrent file: info field is not a dictionary")
	}
	metaInfo.Info, err = parseInfoDict(infoDict)
	if err != nil {
		return nil, err
	}

	return metaInfo, nil
}

// parseAnnounceList 解析announce-list字段
// list: announce-list字段的Bencode列表
// 返回值: 解析后的Tracker服务器URL列表
func parseAnnounceList(list protocol.BencodeList) [][]string {
	var announceList [][]string
	for _, entry := range list {
		if subList, ok := entry.(protocol.BencodeList); ok {
			var urls []string
			for _, url := range subList {
				if urlStr, ok := url.(protocol.BencodeString); ok {
					urls = append(urls, string(urlStr))
				}
			}
			announceList = append(announceList, urls)
		}
	}
	return announceList
}

// parseInfoDict 解析info字典
// infoDict: info字段的Bencode字典
// 返回值: Info结构体和可能的错误
func parseInfoDict(infoDict protocol.BencodeDict) (*Info, error) {
	info := &Info{}
	// 解析name字段
	name, ok := infoDict["name"]
	if !ok {
		return nil, errors.New("missing name field in info dictionary")
	}
	nameStr, ok := name.(protocol.BencodeString)
	if !ok {
		return nil, errors.New("invalid torrent file: name field is not a string")
	}
	info.Name = string(nameStr)

	// 解析piece length字段
	pieceLength, ok := infoDict["piece length"]
	if !ok {
		return nil, errors.New("missing piece length field in info dictionary")
	}
	pieceLengthInt, ok := pieceLength.(protocol.BencodeInt)
	if !ok {
		return nil, errors.New("invalid torrent file: piece length field is not an integer")
	}
	info.PieceLength = int64(pieceLengthInt)

	// 解析pieces字段
	pieces, ok := infoDict["pieces"]
	if !ok {
		return nil, errors.New("missing pieces field in info dictionary")
	}
	piecesStr, ok := pieces.(protocol.BencodeString)
	if !ok {
		return nil, errors.New("invalid torrent file: pieces field is not a string")
	}
	info.Pieces = string(piecesStr)

	// 检查pieces字段长度是否是20的倍数（每个SHA-1哈希值20字节）
	if len(info.Pieces)%20 != 0 {
		return nil, errors.New("invalid pieces field: length is not a multiple of 20")
	}

	// 解析单文件模式或多文件模式
	length, hasLength := infoDict["length"]
	files, hasFiles := infoDict["files"]
	if hasLength && !hasFiles {
		// 单文件模式
		lengthInt, ok := length.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("invalid torrent file: length field is not an integer")
		}
		info.Length = int64(lengthInt)
	} else if hasFiles && !hasLength {
		// 多文件模式
		filesList, ok := files.(protocol.BencodeList)
		if !ok {
			return nil, errors.New("invalid torrent file: files field is not a list")
		}
		var err error
		info.Files, err = parseFilesList(filesList)
		if err != nil {
			return nil, err
		}
	} else {
		return nil, errors.New("invalid torrent file: must have either length or files field")
	}

	return info, nil
}

// parseFilesList 解析files字段（多文件模式）
// fileList: files字段的Bencode列表
// 返回值: 文件信息结构体数组和可能的错误
func parseFilesList(fileList protocol.BencodeList) ([]FileInfo, error) {
	files := make([]FileInfo, 0, len(fileList))
	for _, fileDict := range fileList {
		fileDict, ok := fileDict.(protocol.BencodeDict)
		if !ok {
			return nil, errors.New("invalid torrent file: files field is not a list of dictionaries")
		}

		fileInfo := FileInfo{}

		// 解析文件长度
		fileLength, ok := fileDict["length"]
		if !ok {
			return nil, errors.New("missing length field in file info dictionary")
		}
		fileLengthInt, ok := fileLength.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("invalid torrent file: length field is not an integer")
		}
		fileInfo.Length = int64(fileLengthInt)

		// 解析文件路径
		filePath, ok := fileDict["path"]
		if !ok {
			return nil, errors.New("missing path field in file info dictionary")
		}
		filePathList, ok := filePath.(protocol.BencodeList)
		if !ok {
			return nil, errors.New("invalid torrent file: path field is not a list of strings")
		}
		fileInfo.Path = make([]string, 0, len(filePathList))
		for _, pathPart := range filePathList {
			pathPartStr, ok := pathPart.(protocol.BencodeString)
			if !ok {
				return nil, errors.New("invalid torrent file: path field is not a list of strings")
			}
			fileInfo.Path = append(fileInfo.Path, string(pathPartStr))
		}
		files = append(files, fileInfo)
	}
	return files, nil
}

// calculateInfoHash 计算info字典的SHA-1哈希值
// info: info字段的Bencode值
// 返回值: info字典的SHA-1哈希值和可能的错误
func calculateInfoHash(info protocol.BencodeValue) ([20]byte, error) {
	// 对info字典进行Bencode编码
	encodedInfo, err := info.Encode()
	if err != nil {
		return [20]byte{}, err
	}

	// 计算SHA-1哈希值
	infoHash := sha1.Sum(encodedInfo)
	return infoHash, nil
}

// GetPieceHashes 返回所有piece的哈希值数组
// 返回值: 所有piece的哈希值数组
func (mi *MetaInfo) GetPieceHashes() [][20]byte {
	pieceHashes := make([][20]byte, 0, len(mi.Info.Pieces)/20)
	for i := 0; i < len(mi.Info.Pieces); i += 20 {
		var hash [20]byte
		copy(hash[:], mi.Info.Pieces[i:i+20])
		pieceHashes = append(pieceHashes, hash)
	}
	return pieceHashes
}

// GetTotalSize 返回Torrent文件的总大小（单文件模式或多文件模式）
func (mi *MetaInfo) GetTotalSize() int64 {
	// 单文件模式
	if mi.Info.Length > 0 {
		return mi.Info.Length
	}

	// 多文件模式
	totalSize := int64(0)
	for _, file := range mi.Info.Files {
		totalSize += file.Length
	}
	return totalSize
}

// GetOutputPath 返回Torrent文件的输出路径（单文件模式或多文件模式）
// saveDir: 保存目录路径
// 返回值: Torrent文件的输出路径
func (mi *MetaInfo) GetOutputPath(saveDir string) string {
	// 单文件模式，返回文件名
	if mi.Info.Length > 0 {
		return filepath.Join(saveDir, mi.Info.Name)
	}

	// 多文件模式，返回目录名
	return filepath.Join(saveDir, mi.Info.Name)
}

// IsMultiFile 返回Torrent文件是否为多文件模式
func (mi *MetaInfo) IsMultiFile() bool {
	return len(mi.Info.Files) > 0
}

// CreateOutputDirectory 创建Torrent文件的输出目录（多文件模式）
// saveDir: 保存目录路径
// 返回值: 可能的错误
func (mi *MetaInfo) CreateOutputDirectory(saveDir string) error {
	if mi.IsMultiFile() {
		// 多文件模式需要创建目录
		dirPath := filepath.Join(saveDir, mi.Info.Name)
		return os.MkdirAll(dirPath, 0755)
	}
	return nil
}

// NumPieces 返回Torrent文件的总piece数
func (info *Info) NumPieces() int {
	return len(info.Pieces) / 20
}

// GetPieceLength 返回Torrent文件中指定piece的长度
// pieceIndex: piece索引
// 返回值: 指定piece的长度
func (info *Info) GetPieceLength(pieceIndex int) int {
	if pieceIndex == info.NumPieces()-1 {
		return int(info.Length % info.PieceLength)
	}
	return int(info.PieceLength)
}
