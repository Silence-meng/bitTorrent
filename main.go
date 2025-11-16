package main

import (
	"bitTorrent/internal/client"
	"bitTorrent/internal/logx"
	"bitTorrent/internal/torrent"
	"flag"
	"fmt"
	"log"
	"time"
)

func main() {
	torrentPath := flag.String("torrent", "", "path to .torrent file")
	magnetLink := flag.String("magnet", "", "magnet link")
	outDir := flag.String("out", "./downloads", "output directory")
	port := flag.Uint("port", 6881, "local port")
	pipeline := flag.Int("pipeline", 5, "per-peer in-flight requests")
	dhtTo := flag.Int("dht_to", 20, "DHT timeout seconds")
	maxPeers := flag.Int("max_peers", 100, "max peers from DHT")
	httpTo := flag.Int("http_to", 10, "HTTP tracker timeout seconds")
	udpTo := flag.Int("udp_to", 10, "UDP tracker timeout seconds")
	numwant := flag.Int("numwant", 50, "tracker requested peers count")
	perPeerKBps := flag.Int("per_peer_kbps", 0, "per peer rate limit KB/s (0=unlimited)")
	verbose := flag.Bool("v", false, "verbose logs")
	flag.Parse()
	logx.Verbose = *verbose

	var meta *torrent.MetaInfo
	var err error
	if *magnetLink != "" {
		meta, err = torrent.FetchTorrentFromMagnet(*magnetLink)
		if err != nil {
			log.Fatalf("magnet parse failed: %v", err)
		}
	} else if *torrentPath != "" {
		meta, err = torrent.ParseFile(*torrentPath)
		if err != nil {
			log.Fatalf("parse torrent failed: %v", err)
		}
	} else {
		log.Fatal("missing -torrent or -magnet")
	}

	c, err := client.NewClientWith(meta, *outDir, client.Settings{Pipeline: *pipeline, DHTTimeout: time.Duration(*dhtTo) * time.Second, MaxPeers: *maxPeers, HTTPTimeout: time.Duration(*httpTo) * time.Second, UDPTimeout: time.Duration(*udpTo) * time.Second, Numwant: *numwant})
	if err != nil {
		log.Fatalf("new client failed: %v", err)
	}
	if *perPeerKBps > 0 {
		c.SetPerPeerRateKBps(*perPeerKBps)
	}
	if err := c.Start(uint16(*port)); err != nil {
		log.Fatalf("start failed: %v", err)
	}
	fmt.Println("client started")
}
