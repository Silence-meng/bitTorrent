package torrent

import (
	"bitTorrent/internal/peer"
	"bitTorrent/internal/protocol"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// MagnetInfo 表示磁力链接的信息
type MagnetInfo struct {
	InfoHash    [20]byte
	DisplayName string
	Trackers    []string
	ExactSource string
}

// ParseMagnet 解析磁力链接，提取其中的信息
// link: 磁力链接字符串
// 返回值: 磁力链接信息结构体和可能的错误
func ParseMagnet(link string) (*MagnetInfo, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "magnet" {
		return nil, errors.New("not a magnet link")
	}
	q := u.Query()
	var mi MagnetInfo
	// xt may appear multiple times
	for _, xt := range q["xt"] {
		if strings.HasPrefix(xt, "urn:btih:") {
			ih := strings.TrimPrefix(xt, "urn:btih:")
			// btih can be hex (40 chars) or base32 (32 chars)
			var b []byte
			if len(ih) == 40 { // hex
				d, err := hex.DecodeString(ih)
				if err != nil {
					return nil, err
				}
				b = d
			} else { // base32 (upper-case or lower-case)
				enc := base32.StdEncoding.WithPadding(base32.NoPadding)
				d, err := enc.DecodeString(strings.ToUpper(ih))
				if err != nil {
					return nil, err
				}
				b = d
			}
			if len(b) != 20 {
				return nil, errors.New("invalid btih length")
			}
			copy(mi.InfoHash[:], b)
			break
		}
	}
	if mi.InfoHash == [20]byte{} {
		return nil, errors.New("missing btih in magnet link")
	}
	mi.DisplayName = first(q["dn"])
	mi.Trackers = q["tr"]
	mi.ExactSource = first(q["xs"]) // exact source (URL to .torrent)
	return &mi, nil
}

// first 返回字符串切片的第一个元素，如果为空则返回空字符串
// v: 字符串切片
// 返回值: 第一个元素或空字符串
func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}

// FetchTorrentFromMagnet 从磁力链接中获取 torrent 文件的元数据
// link: 磁力链接字符串
// 返回值: torrent 文件的元数据结构体和可能的错误
func FetchTorrentFromMagnet(link string) (*MetaInfo, error) {
	mi, err := ParseMagnet(link)
	if err != nil {
		return nil, err
	}
	if mi.ExactSource != "" {
		// fetch .torrent
		hc := &http.Client{Timeout: 30 * time.Second}
		resp, err := hc.Get(mi.ExactSource)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, errors.New("failed to fetch xs: status " + resp.Status)
		}
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			return nil, err
		}
		meta, err := Parse(data)
		if err != nil {
			return nil, err
		}
		// trust parsed InfoHash; if mismatch with btih, prefer parsed
		// but if parsed infohash empty, set from magnet
		if meta.InfoHash == ([20]byte{}) {
			meta.InfoHash = mi.InfoHash
			meta.InfoHashHex = hex.EncodeToString(meta.InfoHash[:])
		}
		// attach tracker list from magnet if present
		if len(mi.Trackers) > 0 {
			meta.Announce = mi.Trackers[0]
			// flatten into tiers with single per tier
			tiers := make([][]string, 0, len(mi.Trackers))
			for _, t := range mi.Trackers {
				tiers = append(tiers, []string{t})
			}
			meta.AnnounceList = tiers
		}
		return meta, nil
	}
	// 尝试通过 Tracker 获取 peers，然后使用扩展协议 ut_metadata 获取 info 字典
	if len(mi.Trackers) == 0 {
		return nil, errors.New("magnet without xs requires trackers or DHT; no trackers provided")
	}
	temp := &MetaInfo{Announce: mi.Trackers[0], AnnounceList: [][]string{}, InfoHash: mi.InfoHash}
	// 构造 AnnounceList tiers
	tiers := make([][]string, 0, len(mi.Trackers))
	for _, t := range mi.Trackers {
		tiers = append(tiers, []string{t})
	}
	temp.AnnounceList = tiers
	tc, err := NewTrackerClient(temp, 6881)
	if err != nil {
		return nil, err
	}
	_, _ = tc.StartSession(0)
	peers, err := tc.GetPeers(0)
	if err != nil {
		return nil, err
	}
	pid := tc.PeerIDBytes()
	// 逐个 peer 尝试获取 metadata
	for _, tp := range peers {
		ip := net.ParseIP(tp.IP)
		if ip == nil {
			continue
		}
		p := peer.NewPeer(ip, tp.Port, pid)
		if err := p.Connect(mi.InfoHash, pid); err != nil {
			continue
		}
		infoBytes, err := fetchInfoDictViaUtMetadata(p)
		if err != nil || len(infoBytes) == 0 {
			p.Disconnect()
			continue
		}
		// 解析 info 字典生成 MetaInfo
		val, err := protocol.Decode(infoBytes)
		if err != nil {
			p.Disconnect()
			continue
		}
		infoDict, ok := val.(protocol.BencodeDict)
		if !ok {
			p.Disconnect()
			continue
		}
		parsedInfo, err := parseInfoDict(infoDict)
		if err != nil {
			p.Disconnect()
			continue
		}
		final := &MetaInfo{
			Announce:     temp.Announce,
			AnnounceList: temp.AnnounceList,
			Info:         parsedInfo,
			RawInfo:      infoDict,
		}
		final.InfoHash, _ = calculateInfoHash(infoDict)
		final.InfoHashHex = hex.EncodeToString(final.InfoHash[:])
		// 使用 dn 作为名称（如果 info 中没有更好的）
		if final.Info != nil && final.Info.Name == "" && mi.DisplayName != "" {
			final.Info.Name = mi.DisplayName
		}
		p.Disconnect()
		return final, nil
	}
	return nil, errors.New("failed to obtain metadata via peers")
}

