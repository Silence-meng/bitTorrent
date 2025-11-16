package torrent

import (
	"bitTorrent/internal/logx"
	"bitTorrent/internal/protocol"
	"bitTorrent/internal/util"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Peer 表示一个BitTorrent协议中的peer节点
type Peer struct {
	IP   string `json:"ip"`
	Port uint16 `json:"port"`
	ID   string `json:"id,omitempty"` // 可选， peer ID
}

// TrackerResponse 表示Tracker节点返回的响应
type TrackerResponse struct {
	Interval     int    `json:"interval"`                // 建议的peer更新时间间隔，单位秒
	MinInterval  int    `json:"min interval,omitempty"`  // 可选， 最小peer更新时间间隔，单位秒
	TrackerID    string `json:"tracker id,omitempty"`    // 可选， tracker ID
	Complete     int    `json:"complete,omitempty"`      // 可选， 已完成下载的peer数量
	Incomplete   int    `json:"incomplete,omitempty"`    // 可选， 未完成下载的peer数量
	Peers        []Peer `json:"peers,omitempty"`         // 可选， peer节点列表
	PeersCompact string `json:"peers compact,omitempty"` // 可选， peer节点列表的紧凑表示
}

// TrackerClient 表示Tracker节点的客户端，用于与Tracker节点进行通信
type TrackerClient struct {
	metaInfo        *MetaInfo
	httpClient      *http.Client
	peerID          string
	localPort       uint16
	trackerID       string
	sessionStarted  time.Time
	currentAnnounce string
	httpTimeout     time.Duration
	udpTimeout      time.Duration
	numwant         int
}

// NewTrackerClient 创建一个新的TrackerClient实例
// metaInfo: Torrent元信息结构体
// localPort: 本地监听端口号
// 返回值: TrackerClient实例和可能的错误
func NewTrackerClient(metaInfo *MetaInfo, localPort uint16) (*TrackerClient, error) {
	// 生成随机的peer ID
	peerID, err := generatePeerID()
	if err != nil {
		return nil, err
	}

	client := &TrackerClient{
		metaInfo:       metaInfo,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
		peerID:         peerID,
		localPort:      localPort,
		sessionStarted: time.Now(),
		httpTimeout:    10 * time.Second,
		udpTimeout:     10 * time.Second,
		numwant:        50,
	}

	return client, nil
}

// generatePeerID 生成一个随机的20字节的peer ID
// 返回值: 20字节的peer ID字符串和可能的错误
func generatePeerID() (string, error) {
	// 创建一个20字节的随机ID
	// 前缀使用“-GT0001-”表示GoTorrent v0.0.1
	peerID := make([]byte, 20)
	copy(peerID[:8], []byte("-GT0001-"))

	// 填充剩余的随机字节
	_, err := rand.Read(peerID[8:])
	if err != nil {
		return "", err
	}

	return string(peerID), nil
}

// Announce 向Tracker节点发送announce请求，获取peer列表
// event 表示事件类型，例如"started", "completed", "stopped", "empty"等
// uploaded: 已上传字节数
// downloaded: 已下载字节数
// left: 剩余字节数
// 返回值: Tracker响应结构体和可能的错误
func (tc *TrackerClient) Announce(event string, uploaded, downloaded, left int64) (*TrackerResponse, error) {
	u, err := url.Parse(tc.metaInfo.Announce)
	if err != nil {
		return nil, err
	}
	if u.Scheme == "udp" {
		r, err := udpAnnounce(u.Host, tc.metaInfo.InfoHash, tc.peerID, tc.localPort, uploaded, downloaded, left, event, tc.numwant, tc.udpTimeout)
		if err == nil {
			return r, nil
		}
		for _, tier := range tc.metaInfo.AnnounceList {
			for _, alt := range tier {
				uu, e2 := url.Parse(alt)
				if e2 != nil {
					continue
				}
				if uu.Scheme != "udp" {
					continue
				}
				r, err = udpAnnounce(uu.Host, tc.metaInfo.InfoHash, tc.peerID, tc.localPort, uploaded, downloaded, left, event, tc.numwant, tc.udpTimeout)
				if err == nil {
					return r, nil
				}
			}
		}
		return nil, err
	}
	announceURL, err := tc.buildAnnounceURL(event, uploaded, downloaded, left)
	if err != nil {
		return nil, err
	}
	tc.currentAnnounce = announceURL
	timeouts := []time.Duration{tc.httpTimeout, tc.httpTimeout * 2}
	var resp *http.Response
	for _, to := range timeouts {
		r, e := tc.doGetWithTimeout(announceURL, to)
		if e == nil {
			resp = r
			break
		}
	}
	if resp == nil {
		for _, tier := range tc.metaInfo.AnnounceList {
			for _, alt := range tier {
				altURL, altErr := tc.buildAnnounceURLWithBase(alt, event, uploaded, downloaded, left)
				if altErr != nil {
					continue
				}
				tc.currentAnnounce = altURL
				for _, to := range timeouts {
					r, e := tc.doGetWithTimeout(altURL, to)
					if e == nil {
						resp = r
						goto GotHttp
					}
				}
			}
		}
		return nil, err
	}
GotHttp:
	defer func(Body io.ReadCloser) {
		err := Body.Close()
		if err != nil {
			logx.Debugf("failed to close response body: %v\n", err)
		}
	}(resp.Body)

	// 检查响应状态码
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status code: %d", resp.StatusCode)
	}

	// 读取响应体
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	// 解析Bencode响应
	trackerResp, err := tc.parseTrackerResponse(body)
	if err != nil {
		return nil, err
	}

	// 更新tracker ID
	if trackerResp.TrackerID != "" {
		tc.trackerID = trackerResp.TrackerID
	}

	return trackerResp, nil
}

