package peer

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestPeerAddress(t *testing.T) {
	ip := net.ParseIP("192.168.1.1")
	peer := NewPeer(ip, 6881, [20]byte{})

	address := peer.Address()
	if address != "192.168.1.1:6881" {
		t.Errorf("Expected address '192.168.1.1:6881', got '%s'", address)
	}
}

func TestHandshake(t *testing.T) {
	// 创建一个简单的模拟服务器来测试握手
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatalf("Failed to start test server: %v", err)
	}
	defer func(ln net.Listener) {
		err := ln.Close()
		if err != nil {
			t.Errorf("Failed to close test server: %v", err)
		}
	}(ln)

	// 获取服务器地址和端口
	addr := ln.Addr().(*net.TCPAddr)
	serverIP := net.ParseIP("127.0.0.1")
	serverPort := uint16(addr.Port)

	// 期望的infoHash和peerID
	expectedInfoHash := [20]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}
	expectedPeerID := [20]byte{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}
	serverPeerID := [20]byte{41, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51, 52, 53, 54, 55, 56, 57, 58, 59, 60}

	// 启动服务器协程处理握手
	handshakeDone := make(chan struct{})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			t.Errorf("Server accept failed: %v", err)
			close(handshakeDone)
			return
		}
		defer func(conn net.Conn) {
			err := conn.Close()
			if err != nil {
				t.Errorf("Server close connection failed: %v", err)
			}
		}(conn)

		// 读取客户端的握手消息
		handshake := make([]byte, 68)
		_, err = conn.Read(handshake)
		if err != nil {
			t.Errorf("Server read handshake failed: %v", err)
			close(handshakeDone)
			return
		}

		// 验证握手消息
		if handshake[0] != 19 {
			t.Errorf("Invalid pstrlen in handshake")
		}
		if !bytes.Equal(handshake[1:20], []byte("BitTorrent protocol")) {
			t.Errorf("Invalid pstr in handshake")
		}
		if !bytes.Equal(handshake[28:48], expectedInfoHash[:]) {
			t.Errorf("Info hash mismatch in handshake")
		}
		if !bytes.Equal(handshake[48:68], expectedPeerID[:]) {
			t.Errorf("Peer ID mismatch in handshake")
		}

		// 发送服务器的握手响应
		serverHandshake := make([]byte, 68)
		serverHandshake[0] = 19
		copy(serverHandshake[1:20], "BitTorrent protocol")
		copy(serverHandshake[28:48], expectedInfoHash[:])
		copy(serverHandshake[48:68], serverPeerID[:])
		_, err = conn.Write(serverHandshake)
		if err != nil {
			t.Errorf("Server write handshake failed: %v", err)
		}

		close(handshakeDone)
	}()

	// 创建客户端Peer并连接
	peer := NewPeer(serverIP, serverPort, [20]byte{})
	err = peer.Connect(expectedInfoHash, expectedPeerID)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer peer.Disconnect()

	// 等待服务器处理完成
	select {
	case <-handshakeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Handshake timeout")
	}

	// 验证客户端收到的peer ID
	if !bytes.Equal(peer.ID[:], serverPeerID[:]) {
		t.Errorf("Received peer ID mismatch")
	}
}
