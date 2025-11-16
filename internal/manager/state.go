package manager

import (
	"bitTorrent/internal/logx"
	"encoding/json"
	"os"
)

// DownloadState 下载状态
type DownloadState struct {
	Completed []uint32 `json:"completed"`
}

// loadState 加载下载状态
// path: 状态文件路径
// return: 下载状态
func loadState(path string) (*DownloadState, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func(f *os.File) {
		err := f.Close()
		if err != nil {
			logx.Debugf("close file %s failed: %v", path, err)
		}
	}(f)
	var s DownloadState
	dec := json.NewDecoder(f)
	if err := dec.Decode(&s); err != nil {
		return nil, err
	}
	return &s, nil
}

// saveState 保存下载状态
// path: 状态文件路径
// s: 下载状态
// return: 错误信息
func saveState(path string, s *DownloadState) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	if err = enc.Encode(s); err != nil {
		err = f.Close()
		if err != nil {
			return err
		}
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(tmp, path); err != nil {
		return err
	}
	return nil
}
