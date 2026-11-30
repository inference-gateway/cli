package web_test

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	websocket "github.com/gorilla/websocket"

	web "github.com/inference-gateway/cli/internal/presentation/web"
)

func dial(t *testing.T, server *httptest.Server, token string) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1)+web.Path+"ws", nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.WriteJSON(map[string]any{"type": "init", "token": token, "cols": 80, "rows": 24}); err != nil {
		t.Fatalf("init: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	return conn
}

func TestTerminalRunsCommandForTokenHolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no PTY on windows")
	}
	server := httptest.NewServer(&web.Terminal{
		Token:   "secret",
		Command: func(string) *exec.Cmd { return exec.Command("sh", "-c", "echo hello; cat") },
	})
	defer server.Close()

	t.Run("token", func(t *testing.T) {
		conn := dial(t, server, "secret")
		var init struct {
			Type      string `json:"type"`
			SessionID string `json:"session_id"`
		}
		if err := conn.ReadJSON(&init); err != nil || init.Type != "init_response" || init.SessionID == "" {
			t.Fatalf("want an init_response with the tab's session id, got %+v err %v", init, err)
		}
		kind, data, err := conn.ReadMessage()
		if err != nil || kind != websocket.BinaryMessage || !strings.Contains(string(data), "hello") {
			t.Fatalf("want binary hello, got kind %d %q err %v", kind, data, err)
		}
	})

	t.Run("wrong token", func(t *testing.T) {
		conn := dial(t, server, "nope")
		if _, _, err := conn.ReadMessage(); err == nil {
			t.Fatal("want the socket closed")
		}
	})

	t.Run("page", func(t *testing.T) {
		resp, err := server.Client().Get(server.URL + web.Path)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("page: %v %v", resp, err)
		}
		_ = resp.Body.Close()
	})
}

func TestTerminalSocketOriginPolicy(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no PTY on windows")
	}
	for _, tc := range []struct {
		name        string
		origin      func(server *httptest.Server) string
		allowOrigin func(origin string) bool
		wantUpgrade bool
	}{
		{
			name:        "empty origin proceeds to the init frame",
			origin:      func(*httptest.Server) string { return "" },
			wantUpgrade: true,
		},
		{
			name:        "the page's own origin proceeds to the init frame",
			origin:      func(server *httptest.Server) string { return server.URL },
			wantUpgrade: true,
		},
		{
			name:        "an origin AllowOrigin admits proceeds to the init frame",
			origin:      func(*httptest.Server) string { return "chrome-extension://abc" },
			allowOrigin: func(origin string) bool { return origin == "chrome-extension://abc" },
			wantUpgrade: true,
		},
		{
			name:        "a foreign origin is refused with 403",
			origin:      func(*httptest.Server) string { return "http://attacker.example" },
			wantUpgrade: false,
		},
		{
			name:        "a foreign origin stays refused even when AllowOrigin admits others",
			origin:      func(*httptest.Server) string { return "http://attacker.example" },
			allowOrigin: func(origin string) bool { return origin == "chrome-extension://abc" },
			wantUpgrade: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(&web.Terminal{
				Token:       "secret",
				AllowOrigin: tc.allowOrigin,
				Command:     func(string) *exec.Cmd { return exec.Command("sh", "-c", "echo hello; cat") },
			})
			defer server.Close()

			headers := http.Header{}
			if origin := tc.origin(server); origin != "" {
				headers.Set("Origin", origin)
			}
			conn, resp, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1)+web.Path+"ws", headers)
			if !tc.wantUpgrade {
				if err == nil {
					_ = conn.Close()
					t.Fatal("want the upgrade refused")
				}
				if resp == nil || resp.StatusCode != http.StatusForbidden {
					t.Fatalf("want 403, got response %+v err %v", resp, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("dial: %v", err)
			}
			defer func() { _ = conn.Close() }()
			if err := conn.WriteJSON(map[string]any{"type": "init", "token": "secret", "cols": 80, "rows": 24}); err != nil {
				t.Fatalf("init: %v", err)
			}
			_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			var init struct {
				Type      string `json:"type"`
				SessionID string `json:"session_id"`
			}
			if err := conn.ReadJSON(&init); err != nil || init.Type != "init_response" || init.SessionID == "" {
				t.Fatalf("want an init_response with the tab's session id, got %+v err %v", init, err)
			}
		})
	}
}
