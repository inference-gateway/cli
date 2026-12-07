package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	aguimocks "github.com/inference-gateway/cli/tests/mocks/agui"

	config "github.com/inference-gateway/cli/config"
	browserdomain "github.com/inference-gateway/cli/internal/browser/domain"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
)

const navigateCommand = `{"type":"browser_command","id":"cmd-1","action":"navigate","url":"https://example.com","timeout_ms":2000}`

// extensionVersion is what the test extension declares in its hello, the way
// the opentask extension does.
const extensionVersion = "1.9.2"

func relayConfig() *config.BrowserUseConfig {
	cfg := config.DefaultBrowserUseConfig()
	cfg.Enabled = true
	cfg.Backend = config.BrowserBackendExtension
	cfg.Extension.Port = 0
	cfg.Extension.Token = "test-token"
	cfg.Browser.TimeoutSeconds = 2
	return cfg
}

// startRelay hosts the relay behind a binding the way the daemon does: the
// relay claims the browser frames, and rest gets every other frame.
func startRelay(t *testing.T) (relay *ExtensionRelay, rest *aguimocks.FakeHandler, binding *agui.Binding) {
	t.Helper()
	return startRelayWith(t, relayConfig())
}

func startRelayWith(t *testing.T, cfg *config.BrowserUseConfig) (relay *ExtensionRelay, rest *aguimocks.FakeHandler, binding *agui.Binding) {
	t.Helper()
	relay = NewExtensionRelay(cfg.Extension, nil)
	rest = &aguimocks.FakeHandler{}
	host := &aguimocks.FakeHandler{}
	host.AttachCalls(relay.Attach)
	host.DetachCalls(relay.Detach)
	host.HandleCalls(func(conn *agui.Conn, frame []byte) {
		if !relay.Handle(conn, frame) {
			rest.Handle(conn, frame)
		}
	})
	binding = agui.NewBinding(agui.BindingConfig{
		Port:        cfg.Extension.Port,
		Token:       cfg.Extension.Token,
		Handshake:   BindingHandshake,
		AllowOrigin: AllowExtensionOrigin,
	}, host)
	if err := binding.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(binding.Close)
	return relay, rest, binding
}

// peer is one client of the binding under test, with the frames the binding
// sent it.
type peer struct {
	conn   *agui.Conn
	frames chan map[string]any
	closed chan struct{}
}

func (p *peer) send(t *testing.T, frame any) {
	t.Helper()
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := p.conn.Send(raw); err != nil {
		t.Fatalf("send: %v", err)
	}
}

func (p *peer) next(t *testing.T) map[string]any {
	t.Helper()
	select {
	case frame := <-p.frames:
		return frame
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a frame")
		return nil
	}
}

// nextReply waits for the next browser_result, skipping the status frames a
// client receives whenever the extension's state changes.
func (p *peer) nextReply(t *testing.T) map[string]any {
	t.Helper()
	for {
		frame := p.next(t)
		if frame["type"] == frameBrowserResult {
			return frame
		}
	}
}

func (p *peer) quiet(t *testing.T, what string) {
	t.Helper()
	select {
	case frame := <-p.frames:
		t.Fatalf("%s: %v", what, frame)
	case <-time.After(300 * time.Millisecond):
	}
}

// answer plays the extension: it answers every browser_command with a result
// that echoes the command's url.
func (p *peer) answer() {
	for {
		select {
		case cmd := <-p.frames:
			if cmd["type"] != frameBrowserCommand {
				continue
			}
			raw, _ := json.Marshal(map[string]any{"type": frameBrowserResult, "id": cmd["id"], "url": cmd["url"], "title": "Example Domain"})
			_ = p.conn.Send(raw)
		case <-p.closed:
			return
		}
	}
}

func connect(t *testing.T, binding *agui.Binding, kind string, helloAttrs ...map[string]string) *peer {
	t.Helper()
	p := &peer{frames: make(chan map[string]any, 8), closed: make(chan struct{})}
	handler := &aguimocks.FakeHandler{}
	handler.HandleCalls(func(_ *agui.Conn, frame []byte) {
		var decoded map[string]any
		if json.Unmarshal(frame, &decoded) == nil {
			p.frames <- decoded
		}
	})
	handler.DetachCalls(func(*agui.Conn) { close(p.closed) })
	attrs := make(map[string]string, len(helloAttrs))
	for _, helloAttr := range helloAttrs {
		maps.Copy(attrs, helloAttr)
	}
	conn, err := agui.Dial(t.Context(), agui.DialConfig{Addr: binding.Addr(), Token: "test-token", Kind: kind, HelloAttrs: attrs, Handshake: BindingHandshake}, handler)
	if err != nil {
		t.Fatalf("Dial as %q: %v", kind, err)
	}
	t.Cleanup(conn.Close)
	p.conn = conn
	return p
}

