package dht

import (
	"bitTorrent/internal/logx"
	"bitTorrent/internal/peer"
	"bitTorrent/internal/protocol"
	"crypto/rand"
	"net"
	"time"
)

// Client is a DHT client that resolves peers for a torrent.
type Client struct {
	bootstrap    []string
	timeout      time.Duration
	announcePort uint16
}

// New creates a new DHT client with the default settings.
func New(timeout time.Duration, port uint16) *Client {
	return &Client{
		bootstrap: []string{
			"router.bittorrent.com:6881",
			"router.utorrent.com:6881",
		},
		timeout:      timeout,
		announcePort: port,
	}
}

// ResolvePeers resolves peers for the given torrent info hash.
func (c *Client) ResolvePeers(infoHash [20]byte, max int) ([]peer.Addr, error) {
	nodeID := make([]byte, 20)
	_, _ = rand.Read(nodeID)
	type node struct{ host string }
	q := make([]node, 0, 64)
	for _, b := range c.bootstrap {
		q = append(q, node{host: b})
	}
	visited := map[string]bool{}
	peers := make([]peer.Addr, 0, max)
	deadline := time.Now().Add(c.timeout)
	for len(q) > 0 && len(peers) < max && time.Now().Before(deadline) {
		cur := q[0]
		q = q[1:]
		if visited[cur.host] {
			continue
		}
		visited[cur.host] = true
		addrs, next, token := c.getPeersFromNode(cur.host, nodeID, infoHash)
		for _, a := range addrs {
			peers = append(peers, a)
			if len(peers) >= max {
				break
			}
		}
		if token != "" {
			c.announcePeer(cur.host, nodeID, infoHash, c.announcePort, token, false)
		}
		for _, n := range next {
			if !visited[n] {
				q = append(q, node{host: n})
			}
		}
		if len(addrs) == 0 && len(next) > 0 {
			fn := c.findNode(cur.host, nodeID, infoHash)
			for _, n := range fn {
				if !visited[n] {
					q = append(q, node{host: n})
				}
			}
		}
	}
	return peers, nil
}

// getPeersFromNode sends a get_peers request to the given DHT node and returns the peers, next nodes, and token.
func (c *Client) getPeersFromNode(host string, nodeID []byte, infoHash [20]byte) ([]peer.Addr, []string, string) {
	udpAddr, err := net.ResolveUDPAddr("udp", host)
	if err != nil {
		return nil, nil, ""
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil, nil, ""
	}
	defer func(conn *net.UDPConn) {
		err := conn.Close()
		if err != nil {
			logx.Debugf("Failed to close UDP connection: %v", err)
		}
	}(conn)
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	tx := make([]byte, 2)
	_, _ = rand.Read(tx)
	args := protocol.BencodeDict{
		"id":        protocol.BencodeString(string(nodeID)),
		"info_hash": protocol.BencodeString(string(infoHash[:])),
	}
	msg := protocol.BencodeDict{
		"t": protocol.BencodeString(string(tx)),
		"y": protocol.BencodeString("q"),
		"q": protocol.BencodeString("get_peers"),
		"a": args,
	}
	b, _ := msg.Encode()
	_, err = conn.Write(b)
	if err != nil {
		return nil, nil, ""
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil || n == 0 {
		return nil, nil, ""
	}
	val, err := protocol.Decode(buf[:n])
	if err != nil {
		return nil, nil, ""
	}
	dict, ok := val.(protocol.BencodeDict)
	if !ok {
		return nil, nil, ""
	}
	rv, ok := dict["r"]
	if !ok {
		return nil, nil, ""
	}
	rdict, ok := rv.(protocol.BencodeDict)
	if !ok {
		return nil, nil, ""
	}
	resPeers := []peer.Addr{}
	next := []string{}
	tok := ""
	if tv, ok := rdict["token"]; ok {
		if ts, ok2 := tv.(protocol.BencodeString); ok2 {
			tok = string(ts)
		}
	}
	if vv, ok := rdict["values"]; ok {
		lst, ok := vv.(protocol.BencodeList)
		if ok {
			for _, it := range lst {
				s, ok := it.(protocol.BencodeString)
				if !ok {
					continue
				}
				b := []byte(s)
				if len(b) != 6 {
					continue
				}
				ip := net.IPv4(b[0], b[1], b[2], b[3]).String()
				port := uint16(b[4])<<8 | uint16(b[5])
				resPeers = append(resPeers, peer.Addr{IP: ip, Port: port})
			}
		}
	}
	if nv, ok := rdict["nodes"]; ok {
		s, ok := nv.(protocol.BencodeString)
		if ok {
			b := []byte(s)
			for i := 0; i+26 <= len(b); i += 26 {
				ip := net.IPv4(b[i+20], b[i+21], b[i+22], b[i+23]).String()
				port := uint16(b[i+24])<<8 | uint16(b[i+25])
				next = append(next, ip+":"+itoa(int(port)))
			}
		}
	}
	return resPeers, next, tok
}

// itoa converts an integer to a string.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := make([]byte, 0, 6)
	x := n
	buf := make([]byte, 0, 6)
	for x > 0 {
		buf = append(buf, byte('0'+x%10))
		x /= 10
	}
	for i := len(buf) - 1; i >= 0; i-- {
		s = append(s, buf[i])
	}
	return string(s)
}