// buildAnnounceURL 构建announce URL，使用当前的tracker URL
// event 表示事件类型，例如"started", "completed", "stopped", "empty"等
// uploaded: 已上传字节数
// downloaded: 已下载字节数
// left: 剩余字节数
// 返回值: 完整的announce URL字符串和可能的错误
func (tc *TrackerClient) buildAnnounceURL(event string, uploaded, downloaded, left int64) (string, error) {
	// 构建announce URL
	baseURL, err := url.Parse(tc.metaInfo.Announce)
	if err != nil {
		return "", err
	}

	// 手工构造查询字符串，确保 info_hash/peer_id 采用字节级百分号编码（%XX，不使用 '+'）
	parts := []string{
		"info_hash=" + util.PercentEncodeBytes(tc.metaInfo.InfoHash[:]),
		"peer_id=" + util.PercentEncodeBytes([]byte(tc.peerID)),
		"port=" + strconv.FormatUint(uint64(tc.localPort), 10),
		"uploaded=" + strconv.FormatInt(uploaded, 10),
		"downloaded=" + strconv.FormatInt(downloaded, 10),
		"left=" + strconv.FormatInt(left, 10),
		"compact=1",
		"no_peer_id=1",
		"numwant=" + strconv.Itoa(tc.numwant),
	}
	if event != "" {
		parts = append(parts, "event="+event)
	}
	if tc.trackerID != "" {
		parts = append(parts, "tracker_id="+tc.trackerID)
	}
	baseURL.RawQuery = strings.Join(parts, "&")
	return baseURL.String(), nil
}

// buildAnnounceURLWithBase 构建announce URL，使用指定的base URL
// base: 基础URL字符串
// event 表示事件类型，例如"started", "completed", "stopped", "empty"等
// uploaded: 已上传字节数
// downloaded: 已下载字节数
// left: 剩余字节数
// 返回值: 完整的announce URL字符串和可能的错误
func (tc *TrackerClient) buildAnnounceURLWithBase(base string, event string, uploaded, downloaded, left int64) (string, error) {
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	parts := []string{
		"info_hash=" + util.PercentEncodeBytes(tc.metaInfo.InfoHash[:]),
		"peer_id=" + util.PercentEncodeBytes([]byte(tc.peerID)),
		"port=" + strconv.FormatUint(uint64(tc.localPort), 10),
		"uploaded=" + strconv.FormatInt(uploaded, 10),
		"downloaded=" + strconv.FormatInt(downloaded, 10),
		"left=" + strconv.FormatInt(left, 10),
		"compact=1",
		"no_peer_id=1",
		"numwant=" + strconv.Itoa(tc.numwant),
	}
	if event != "" {
		parts = append(parts, "event="+event)
	}
	if tc.trackerID != "" {
		parts = append(parts, "tracker_id="+tc.trackerID)
	}
	baseURL.RawQuery = strings.Join(parts, "&")
	return baseURL.String(), nil
}

