package torrent

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// 模拟Tracker服务器，用于测试
func setupMockTrackerServer(t *testing.T) *httptest.Server {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 验证请求参数
		if r.URL.Query().Get("info_hash") == "" {
			t.Error("Missing info_hash parameter")
		}
		if r.URL.Query().Get("peer_id") == "" {
			t.Error("Missing peer_id parameter")
		}
		if r.URL.Query().Get("port") == "" {
			t.Error("Missing port parameter")
		}

		// 返回模拟的Tracker响应
		// 这里使用紧凑格式的peer列表
		// 包含两个peer：192.168.1.1:6881 和 192.168.1.2:6882
		compactPeers := "\xC0\xA8\x01\x01\x1A\xE1\xC0\xA8\x01\x02\x1A\xE2"
		response := "d8:completei10e10:incompletei5e8:intervali1800e5:peers12:" + compactPeers + "e"

		w.WriteHeader(http.StatusOK)
		w.Write([]byte(response))
	})

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	return server
}

func TestTrackerClient(t *testing.T) {
	// 设置模拟的Tracker服务器
	server := setupMockTrackerServer(t)

	// 创建一个测试用的MetaInfo
	metaInfo := &MetaInfo{
		Announce: server.URL,
		InfoHash: [20]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20},
		Info: &Info{
			Name:        "test",
			PieceLength: 262144,
			Pieces:      "aaaaaaaaaaaaaaaaaaaa", // 模拟的区块哈希
			Length:      1024 * 1024,            // 1MB
		},
	}

	// 创建Tracker客户端
	client, err := NewTrackerClient(metaInfo, 6881)
	if err != nil {
		t.Fatalf("Failed to create tracker client: %v", err)
	}

	// 测试StartSession方法
	resp, err := client.StartSession(metaInfo.Info.Length)
	if err != nil {
		t.Fatalf("Failed to start session: %v", err)
	}

	// 验证响应
	if resp.Interval != 1800 {
		t.Errorf("Expected interval 1800, got %d", resp.Interval)
	}
	if resp.Complete != 10 {
		t.Errorf("Expected complete 10, got %d", resp.Complete)
	}
	if resp.Incomplete != 5 {
		t.Errorf("Expected incomplete 5, got %d", resp.Incomplete)
	}

	// 验证解析的Peer列表
	if len(resp.Peers) != 2 {
		t.Errorf("Expected 2 peers, got %d", len(resp.Peers))
	} else {
		// 验证第一个peer
		if resp.Peers[0].IP != "192.168.1.1" || resp.Peers[0].Port != 6881 {
			t.Errorf("Expected peer 192.168.1.1:6881, got %s:%d", resp.Peers[0].IP, resp.Peers[0].Port)
		}
		// 验证第二个peer
		if resp.Peers[1].IP != "192.168.1.2" || resp.Peers[1].Port != 6882 {
			t.Errorf("Expected peer 192.168.1.2:6882, got %s:%d", resp.Peers[1].IP, resp.Peers[1].Port)
		}
	}

	// 测试GetPeers方法
	peers, err := client.GetPeers(metaInfo.Info.Length)
	if err != nil {
		t.Fatalf("Failed to get peers: %v", err)
	}
	if len(peers) != 2 {
		t.Errorf("Expected 2 peers, got %d", len(peers))
	}

	// 测试会话持续时间
	time.Sleep(10 * time.Millisecond)
	duration := client.GetSessionDuration()
	if duration < 10*time.Millisecond {
		t.Errorf("Expected session duration > 10ms, got %v", duration)
	}
}

func TestGeneratePeerID(t *testing.T) {
	peerID, err := generatePeerID()
	if err != nil {
		t.Fatalf("Failed to generate peer ID: %v", err)
	}

	if len(peerID) != 20 {
		t.Errorf("Expected peer ID length 20, got %d", len(peerID))
	}
	if peerID[:8] != "-GT0001-" {
		t.Errorf("Expected peer ID to start with '-GT0001-', got %s", peerID[:8])
	}
}

func TestParseCompactPeers(t *testing.T) {
	// 测试数据：两个peer，192.168.1.1:6881 和 192.168.1.2:6882
	compactPeers := "\xC0\xA8\x01\x01\x1A\xE1\xC0\xA8\x01\x02\x1A\xE2"

	peers := parseCompactPeers(compactPeers)

	if len(peers) != 2 {
		t.Errorf("Expected 2 peers, got %d", len(peers))
	} else {
		if peers[0].IP != "192.168.1.1" || peers[0].Port != 6881 {
			t.Errorf("Expected peer 192.168.1.1:6881, got %s:%d", peers[0].IP, peers[0].Port)
		}
		if peers[1].IP != "192.168.1.2" || peers[1].Port != 6882 {
			t.Errorf("Expected peer 192.168.1.2:6882, got %s:%d", peers[1].IP, peers[1].Port)
		}
	}
}