// findNode sends a find_node request to the given DHT node and returns the next nodes.
func (c *Client) findNode(host string, nodeID []byte, target [20]byte) []string {
	udpAddr, err := net.ResolveUDPAddr("udp", host)
	if err != nil {
		return nil
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return nil
	}
	defer func(conn *net.UDPConn) {
		err := conn.Close()
		if err != nil {
			logx.Debugf("Failed to close UDP connection: %v", err)
		}
	}(conn)
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	tx := make([]byte, 2)
	_, _ = rand.Read(tx)
	args := protocol.BencodeDict{
		"id":     protocol.BencodeString(string(nodeID)),
		"target": protocol.BencodeString(string(target[:])),
	}
	msg := protocol.BencodeDict{
		"t": protocol.BencodeString(string(tx)),
		"y": protocol.BencodeString("q"),
		"q": protocol.BencodeString("find_node"),
		"a": args,
	}
	b, _ := msg.Encode()
	_, err = conn.Write(b)
	if err != nil {
		return nil
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil || n == 0 {
		return nil
	}
	val, err := protocol.Decode(buf[:n])
	if err != nil {
		return nil
	}
	dict, ok := val.(protocol.BencodeDict)
	if !ok {
		return nil
	}
	rv, ok := dict["r"]
	if !ok {
		return nil
	}
	rdict, ok := rv.(protocol.BencodeDict)
	if !ok {
		return nil
	}
	var res []string
	if nv, ok := rdict["nodes"]; ok {
		s, ok := nv.(protocol.BencodeString)
		if ok {
			b := []byte(s)
			for i := 0; i+26 <= len(b); i += 26 {
				ip := net.IPv4(b[i+20], b[i+21], b[i+22], b[i+23]).String()
				port := uint16(b[i+24])<<8 | uint16(b[i+25])
				res = append(res, ip+":"+itoa(int(port)))
			}
		}
	}
	return res
}

// announcePeer sends an announce_peer request to the given DHT node.
func (c *Client) announcePeer(host string, nodeID []byte, infoHash [20]byte, port uint16, token string, implied bool) {
	if port == 0 {
		return
	}
	udpAddr, err := net.ResolveUDPAddr("udp", host)
	if err != nil {
		return
	}
	conn, err := net.DialUDP("udp", nil, udpAddr)
	if err != nil {
		return
	}
	defer func(conn *net.UDPConn) {
		err := conn.Close()
		if err != nil {
			logx.Debugf("Failed to close UDP connection: %v", err)
		}
	}(conn)
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	tx := make([]byte, 2)
	_, _ = rand.Read(tx)
	args := protocol.BencodeDict{
		"id":        protocol.BencodeString(string(nodeID)),
		"info_hash": protocol.BencodeString(string(infoHash[:])),
		"port":      protocol.BencodeInt(port),
		"implied_port": protocol.BencodeInt(func() int {
			if implied {
				return 1
			}
			return 0
		}()),
		"token": protocol.BencodeString(token),
	}
	msg := protocol.BencodeDict{
		"t": protocol.BencodeString(string(tx)),
		"y": protocol.BencodeString("q"),
		"q": protocol.BencodeString("announce_peer"),
		"a": args,
	}
	b, _ := msg.Encode()
	_, _ = conn.Write(b)
}

// aPort returns the port of the first peer in the list.
func aPort(peers []peer.Addr) uint16 {
	if len(peers) == 0 {
		return 0
	}
	return peers[0].Port
}