// doGetWithTimeout 发送GET请求并设置超时时间
// u: 请求URL
// timeout: 请求超时时间
// 返回值: HTTP响应结构体和可能的错误
func (tc *TrackerClient) doGetWithTimeout(u string, timeout time.Duration) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GoTorrent/0.0.1")
	req.Header.Set("Connection", "close")
	return tc.httpClient.Do(req)
}

// SetHTTPTimeout 设置HTTP请求超时时间
// d: HTTP请求超时时间
func (tc *TrackerClient) SetHTTPTimeout(d time.Duration) {
	tc.httpTimeout = d
}

// SetUDPTimeout 设置UDP请求超时时间
// d: UDP请求超时时间
func (tc *TrackerClient) SetUDPTimeout(d time.Duration) {
	tc.udpTimeout = d
}

// SetNumwant 设置请求的peer数量
// n: 请求的peer数量
func (tc *TrackerClient) SetNumwant(n int) {
	tc.numwant = n
}

// parseTrackerResponse 解析Tracker节点返回的Bencode响应
// data: Tracker节点返回的Bencode响应数据
// 返回值: 解析后的Tracker响应结构体和可能的错误
func (tc *TrackerClient) parseTrackerResponse(data []byte) (*TrackerResponse, error) {
	// 解析Bencode响应
	decoded, err := protocol.Decode(data)
	if err != nil {
		return nil, err
	}

	// 转换为字典
	dict, ok := decoded.(protocol.BencodeDict)
	if !ok {
		return nil, errors.New("tracker response is not a dictionary")
	}

	// 检查是否有错误
	errorVal, hasError := dict["failure reason"]
	if hasError {
		errorStr, ok := errorVal.(protocol.BencodeString)
		if !ok {
			return nil, errors.New("failure reason is not a string")
		}
		return nil, errors.New(string(errorStr))
	}

	trackerResp := &TrackerResponse{}

	// 解析interval
	intervalVal, hasInterval := dict["interval"]
	if hasInterval {
		intervalInt, ok := intervalVal.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("interval is not an integer")
		}
		trackerResp.Interval = int(intervalInt)
	}

	// 解析min interval
	minIntervalVal, hasMinInterval := dict["min interval"]
	if hasMinInterval {
		minIntervalInt, ok := minIntervalVal.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("min interval is not an integer")
		}
		trackerResp.MinInterval = int(minIntervalInt)
	}

	// 解析tracker id
	trackerIDVal, hasTrackerID := dict["tracker id"]
	if hasTrackerID {
		trackerIDStr, ok := trackerIDVal.(protocol.BencodeString)
		if !ok {
			return nil, errors.New("tracker id is not a string")
		}
		trackerResp.TrackerID = string(trackerIDStr)
	}

	// 解析complete
	completeVal, hasComplete := dict["complete"]
	if hasComplete {
		completeInt, ok := completeVal.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("complete is not an integer")
		}
		trackerResp.Complete = int(completeInt)
	}

	// 解析incomplete
	incompleteVal, hasIncomplete := dict["incomplete"]
	if hasIncomplete {
		incompleteInt, ok := incompleteVal.(protocol.BencodeInt)
		if !ok {
			return nil, errors.New("incomplete is not an integer")
		}
		trackerResp.Incomplete = int(incompleteInt)
	}

	// 解析peers(优先使用紧凑格式)
	peersVal, hasPeers := dict["peers"]
	if hasPeers {
		// 尝试解析为紧凑格式（字符串）
		peersStr, isString := peersVal.(protocol.BencodeString)
		if isString {
			// 解析紧凑格式的peer列表
			trackerResp.Peers = parseCompactPeers(string(peersStr))
		} else {
			// 尝试解析为字典格式
			peersList, isList := peersVal.(protocol.BencodeList)
			if isList {
				trackerResp.Peers = parseDictionaryPeers(peersList)
			}
		}
	}

	return trackerResp, nil
}

// parseCompactPeers 解析紧凑格式的peer列表
// 紧凑格式中每个peer由6字节组成：4字节IP地址 + 2字节端口号
func parseCompactPeers(compactPeers string) []Peer {
	var peers []Peer
	peerDate := []byte(compactPeers)

	// 每个peer由6字节组成
	for i := 0; i+6 <= len(compactPeers); i += 6 {
		// 解析IP地址（4字节）
		ip := fmt.Sprintf("%d.%d.%d.%d",
			peerDate[i],
			peerDate[i+1],
			peerDate[i+2],
			peerDate[i+3],
		)

		// 解析端口号（2字节，大端序）
		port := binary.BigEndian.Uint16(peerDate[i+4 : i+6])
		peers = append(peers, Peer{
			IP:   ip,
			Port: port,
		})
	}

	return peers
}