// ComputeInfoHashFromInfo 从 info 字典计算 infohash
// raw: info 字典的原始 Bencode 编码字节
// 返回值: infohash 数组
func ComputeInfoHashFromInfo(raw []byte) [20]byte {
	sum := sha1.Sum(raw)
	return sum
}

// ---- ut_metadata 实现 ----
// fetchInfoDictViaUtMetadata 通过 ut_metadata 扩展协议获取 info 字典
// p:  peer 连接
// 返回值: info 字典的原始 Bencode 编码字节和可能的错误
func fetchInfoDictViaUtMetadata(p *peer.Peer) ([]byte, error) {
	// 发送扩展握手（ext msg id 0）
	hs := protocol.BencodeDict{
		"m": protocol.BencodeDict{"ut_metadata": protocol.BencodeInt(1)},
		"v": protocol.BencodeString("GoTorrent 0.0.1"),
	}
	payload, _ := hs.Encode()
	p.SendMessage(peer.Message{ID: 20, Payload: append([]byte{0}, payload...)})

	utMetaID := byte(0)
	metaSize := 0
	// 等待对方扩展握手
	timeout := time.After(10 * time.Second)
WaitHandshake:
	for {
		select {
		case <-timeout:
			return nil, errors.New("metadata handshake timeout")
		case msg := <-p.IncomingMessages():
			if msg.ID != 20 || len(msg.Payload) == 0 {
				continue
			}
			if msg.Payload[0] != 0 {
				continue
			}
			// 扩展握手字典在 msg.Payload[1:]
			val, err := protocol.Decode(msg.Payload[1:])
			if err != nil {
				return nil, err
			}
			dict, ok := val.(protocol.BencodeDict)
			if !ok {
				return nil, errors.New("invalid ext handshake dict")
			}
			// 读取 m.ut_metadata
			if mval, ok2 := dict["m"]; ok2 {
				if mdict, ok3 := mval.(protocol.BencodeDict); ok3 {
					if idv, ok4 := mdict["ut_metadata"]; ok4 {
						if idint, ok5 := idv.(protocol.BencodeInt); ok5 {
							utMetaID = byte(idint)
						}
					}
				}
			}
			if szv, ok2 := dict["metadata_size"]; ok2 {
				if sz, ok3 := szv.(protocol.BencodeInt); ok3 {
					metaSize = int(sz)
				}
			}
			break WaitHandshake
		}
	}
	if utMetaID == 0 || metaSize <= 0 {
		return nil, errors.New("peer does not support ut_metadata or metadata_size missing")
	}
	pieceSize := 16 * 1024
	numPieces := (metaSize + pieceSize - 1) / pieceSize
	buf := make([]byte, metaSize)
	received := make(map[int]bool)
	// 发送请求
	for i := 0; i < numPieces; i++ {
		req := protocol.BencodeDict{
			"msg_type": protocol.BencodeInt(0),
			"piece":    protocol.BencodeInt(i),
		}
		b, _ := req.Encode()
		p.SendMessage(peer.Message{ID: 20, Payload: append([]byte{utMetaID}, b...)})
	}

	deadline := time.After(20 * time.Second)
	for len(received) < numPieces {
		select {
		case <-deadline:
			return nil, errors.New("metadata download timeout")
		case msg := <-p.IncomingMessages():
			if msg.ID != 20 || len(msg.Payload) == 0 || msg.Payload[0] != utMetaID {
				continue
			}
			headerLen, err := bencodePrefixLen(msg.Payload[1:])
			if err != nil {
				continue
			}
			hv, err := protocol.Decode(msg.Payload[1 : 1+headerLen])
			if err != nil {
				continue
			}
			hdict, ok := hv.(protocol.BencodeDict)
			if !ok {
				continue
			}
			mtv, mtok := hdict["msg_type"]
			pv, pok := hdict["piece"]
			if !mtok || !pok {
				continue
			}
			mt, mtok2 := mtv.(protocol.BencodeInt)
			pi, pok2 := pv.(protocol.BencodeInt)
			if !mtok2 || !pok2 {
				continue
			}
			if int(mt) != 1 { // piece
				continue
			}
			idx := int(pi)
			data := msg.Payload[1+headerLen:]
			off := idx * pieceSize
			end := off + len(data)
			if off >= 0 && end <= len(buf) {
				copy(buf[off:end], data)
				received[idx] = true
			}
		}
	}
	return buf, nil
}

// bencodePrefixLen 计算 bencode 字典前缀长度（payload 前缀为完整字典，后为原始数据）
// b: bencode 编码字节
// 返回值: 字典前缀长度和可能的错误
func bencodePrefixLen(b []byte) (int, error) {
	if len(b) == 0 || b[0] != 'd' {
		return 0, errors.New("not a dict")
	}
	i := 0
	stack := 0
	for i < len(b) {
		switch b[i] {
		case 'd', 'l':
			stack++
			i++
		case 'e':
			stack--
			i++
			if stack == 0 {
				return i, nil
			}
		case 'i':
			// read until 'e'
			i++
			for i < len(b) && b[i] != 'e' {
				i++
			}
			if i < len(b) {
				i++
			}
		default:
			// string: digits then ':' then data
			if b[i] < '0' || b[i] > '9' {
				return 0, errors.New("invalid bencode")
			}
			// read length
			num := 0
			for i < len(b) && b[i] >= '0' && b[i] <= '9' {
				num = num*10 + int(b[i]-'0')
				i++
			}
			if i >= len(b) || b[i] != ':' {
				return 0, errors.New("invalid string")
			}
			i++
			i += num
		}
	}
	return 0, errors.New("unterminated dict")
}

// 保留：如需支持非标准地址形式可扩展
