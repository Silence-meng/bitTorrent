package client

import (
	"bitTorrent/internal/dht"
	"bitTorrent/internal/logx"
	"bitTorrent/internal/manager"
	"bitTorrent/internal/peer"
	"bitTorrent/internal/torrent"
	"fmt"
	"net"
	"time"
)

// Client is a torrent client that downloads a torrent.
type Client struct {
	metaInfo     *torrent.MetaInfo
	pieceManager *manager.PieceManager
	peerManager  *peer.PeerManager
	dhtTimeout   time.Duration
	maxPeers     int
	peerID       [20]byte
	httpTimeout  time.Duration
	udpTimeout   time.Duration
	numwant      int
}

// Settings holds the settings for the torrent client.
type Settings struct {
	Pipeline    int
	DHTTimeout  time.Duration
	MaxPeers    int
	HTTPTimeout time.Duration
	UDPTimeout  time.Duration
	Numwant     int
}

// NewClient creates a new torrent client with the default settings.
func NewClient(metaInfo *torrent.MetaInfo, storageDir string) (*Client, error) {
	pm, err := manager.NewPieceManager(metaInfo, storageDir, nil)
	if err != nil {
		return nil, err
	}
	return &Client{
		metaInfo:     metaInfo,
		pieceManager: pm,
		peerManager:  peer.NewPeerManager(),
	}, nil
}

// NewClientWith creates a new torrent client with the given settings.
func NewClientWith(metaInfo *torrent.MetaInfo, storageDir string, s Settings) (*Client, error) {
	pm, err := manager.NewPieceManager(metaInfo, storageDir, nil)
	if err != nil {
		return nil, err
	}
	if s.Pipeline > 0 {
		pm.SetMaxInFlight(s.Pipeline)
	}
	c := &Client{
		metaInfo:     metaInfo,
		pieceManager: pm,
		peerManager:  peer.NewPeerManager(),
		dhtTimeout:   s.DHTTimeout,
		maxPeers:     s.MaxPeers,
		httpTimeout:  s.HTTPTimeout,
		udpTimeout:   s.UDPTimeout,
		numwant:      s.Numwant,
	}
	if c.dhtTimeout == 0 {
		c.dhtTimeout = 20 * time.Second
	}
	if c.httpTimeout == 0 {
		c.httpTimeout = 10 * time.Second
	}
	if c.udpTimeout == 0 {
		c.udpTimeout = 10 * time.Second
	}
	if c.maxPeers == 0 {
		c.maxPeers = 100
	}
	if c.numwant == 0 {
		c.numwant = 50
	}
	return c, nil
}

// Start starts the torrent client.
func (c *Client) Start(localPort uint16) error {
	tc, err := torrent.NewTrackerClient(c.metaInfo, localPort)
	if err != nil {
		return err
	}
	tc.SetHTTPTimeout(c.httpTimeout)
	tc.SetUDPTimeout(c.udpTimeout)
	tc.SetNumwant(c.numwant)
	_, err = tc.StartSession(c.metaInfo.GetTotalSize())
	if err != nil {
		return err
	}
	peers, err := tc.GetPeers(c.metaInfo.GetTotalSize())
	var connected []*peer.Peer
	pid := tc.PeerIDBytes()
	c.peerID = pid
	if err != nil {
		dh := dht.New(c.dhtTimeout, localPort)
		addrs, derr := dh.ResolvePeers(c.metaInfo.InfoHash, c.maxPeers)
		if derr != nil || len(addrs) == 0 {
			return fmt.Errorf("announce failed: %v (url=%s)", err, tc.CurrentAnnounceURL())
		}
		connected = c.peerManager.ConnectFromAddrs(addrs, c.metaInfo.InfoHash, pid)
	} else {
		addrs := make([]peer.Addr, 0, len(peers))
		for _, tp := range peers {
			addrs = append(addrs, peer.Addr{IP: tp.IP, Port: tp.Port})
		}
		c.peerManager.SetMaxConnections(c.maxPeers)
		connected = c.peerManager.ConnectFromAddrs(addrs, c.metaInfo.InfoHash, pid)
	}
	for _, p := range connected {
		c.pieceManager.AddPeer(p)
		p.SendInterested()
	}
	c.pieceManager.SetOnNewPeers(func(addrs []peer.Addr) {
		connected := c.peerManager.ConnectFromAddrs(addrs, c.metaInfo.InfoHash, c.peerID)
		for _, np := range connected {
			c.pieceManager.AddPeer(np)
			np.SendInterested()
		}
	})
	c.pieceManager.SetOnDroppedPeers(func(addrs []peer.Addr) {
		for _, a := range addrs {
			addr := net.JoinHostPort(a.IP, fmt.Sprintf("%d", a.Port))
			c.peerManager.RemovePeerDisconnect(addr)
		}
	})
	c.pieceManager.RequestPieces()
	go c.loopProgress()
	<-c.pieceManager.Done()
	return nil
}

// Close closes the client and releases all resources.
func (c *Client) Close() error {
	return c.pieceManager.Close()
}

// loopProgress prints the progress of the torrent download.
func (c *Client) loopProgress() {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	var lastBytes int64
	var last time.Time
	for {
		select {
		case <-c.pieceManager.Done():
			return
		case t := <-ticker.C:
			cp, tp, cb, tb := c.pieceManager.Progress()
			if tb > 0 {
				pct := float64(cb) / float64(tb) * 100
				var speed float64
				if !last.IsZero() && cb > lastBytes {
					dt := t.Sub(last).Seconds()
					speed = float64(cb-lastBytes) / dt
				}
				eta := ""
				if speed > 0 {
					rem := float64(tb - cb)
					sec := int(rem / speed)
					eta = fmt.Sprintf(" ETA %02d:%02d:%02d", sec/3600, (sec%3600)/60, sec%60)
				}
				logx.Infof("Progress: %.2f%% (%d/%d) %.2f KB/s%s\n", pct, cp, tp, speed/1024.0, eta)
				if speed > 512*1024 {
					c.pieceManager.SetMaxInFlight(10)
				} else if speed < 64*1024 {
					c.pieceManager.SetMaxInFlight(4)
				}
			}
			lastBytes = cb
			last = t
		}
	}
}

// SetPerPeerRateKBps sets the maximum number of kilobytes per second to request from a peer.
func (c *Client) SetPerPeerRateKBps(kbps int) {
	c.pieceManager.SetPerPeerRateKBps(kbps)
}

// SetPipeline sets the maximum number of pieces to request from a peer at a time.
func (c *Client) SetPipeline(n int) {
	c.pieceManager.SetMaxInFlight(n)
}