// parseDictionaryPeers 解析字典格式的peer列表
// peerList: peer列表的Bencode列表
// 返回值: 解析后的peer结构体数组
func parseDictionaryPeers(peerList protocol.BencodeList) []Peer {
	var peers []Peer
	for _, peerVal := range peerList {
		peerDict, ok := peerVal.(protocol.BencodeDict)
		if !ok {
			continue // 跳过无效的peer项
		}

		// 解析IP地址（4字节）
		ipVal, hasIP := peerDict["ip"]
		if !hasIP {
			continue // 缺少IP字段
		}
		ipStr, ok := ipVal.(protocol.BencodeString)
		if !ok {
			continue // IP字段不是字符串
		}

		// 解析端口号（2字节，大端序）
		portVal, hasPort := peerDict["port"]
		if !hasPort {
			continue // 缺少端口字段
		}
		portInt, ok := portVal.(protocol.BencodeInt)
		if !ok {
			continue // 端口字段不是整数
		}

		// 解析peer ID（可选）
		var peerID string
		peerIDVal, hasPeerID := peerDict["peer id"]
		if hasPeerID {
			peerIDStr, ok := peerIDVal.(protocol.BencodeString)
			if ok {
				peerID = string(peerIDStr)
			}
		}

		peers = append(peers, Peer{
			IP:   string(ipStr),
			Port: uint16(portInt),
			ID:   peerID,
		})
	}

	return peers
}

// StartSession 开始一个新的Tracker会话（发送started事件）
// left: 客户端还需下载的字节数
// 返回值: Tracker响应结构体和可能的错误
func (tc *TrackerClient) StartSession(left int64) (*TrackerResponse, error) {
	return tc.Announce("started", 0, 0, left)
}

// StopSession 结束当前Tracker会话（发送stopped事件）
// uploaded: 客户端已上传的字节数
// downloaded: 客户端已下载的字节数
// left: 客户端还需下载的字节数
// 返回值: Tracker响应结构体和可能的错误
func (tc *TrackerClient) StopSession(uploaded, downloaded, left int64) (*TrackerResponse, error) {
	return tc.Announce("stopped", uploaded, downloaded, left)
}

// CompletedDownload 通知Tracker下载完成（发送completed事件）
// uploaded: 客户端已上传的字节数
// downloaded: 客户端已下载的字节数
// 返回值: Tracker响应结构体和可能的错误
func (tc *TrackerClient) CompletedDownload(uploaded, downloaded int64) (*TrackerResponse, error) {
	return tc.Announce("completed", uploaded, downloaded, 0)
}

// UpdateTracker 定期更新Tracker会话状态（不发送特定事件）
// uploaded: 客户端已上传的字节数
// downloaded: 客户端已下载的字节数
// left: 客户端还需下载的字节数
// 返回值: Tracker响应结构体和可能的错误
func (tc *TrackerClient) UpdateTracker(uploaded, downloaded, left int64) (*TrackerResponse, error) {
	return tc.Announce("", uploaded, downloaded, left)
}

// GetPeers 获取当前Torrent可用的peer列表（发送empty事件）
// left: 客户端还需下载的字节数
// 返回值: 可用peer列表和可能的错误
func (tc *TrackerClient) GetPeers(left int64) ([]Peer, error) {
	// 发送announce请求，获取peers列表
	resp, err := tc.Announce("", 0, 0, left)
	if err != nil {
		return nil, err
	}
	return resp.Peers, nil
}

// GetSessionDuration 获取当前会话持续时间
// 返回值: 当前会话持续时间
func (tc *TrackerClient) GetSessionDuration() time.Duration {
	return time.Since(tc.sessionStarted)
}

// PeerIDBytes 返回当前Tracker客户端的peer ID字节数组
// 返回值: 当前Tracker客户端的peer ID字节数组
func (tc *TrackerClient) PeerIDBytes() [20]byte {
	var id [20]byte
	copy(id[:], []byte(tc.peerID))
	return id
}

// CurrentAnnounceURL 获取当前正在使用的announce URL
// 返回值: 当前正在使用的announce URL
func (tc *TrackerClient) CurrentAnnounceURL() string {
	return tc.currentAnnounce
}
