package teleport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	agentinfra "github.com/inference-gateway/cli/internal/agent/infrastructure"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

// daemonFrames are the frames a daemon sends every client, not a thread's
// worker lines, so a remote worker drops them.
var daemonFrames = map[string]bool{"thread_activity": true, "browser_extension_status": true}

// peerFrames collects the frames a dialed daemon sends.
type peerFrames struct {
	frames chan []byte
	once   sync.Once
}

func newPeerFrames() *peerFrames {
	return &peerFrames{frames: make(chan []byte, 256)}
}

func (p *peerFrames) Attach(*agui.Conn) {}

func (p *peerFrames) Handle(_ *agui.Conn, frame []byte) {
	select {
	case p.frames <- append([]byte(nil), frame...):
	default:
		logger.Warn("teleport dropped a peer frame the relay could not keep up with")
	}
}

func (p *peerFrames) Detach(*agui.Conn) {
	p.once.Do(func() { close(p.frames) })
}

// await returns the next frame of one of the types, a RUN_ERROR as the error
// it carries, or ctx's error.
func (p *peerFrames) await(ctx context.Context, types ...string) ([]byte, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case frame, ok := <-p.frames:
			if !ok {
				return nil, errors.New("the workspace's daemon hung up")
			}
			typ := agui.FrameType(frame)
			for _, want := range types {
				if typ == want {
					return frame, nil
				}
			}
			if typ == agui.EventTypeRunError {
				var head struct {
					Message string `json:"message"`
				}
				_ = json.Unmarshal(frame, &head)
				return nil, errors.New(head.Message)
			}
		}
	}
}

// remoteWorker relays a thread's frames to the daemon of the workspace that
// owns the session, as if that daemon were the worker. That daemon runs
// frames only on a session its connection opened, so the relay opens the
// session itself when the first frame it is sent does not.
type remoteWorker struct {
	conn         agentinfra.PeerConn
	endpoint     agentdomain.Endpoint
	workspaceDir string
	open         resumeFrame
	opened       sync.Once
	ownSnapshot  atomic.Bool
	lines        chan []byte
	cancel       context.CancelFunc
	once         sync.Once
}

// connectRemote reaches the workspace named by a lease and relays the thread
// to it, refreshing this daemon's row for that owner while connected.
func (s *Service) connectRemote(ctx context.Context, key sessionsdomain.ThreadKey, opts sessionsdomain.ThreadOptions, lease agentdomain.Lease) (sessionsdomain.Worker, error) {
	workspace, ok := s.workspaces[lease.Workspace]
	if !ok {
		return nil, fmt.Errorf("workspace %s is not registered in daemon.yaml", lease.Workspace)
	}
	endpoint, err := workspace.Reach(ctx, s.session(key))
	if err != nil {
		return nil, err
	}
	frames := newPeerFrames()
	conn, info, err := s.dial.Dial(ctx, endpoint, frames)
	if err != nil {
		endpoint.Release()
		return nil, err
	}
	if info.Workspace != lease.Workspace {
		conn.Close()
		endpoint.Release()
		return nil, fmt.Errorf("the daemon reached for workspace %s identifies as %q", lease.Workspace, info.Workspace)
	}
	refreshCtx, cancel := context.WithCancel(context.Background())
	open := resumeFrame{Type: frameResumeConversation, ProjectDir: lease.WorkspaceDir, ID: key.ConversationID, ThreadOptions: opts.Portable()}
	w := &remoteWorker{conn: conn, endpoint: endpoint, workspaceDir: lease.WorkspaceDir, open: open, lines: make(chan []byte, 64), cancel: cancel}
	go w.relay(frames)
	go s.refreshRemote(refreshCtx, key.ConversationID, lease.Workspace, w)
	return w, nil
}

// refreshRemote keeps this daemon's row for the remote owner live while the
// relay is connected, and drops the relay when the row changed hands.
func (s *Service) refreshRemote(ctx context.Context, conversationID, workspace string, w *remoteWorker) {
	ttl := s.entries[workspace].EffectiveLeaseTTL()
	ticker := time.NewTicker(leaseHeartbeat)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		err := s.leases.RenewLease(ctx, conversationID, workspace, time.Now().Add(ttl))
		if errors.Is(err, agentdomain.ErrLeaseLost) {
			logger.Info("teleport drops a relay whose session changed hands", "conversation_id", conversationID, "workspace", workspace)
			w.Stop()
			return
		}
	}
}

// relay forwards the peer's frames as worker lines until it hangs up.
func (w *remoteWorker) relay(frames *peerFrames) {
	for frame := range frames.frames {
		typ := agui.FrameType(frame)
		if daemonFrames[typ] {
			continue
		}
		if typ == agui.EventTypeMessagesSnapshot && w.ownSnapshot.CompareAndSwap(true, false) {
			continue
		}
		w.lines <- frame
	}
	close(w.lines)
	w.Stop()
}

// Send forwards one client frame, naming the workspace dir where the frame
// named the client's project dir. An open goes as the relay's own, so the peer
// gets the thread's portable options and never an agent only this daemon has.
func (w *remoteWorker) Send(frame []byte) error {
	var opening error
	w.opened.Do(func() { opening = w.openUnlessOpenedBy(frame) })
	if opening != nil {
		return opening
	}
	if typ := agui.FrameType(frame); typ == frameResumeConversation || typ == frameNewSession {
		return w.conn.Send(w.openAs(typ))
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, frame); err != nil {
		return err
	}
	frame = compact.Bytes()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(frame, &fields); err != nil {
		return err
	}
	if _, named := fields["project_dir"]; named {
		fields["project_dir"] = encode(w.workspaceDir)
		frame = encode(fields)
	}
	return w.conn.Send(frame)
}

// openUnlessOpenedBy opens the session on the peer ahead of a first frame
// that is not itself an open, and keeps the snapshot answering it from the
// thread's clients, who asked for none.
func (w *remoteWorker) openUnlessOpenedBy(first []byte) error {
	if typ := agui.FrameType(first); typ == frameResumeConversation || typ == frameNewSession {
		return nil
	}
	w.ownSnapshot.Store(true)
	return w.conn.Send(w.openAs(frameResumeConversation))
}

// openAs is the relay's open frame of the given type, in the workspace dir.
func (w *remoteWorker) openAs(typ string) []byte {
	open := w.open
	open.Type = typ
	return encode(open)
}

func (w *remoteWorker) Lines() <-chan []byte {
	return w.lines
}

// Stop closes the relay and releases the endpoint. The remote daemon keeps
// its worker, which its own idle rules stop.
func (w *remoteWorker) Stop() {
	w.once.Do(func() {
		w.cancel()
		w.conn.Close()
		w.endpoint.Release()
	})
}
