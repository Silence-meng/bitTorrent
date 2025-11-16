package peer

import (
	"net"
	"sync"
)

// PeerManager 管理所有连接的peer
type PeerManager struct {
	peers   map[string]*Peer
	mu      sync.RWMutex
	maxConn int
}

// NewPeerManager 创建一个新的PeerManager实例
func NewPeerManager() *PeerManager {
	return &PeerManager{peers: make(map[string]*Peer)}
}

// AddPeer 添加一个peer到管理器
func (pm *PeerManager) AddPeer(p *Peer) {
	pm.mu.Lock()
	pm.peers[p.Address()] = p
	pm.mu.Unlock()
}

// RemovePeer 从管理器中移除一个peer
func (pm *PeerManager) RemovePeer(addr string) {
	pm.mu.Lock()
	delete(pm.peers, addr)
	pm.mu.Unlock()
}

// RemovePeerDisconnect 从管理器中移除一个peer并断开连接
// addr: peer的地址
func (pm *PeerManager) RemovePeerDisconnect(addr string) {
	pm.mu.Lock()
	if p, ok := pm.peers[addr]; ok {
		p.Disconnect()
		delete(pm.peers, addr)
	}
	pm.mu.Unlock()
}

// ListPeers 返回所有peer的列表
func (pm *PeerManager) ListPeers() []*Peer {
	pm.mu.RLock()
	res := make([]*Peer, 0, len(pm.peers))
	for _, p := range pm.peers {
		res = append(res, p)
	}
	pm.mu.RUnlock()
	return res
}

// Addr 表示peer的地址
type Addr struct {
	IP   string
	Port uint16
}

// ConnectFromAddrs 从tracker获取的peer列表中尝试连接
// peers: tracker返回的peer列表
// infoHash:  torrent文件的info hash
// peerID: 当前peer的id
// 返回成功连接的peer列表
func (pm *PeerManager) ConnectFromAddrs(peers []Addr, infoHash [20]byte, peerID [20]byte) []*Peer {
	var result []*Peer
	var wg sync.WaitGroup
	ch := make(chan *Peer, len(peers))
	for i, tp := range peers {
		if pm.maxConn > 0 && i >= pm.maxConn {
			break
		}
		wg.Add(1)
		go func(tp Addr) {
			defer wg.Done()
			ip := net.ParseIP(tp.IP)
			if ip == nil {
				ch <- nil
				return
			}
			p := NewPeer(ip, tp.Port, peerID)
			if err := p.Connect(infoHash, peerID); err != nil {
				ch <- nil
				return
			}
			ch <- p
		}(tp)
	}
	wg.Wait()
	close(ch)
	for p := range ch {
		if p != nil {
			pm.AddPeer(p)
			result = append(result, p)
		}
	}
	return result
}

// SetMaxConnections 设置最大连接数
// n: 最大连接数
func (pm *PeerManager) SetMaxConnections(n int) {
	pm.maxConn = n
}