// connectExtension connects an extension declaring its version, and waits
// until the relay has taken it over, the gap the ack read leaves before the
// binding attaches it.
func connectExtension(t *testing.T, relay *ExtensionRelay, binding *agui.Binding) *peer {
	t.Helper()
	relay.mu.Lock()
	previous := relay.ext
	relay.mu.Unlock()

	extension := connect(t, binding, "extension", map[string]string{extensionVersionAttr: extensionVersion})
	eventually(t, "the extension connection", func() bool {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		return relay.ext != nil && relay.ext != previous
	})
	return extension
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestExtensionRelayNavigateRoundTrip(t *testing.T) {
	relay, _, binding := startRelay(t)
	go connectExtension(t, relay, binding).answer()

	result, err := relay.relay(context.Background(), json.RawMessage(navigateCommand))
	if err != nil {
		t.Fatalf("relay: %v", err)
	}
	if !strings.Contains(string(result), `"url":"https://example.com"`) || !strings.Contains(string(result), `"title":"Example Domain"`) {
		t.Fatalf("unexpected result: %s", result)
	}
}

func TestExtensionRelayTakesAHelloWithoutAKindForTheExtension(t *testing.T) {
	relay, _, binding := startRelay(t)
	connect(t, binding, "")
	eventually(t, "the extension connection", func() bool {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		return relay.ext != nil
	})
}

func TestExtensionRelayReplacesConnection(t *testing.T) {
	relay, _, binding := startRelay(t)
	first := connectExtension(t, relay, binding)
	second := connectExtension(t, relay, binding)

	select {
	case <-first.closed:
	case <-time.After(2 * time.Second):
		t.Fatal("the replaced extension connection stayed open")
	}

	go second.answer()
	if _, err := relay.relay(context.Background(), json.RawMessage(navigateCommand)); err != nil {
		t.Fatalf("relay after replacement: %v", err)
	}
}

func TestExtensionRelayDisconnectFailsPendingRequest(t *testing.T) {
	relay, _, binding := startRelay(t)
	extension := connectExtension(t, relay, binding)
	go func() {
		<-extension.frames
		extension.conn.Close()
	}()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	_, err := relay.relay(ctx, json.RawMessage(`{"type":"browser_command","id":"cmd-1","action":"tabs"}`))
	if !errors.Is(err, errBrowserExtensionDisconnected) {
		t.Fatalf("expected disconnect error, got %v", err)
	}
}

// openScript is an open command that records each run in a file, standing in
// for the chromium the computer image pairs with the extension.
func openScript(t *testing.T) (command, marker string) {
	t.Helper()
	dir := t.TempDir()
	marker = filepath.Join(dir, "opened")
	command = filepath.Join(dir, "open.sh")
	script := "#!/bin/sh\necho opened >> " + marker + "\n"
	if err := os.WriteFile(command, []byte(script), 0o755); err != nil {
		t.Fatalf("writing the open script: %v", err)
	}
	return command, marker
}

func TestExtensionRelayOpensTheBrowserAndWaitsForTheExtension(t *testing.T) {
	cfg := relayConfig()
	command, marker := openScript(t)
	cfg.Extension.Open = command
	relay, _, binding := startRelayWith(t, cfg)
	go func() {
		eventually(t, "the open script to run", func() bool { _, err := os.Stat(marker); return err == nil })
		connectExtension(t, relay, binding).answer()
	}()

	result, err := relay.relay(t.Context(), json.RawMessage(navigateCommand))
	if err != nil {
		t.Fatalf("relay: %v", err)
	}
	if !strings.Contains(string(result), `"title":"Example Domain"`) {
		t.Fatalf("unexpected result: %s", result)
	}

	if _, err := relay.relay(t.Context(), json.RawMessage(navigateCommand)); err != nil {
		t.Fatalf("second relay: %v", err)
	}
	opened, _ := os.ReadFile(marker)
	if got := strings.Count(string(opened), "opened"); got != 1 {
		t.Fatalf("the browser was opened %d times, want once", got)
	}
}

func TestExtensionRelayFailsWhenTheOpenedBrowserNeverConnects(t *testing.T) {
	cfg := relayConfig()
	cfg.Extension.Open, _ = openScript(t)
	relay, _, _ := startRelayWith(t, cfg)
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()

	_, err := relay.relay(ctx, json.RawMessage(navigateCommand))
	if err == nil || !strings.Contains(err.Error(), noExtensionConnected) {
		t.Fatalf("expected no-extension error, got %v", err)
	}
}

func TestExtensionRelayFailsFastWithoutConnection(t *testing.T) {
	relay, _, _ := startRelay(t)

	_, err := relay.relay(context.Background(), json.RawMessage(`{"type":"browser_command","id":"cmd-1","action":"tabs"}`))
	if err == nil || !strings.Contains(err.Error(), "no browser extension connected") {
		t.Fatalf("expected no-extension error, got %v", err)
	}
}

func TestExtensionDriverOverRelayRoundTrip(t *testing.T) {
	relay, _, binding := startRelay(t)
	go connectExtension(t, relay, binding).answer()

	driver := NewExtensionDriver(relayConfig(), func(ctx context.Context, _ string, frame json.RawMessage) (json.RawMessage, error) {
		return relay.relay(ctx, frame)
	})
	var result browserdomain.BrowserToolResult
	result, err := driver.Navigate(context.Background(), "https://example.com")
	if err != nil {
		t.Fatalf("Navigate: %v", err)
	}
	if result.URL != "https://example.com" || result.Title != "Example Domain" {
		t.Fatalf("driver did not understand the relay frames: %+v", result)
	}
}

func TestExtensionRelayLeavesOtherFramesToTheHost(t *testing.T) {
	relay, rest, binding := startRelay(t)
	extension := connectExtension(t, relay, binding)

	extension.send(t, map[string]string{"type": frameBrowserResult, "id": "orphan"})
	extension.send(t, map[string]string{"type": "list_skills"})
	connect(t, binding, "desktop").send(t, map[string]any{"type": frameBrowserExtensionStatus, "connected": true})

	eventually(t, "both frames relayed", func() bool { return rest.HandleCallCount() == 2 })
	var sawSkills, sawStatus bool
	for i := range rest.HandleCallCount() {
		_, frame := rest.HandleArgsForCall(i)
		switch {
		case strings.Contains(string(frame), "list_skills"):
			sawSkills = true
		case strings.Contains(string(frame), frameBrowserExtensionStatus):
			sawStatus = true
		}
	}
	if !sawSkills || !sawStatus {
		t.Fatalf("the host relayed neither the list_skills nor a claimed status frame: skills=%t status=%t", sawSkills, sawStatus)
	}
}

func TestExtensionRelayClientsDoNotReplaceTheExtension(t *testing.T) {
	for _, kind := range []string{"desktop", "browser", "tui", "cli", "daemon", "subagent-parent"} {
		t.Run(kind, func(t *testing.T) {
			relay, rest, binding := startRelay(t)
			extension := connectExtension(t, relay, binding)

			for range 2 {
				connect(t, binding, kind).send(t, map[string]string{"type": "list_skills"})
			}
			eventually(t, "both clients relaying", func() bool { return rest.HandleCallCount() == 2 })

			go extension.answer()
			if _, err := relay.relay(context.Background(), json.RawMessage(navigateCommand)); err != nil {
				t.Fatalf("relay with %s clients attached: %v", kind, err)
			}
		})
	}
}

// TestExtensionRelayRoutesClientCommandsToTheExtension hands a browser command
// a browser client posts on the socket to the extension connection, and answers
// the posting client with the browser_result carrying the command's id. Nobody
// else receives it.
func TestExtensionRelayRoutesClientCommandsToTheExtension(t *testing.T) {
	relay, _, binding := startRelay(t)
	go connectExtension(t, relay, binding).answer()
	first := connect(t, binding, "browser")
	second := connect(t, binding, "browser")

	first.send(t, json.RawMessage(navigateCommand))
	result := first.nextReply(t)
	if result["type"] != "browser_result" || result["id"] != "cmd-1" || result["url"] != "https://example.com" {
		t.Fatalf("first client got %v, want cmd-1's browser_result", result)
	}

	first.quiet(t, "the answered frame was replayed")
	if status := second.next(t); !isExtensionStatusFrame(status, true, extensionVersion) {
		t.Fatalf("second client's join frame was %v, want its status frame", status)
	}
	second.quiet(t, "another client received cmd-1's result")
}

// TestExtensionRelaySerializesClientCommands holds the first command's answer
// back: the second client's command waits through the one-browser gate and
// reaches the extension only after the first resolved.
func TestExtensionRelaySerializesClientCommands(t *testing.T) {
	relay, _, binding := startRelay(t)
	extension := connectExtension(t, relay, binding)
	first := connect(t, binding, "browser")
	second := connect(t, binding, "browser")

	resolve := func(cmd map[string]any) {
		extension.send(t, map[string]any{"type": "browser_result", "id": cmd["id"], "url": "ok"})
	}

	first.send(t, map[string]any{"type": "browser_command", "id": "cmd-1", "action": "tabs"})
	opened := extension.next(t)
	if opened["id"] != "cmd-1" {
		t.Fatalf("the extension saw %v first", opened)
	}

	second.send(t, map[string]any{"type": "browser_command", "id": "cmd-2", "action": "tabs"})
	extension.quiet(t, "a command reached the extension while cmd-1 was still open")

	resolve(opened)
	if result := first.nextReply(t); result["id"] != "cmd-1" {
		t.Fatalf("first client answered with %v", result)
	}

	queued := extension.next(t)
	if queued["id"] != "cmd-2" {
		t.Fatalf("next in line was %v, want cmd-2", queued)
	}
	resolve(queued)
	if result := second.nextReply(t); result["id"] != "cmd-2" {
		t.Fatalf("second client answered with %v", result)
	}
}

// TestExtensionRelayAnswersNoExtensionToAClient answers a browser client whose
// command arrives while no extension is connected with a browser_result that
// carries the no-extension wording the Browser tools report.
func TestExtensionRelayAnswersNoExtensionToAClient(t *testing.T) {
	_, _, binding := startRelay(t)
	client := connect(t, binding, "browser")

	client.send(t, map[string]any{"type": "browser_command", "id": "cmd-1", "action": "tabs"})
	result := client.nextReply(t)
	if result["type"] != "browser_result" || result["id"] != "cmd-1" {
		t.Fatalf("got %v, want a browser_result for cmd-1", result)
	}
	if message, _ := result["error"].(string); !strings.Contains(message, "no browser extension connected") {
		t.Fatalf("result error = %q, want the no-extension wording", message)
	}
}

// isExtensionStatusFrame reports whether the decoded frame is the status frame
// naming that extension state.
func isExtensionStatusFrame(frame map[string]any, wantConnected bool, wantVersion string) bool {
	version, _ := frame["extension_version"].(string)
	protocol, _ := frame["protocol_version"].(float64)
	connected, _ := frame["connected"].(bool)
	return frame["type"] == frameBrowserExtensionStatus &&
		connected == wantConnected && version == wantVersion &&
		protocol == statusProtocolVersion
}

// TestExtensionRelayStatusesAClientThatConnectsFirst covers the frames a client
// that joins ahead of any extension receives: its state at once, then the
// frame on attach and on detach as they happen.
func TestExtensionRelayStatusesAClientThatConnectsFirst(t *testing.T) {
	relay, _, binding := startRelay(t)
	desktop := connect(t, binding, "desktop")
	eventually(t, "the relay to track the desktop", func() bool {
		relay.mu.Lock()
		defer relay.mu.Unlock()
		return len(relay.clients) == 1
	})

	if status := desktop.next(t); !isExtensionStatusFrame(status, false, "") {
		t.Fatalf("a client ahead of any extension saw %v, want a disconnected status frame", status)
	}

	extension := connectExtension(t, relay, binding)
	if status := desktop.next(t); !isExtensionStatusFrame(status, true, extensionVersion) {
		t.Fatalf("after the extension attached the desktop saw %v, want a connected status frame", status)
	}

	extension.conn.Close()
	if status := desktop.next(t); !isExtensionStatusFrame(status, false, "") {
		t.Fatalf("after the extension detached the desktop saw %v, want a disconnected status frame", status)
	}
}

// TestExtensionRelayStatusesAClientThatConnectsAfterTheExtension covers a
// client that joins behind an attached extension: it learns the current state
// at once, and the extension itself is never framed.
func TestExtensionRelayStatusesAClientThatConnectsAfterTheExtension(t *testing.T) {
	relay, _, binding := startRelay(t)
	extension := connectExtension(t, relay, binding)
	browser := connect(t, binding, "browser")

	if status := browser.next(t); !isExtensionStatusFrame(status, true, extensionVersion) {
		t.Fatalf("a client behind an attached extension saw %v, want a connected status frame", status)
	}
	extension.quiet(t, "the extension received a status frame of its own")
}

func TestAllowExtensionOrigin(t *testing.T) {
	tests := []struct {
		origin string
		want   bool
	}{
		{"chrome-extension://abc", true},
		{"moz-extension://abc", true},
		{"safari-web-extension://abc", true},
		{"https://example.com", false},
	}
	for _, tt := range tests {
		t.Run(tt.origin, func(t *testing.T) {
			if got := AllowExtensionOrigin(tt.origin); got != tt.want {
				t.Fatalf("AllowExtensionOrigin(%q) = %v, want %v", tt.origin, got, tt.want)
			}
		})
	}
}
