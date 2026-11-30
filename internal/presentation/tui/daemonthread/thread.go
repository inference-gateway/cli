package daemonthread

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	config "github.com/inference-gateway/cli/config"
	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	daemon "github.com/inference-gateway/cli/internal/daemon"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	tui "github.com/inference-gateway/cli/internal/presentation/tui"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	roomsdomain "github.com/inference-gateway/cli/internal/rooms/domain"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

// clientKind is what the chat TUI declares in its hello.
const clientKind = "tui"

// requestTimeout bounds one request to the daemon, long enough for the
// daemon to launch a worker or reach a remote workspace first.
const requestTimeout = 2 * time.Minute

// maxBackoff caps the wait between two reconnect attempts.
const maxBackoff = 30 * time.Second

// The markers the thread queues among the run frames when its connection
// drops and comes back, so the request reading them can react.
const (
	markerOffline     = "thread_offline"
	markerReconnected = "thread_reconnected"
)

// ErrOffline is what a request gets while the daemon connection is down.
var ErrOffline = errors.New("lost the connection to infer daemon, reconnecting")

// Options name the project a daemon chat runs its threads in.
type Options struct {
	ProjectDir string
}

// Thread is the chat TUI's connection to the local daemon's binding, to the
// thread it follows there and to the room it follows, if any. Frames never
// block the socket: replies go to their waiters, run frames and notifications
// to queues of their own. A sessionless thread serves a plain chat's rooms: it
// dials a running daemon on first use and reports no placement.
type Thread struct {
	cfg         *config.Config
	opts        Options
	leases      agentdomain.LeaseStore
	sessionless bool
	dialMu      sync.Mutex

	mu         sync.Mutex
	room       string
	conn       *agui.Conn
	notifier   agentdomain.UINotifier
	following  string
	live       string
	placement  tui.SessionPlacement
	running    bool
	consumers  int
	unfollowed bool
	inbox      [][]byte
	waiters    []*waiter
	synced     map[string]int
	teleport   string
	generation int
	closed     bool

	daemonBuild string
	saidBuild   string

	wake  chan struct{}
	notes chan struct{}
	queue []any
	done  chan struct{}
}

// waiter is a request waiting for its reply type, and for its own id when
// replies of that type carry the request's id.
type waiter struct {
	replyType string
	id        string
	reply     chan reply
}

type reply struct {
	frame []byte
	err   error
}

// header is the slice of a frame the thread routes by.
type header struct {
	Type     string `json:"type"`
	RunID    string `json:"runId"`
	ThreadID string `json:"threadId"`
	ID       string `json:"id"`
	Message  string `json:"message"`
	Outcome  struct {
		Type string `json:"type"`
	} `json:"outcome"`
}

// New builds the thread connection for a daemon chat in opts.ProjectDir. It
// reads the session's lease from leases to tell where it runs, and the
// workspaces' peer protocols from the config the local daemon shares.
func New(cfg *config.Config, opts Options, leases agentdomain.LeaseStore) *Thread {
	t := &Thread{
		cfg: cfg, opts: opts, leases: leases,
		synced: make(map[string]int),
		wake:   make(chan struct{}, 1),
		notes:  make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	go t.deliverNotes()
	return t
}

// NewSessionless builds the connection a plain chat reaches the daemon's rooms
// through. It never starts the daemon, since the chat itself runs here.
func NewSessionless(cfg *config.Config) *Thread {
	t := New(cfg, Options{}, nil)
	t.sessionless = true
	return t
}

// SetNotifier hands the thread the UI it reports to once the TUI runs.
func (t *Thread) SetNotifier(notifier agentdomain.UINotifier) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.notifier = notifier
}

// Connect dials the local daemon, starting it when nothing listens on the
// binding unless the thread is sessionless, and fails fast when the binding
// cannot authenticate the TUI.
func (t *Thread) Connect(ctx context.Context) error {
	dial, err := daemon.LocalDialConfig(ctx, t.cfg, clientKind)
	if err != nil {
		return err
	}
	if !t.sessionless {
		if err := daemon.EnsureRunning(ctx, t.cfg.Binding().Port); err != nil {
			return err
		}
	}
	conn, err := agui.Dial(ctx, dial, t)
	if err != nil {
		return err
	}
	t.mu.Lock()
	t.conn = conn
	t.generation++
	t.placement.Daemon = true
	t.placement.Offline = false
	t.placement.Local = conn.AckAttr("workspace")
	t.daemonBuild = conn.AckAttr(daemon.AckAttrBuild)
	t.mu.Unlock()
	return nil
}

// TakeBuildNotice is the notice that the daemon the thread joined runs another
// build than this chat, once per daemon: "" for the same build, or for a
// notice already taken, such as after reconnecting to the same daemon.
func (t *Thread) TakeBuildNotice() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.daemonBuild == t.saidBuild {
		return ""
	}
	t.saidBuild = t.daemonBuild
	return daemon.BuildNotice(t.daemonBuild)
}

// sayBuild tells the running UI once that the daemon runs another build.
func (t *Thread) sayBuild() {
	if notice := t.TakeBuildNotice(); notice != "" {
		t.post(tui.ShowErrorEvent{Error: notice})
	}
}

// Close stops reconnecting and hangs up.
func (t *Thread) Close() {
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	t.closed = true
	conn := t.conn
	t.mu.Unlock()
	close(t.done)
	if conn != nil {
		conn.Close()
	}
}

// Follow makes the connection follow the conversation id, creating it on the
// worker when it does not exist yet. opts apply when the daemon starts the
// thread's worker, and a session that runs remotely is followed there.
func (t *Thread) Follow(ctx context.Context, id string, opts sessionsdomain.ThreadOptions) error {
	t.mu.Lock()
	placement := t.placement
	t.mu.Unlock()
	if placement.Remote() {
		opts.Workspace, opts.WorkspaceDir = placement.Workspace, placement.WorkspaceDir
	}
	frame := sessionsdomain.NewResumeFrame(id, t.projectDir(), opts)
	if _, err := t.Request(ctx, frame, agui.EventTypeMessagesSnapshot); err != nil {
		return err
	}
	t.mu.Lock()
	t.following, t.live = id, id
	t.mu.Unlock()
	if !placement.Remote() {
		t.locate(ctx, id)
	}
	return nil
}

// SessionProject is the project dir of a session this machine's daemon runs,
// from its lease, or "" when another workspace runs it or no lease names one.
func (t *Thread) SessionProject(ctx context.Context, id string) string {
	if t.leases == nil {
		return ""
	}
	lease, found, err := t.leases.GetLease(ctx, id)
	t.mu.Lock()
	local := t.placement.Local
	t.mu.Unlock()
	if err != nil || !found || lease.Workspace != local {
		return ""
	}
	return lease.WorkspaceDir
}

// projectDir is the project every request names, which MoveTo changes.
func (t *Thread) projectDir() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.opts.ProjectDir
}

// MoveTo makes this a daemon chat in projectDir. It is for attaching, before
// the thread follows a session, since every request names the project dir.
func (t *Thread) MoveTo(projectDir string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.opts.ProjectDir = projectDir
}

// locate reads where the session of id runs from its lease, so a session
// another workspace owns shows as running there.
func (t *Thread) locate(ctx context.Context, id string) {
	workspace, workspaceDir := "", ""
	if t.leases != nil {
		if lease, found, err := t.leases.GetLease(ctx, id); err == nil && found {
			workspace, workspaceDir = lease.Workspace, lease.WorkspaceDir
		}
	}
	t.mu.Lock()
	if workspace == "" || workspace == t.placement.Local {
		workspace, workspaceDir = t.placement.Local, t.opts.ProjectDir
	}
	t.placement.Workspace, t.placement.WorkspaceDir = workspace, workspaceDir
	t.placement.Protocol = t.protocolOf(workspace)
	placement := t.placement
	t.mu.Unlock()
	t.postPlacement(placement)
}

// Follows reports whether the connection follows the conversation id, which
// it also does once a rollover or an accepted plan moved the thread on to id.
func (t *Thread) Follows(id string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return id != "" && (id == t.following || id == t.live)
}

// Live is the conversation the followed thread holds now.
func (t *Thread) Live() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.live != "" {
		return t.live
	}
	return t.following
}

// protocolOf is the peer protocol the local daemon reaches a workspace over,
// from the config it shares, "" for its own workspace.
func (t *Thread) protocolOf(workspace string) string {
	entry, ok := t.cfg.Daemon.Remote(workspace)
	if !ok {
		return ""
	}
	return string(entry.EffectiveProtocol())
}

// Placement is where the followed session runs.
func (t *Thread) Placement() tui.SessionPlacement {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.placement
}

// Synced is how many entries of conversation id the worker already has, so a
// turn sends only the user's new messages.
func (t *Thread) Synced(id string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.synced[id]
}

// SetSynced records that the worker has the first n entries of id.
func (t *Thread) SetSynced(id string, n int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.synced[id] = n
}

// Generation counts the connections to the daemon, since a daemon that
// restarted meanwhile runs a fresh worker behind the same thread.
func (t *Thread) Generation() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.generation
}

// Running reports whether the followed thread has an open run.
func (t *Thread) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

// Pending reports whether run frames wait to be read.
func (t *Thread) Pending() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.inbox) > 0
}

// Send writes one frame to the daemon.
func (t *Thread) Send(frame any) error {
	t.mu.Lock()
	conn := t.conn
	t.mu.Unlock()
	if conn == nil {
		return ErrOffline
	}
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	return conn.Send(data)
}

// Request sends frame and returns the first reply of replyType, or the error a
// RUN_ERROR without a run carries in its place.
func (t *Thread) Request(ctx context.Context, frame any, replyType string) ([]byte, error) {
	return t.request(ctx, frame, replyType, "")
}

// request is Request for the reply of replyType carrying id, or for the first
// one of that type when id is "".
func (t *Thread) request(ctx context.Context, frame any, replyType, id string) ([]byte, error) {
	w := &waiter{replyType: replyType, id: id, reply: make(chan reply, 1)}
	t.mu.Lock()
	if t.conn == nil {
		t.mu.Unlock()
		return nil, ErrOffline
	}
	t.waiters = append(t.waiters, w)
	t.mu.Unlock()
	if err := t.Send(frame); err != nil {
		t.dropWaiter(w)
		return nil, err
	}
	select {
	case r := <-w.reply:
		return r.frame, r.err
	case <-ctx.Done():
		t.dropWaiter(w)
		return nil, ctx.Err()
	}
}

// awaits reports whether the reply h is the one w waits for.
func (w *waiter) awaits(h header) bool {
	return w.replyType == h.Type && (w.id == "" || w.id == h.ID)
}

func (t *Thread) dropWaiter(w *waiter) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.waiters = slices.DeleteFunc(t.waiters, func(other *waiter) bool { return other == w })
}

// Consume marks a request as the reader of the run frames until the returned
// release runs, so a run it started does not ask the TUI to follow it. A run
// that started while the request was finishing, as an accepted plan's does,
// asks once the release runs. A request may start before the last one's
// release ran, so only the last release does.
func (t *Thread) Consume() func() {
	t.mu.Lock()
	t.consumers++
	t.unfollowed = false
	t.mu.Unlock()
	return func() {
		t.mu.Lock()
		t.consumers--
		started := t.consumers == 0 && slices.ContainsFunc(t.inbox, func(frame []byte) bool {
			return Marker(frame) == "" && agui.FrameType(frame) == agui.EventTypeRunStarted
		})
		t.unfollowed = t.unfollowed || started
		t.mu.Unlock()
		if started {
			t.post(tui.FollowRunEvent{})
		}
	}
}

// Unfollowed reports whether a run started, or one suspended on a prompt was
// replayed, with no turn reading the thread since, or a run is under way. A
// chat that attached before its UI could take the follow request still owes it.
func (t *Thread) Unfollowed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.unfollowed || t.running
}

// DiscardSettled drops queued frames of runs that already ended, which the
// reconcile of the next turn's history covers, so a new turn reads only what
// is still to come.
func (t *Thread) DiscardSettled() {
	t.mu.Lock()
	defer t.mu.Unlock()
	last := -1
	for i, frame := range t.inbox {
		var h header
		if json.Unmarshal(frame, &h) == nil && (h.Type == agui.EventTypeRunFinished || h.Type == agui.EventTypeRunError) {
			last = i
		}
	}
	t.inbox = t.inbox[last+1:]
}

// Next returns the next run frame, waiting for one. A cancelled reader takes no
// frame and passes on a wake it may have used up, so the next reader sees them.
func (t *Thread) Next(ctx context.Context) ([]byte, error) {
	for {
		if err := ctx.Err(); err != nil {
			t.signal()
			return nil, err
		}
		t.mu.Lock()
		if len(t.inbox) > 0 {
			frame := t.inbox[0]
			t.inbox = t.inbox[1:]
			t.mu.Unlock()
			return frame, nil
		}
		t.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.wake:
		}
	}
}

// Marker reports which connection marker a frame Next returned is, or "".
func Marker(frame []byte) string {
	var h header
	if json.Unmarshal(frame, &h) != nil {
		return ""
	}
	switch h.Type {
	case markerOffline, markerReconnected:
		return h.Type
	}
	return ""
}

func (t *Thread) Attach(*agui.Conn) {}

// Handle routes one daemon frame without blocking the socket.
func (t *Thread) Handle(_ *agui.Conn, data []byte) {
	frame := slices.Clone(data)
	var h header
	if json.Unmarshal(frame, &h) != nil {
		return
	}
	switch h.Type {
	case "thread_activity":
		t.trackActivity(frame)
	case "browser_extension_status":
		t.onExtensionStatus(frame)
	case "teleport_progress":
		t.onProgress(frame)
	case "session_teleported":
		t.onTeleported(frame)
	case roomsdomain.FrameRoomPost:
		t.onRoomPost(frame)
	case roomsdomain.FrameRoomActivity:
		t.onRoomActivity(frame)
	case roomsdomain.FrameRoomCleared:
		t.onRoomCleared(frame)
	default:
		if !t.answer(h, frame) && isRunFrame(h.Type) {
			t.push(h, frame)
		}
	}
}

// Detach notes the dropped connection: waiting requests fail, the request
// reading run frames learns of it, and reconnecting starts.
func (t *Thread) Detach(conn *agui.Conn) {
	t.mu.Lock()
	if t.conn != conn {
		t.mu.Unlock()
		return
	}
	t.conn = nil
	t.placement.Offline = true
	waiters := t.waiters
	t.waiters = nil
	closed := t.closed
	placement := t.placement
	inRoom := t.room != ""
	t.mu.Unlock()
	for _, w := range waiters {
		w.reply <- reply{err: ErrOffline}
	}
	if closed {
		return
	}
	t.pushMarker(markerOffline)
	t.postPlacement(placement)
	if t.sessionless && inRoom {
		t.post(tui.SetStatusEvent{Message: "Lost infer daemon, the room comes back once it runs again", StatusType: tui.StatusWorking})
	}
	go t.reconnect()
}

// reconnect redials with a jittered backoff until the thread is followed
// again, then tells the reading request and the UI.
func (t *Thread) reconnect() {
	delay := time.Second
	for {
		select {
		case <-t.done:
			return
		case <-time.After(delay/2 + rand.N(delay/2+1)):
		}
		if err := t.rejoin(); err != nil {
			logger.Debug("daemon chat could not reconnect yet", "error", err)
			delay = min(delay*2, maxBackoff)
			continue
		}
		t.pushMarker(markerReconnected)
		t.postPlacement(t.Placement())
		return
	}
}

// rejoin dials the daemon and follows the thread and its room again. A
// connection that cannot follow the thread is let go without starting another
// reconnect.
func (t *Thread) rejoin() error {
	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()
	if err := t.dialOnce(ctx); err != nil {
		return err
	}
	if id := t.Live(); id != "" {
		if err := t.Follow(ctx, id, sessionsdomain.ThreadOptions{}); err != nil {
			t.mu.Lock()
			conn := t.conn
			t.conn = nil
			t.mu.Unlock()
			if conn != nil {
				conn.Close()
			}
			return err
		}
	}
	t.refollowRoom(ctx)
	return nil
}

// dialOnce connects unless a connection is up, one dial at a time, so a lazy
// dial and a reconnect never both open one. Both run under a live UI, which
// hears once that the daemon runs another build.
func (t *Thread) dialOnce(ctx context.Context) error {
	t.dialMu.Lock()
	defer t.dialMu.Unlock()
	t.mu.Lock()
	connected := t.conn != nil
	t.mu.Unlock()
	if connected {
		return nil
	}
	if err := t.Connect(ctx); err != nil {
		return err
	}
	t.sayBuild()
	return nil
}

// dialLazily connects a sessionless thread on first use. A daemon chat's
// thread connects at startup and reconnects on its own.
func (t *Thread) dialLazily(ctx context.Context) error {
	if !t.sessionless {
		return nil
	}
	return t.dialOnce(ctx)
}

// postPlacement tells the UI where the session runs, which a sessionless
// thread, serving a chat that runs here, never does.
func (t *Thread) postPlacement(placement tui.SessionPlacement) {
	if !t.sessionless {
		t.post(tui.SessionPlacementChangedEvent{Placement: placement})
	}
}

// answer hands a reply to the oldest request waiting for it. A RUN_ERROR
// without a run fails every waiting request: the daemon sends one when the
// thread's worker failed, which drops every request it had.
func (t *Thread) answer(h header, frame []byte) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if h.Type == agui.EventTypeRunError && h.RunID == "" {
		refused := t.waiters
		t.waiters = nil
		for _, w := range refused {
			w.reply <- reply{err: errors.New(h.Message)}
		}
		return len(refused) > 0
	}
	for i, w := range t.waiters {
		if w.awaits(h) {
			t.waiters = slices.Delete(t.waiters, i, i+1)
			w.reply <- reply{frame: frame}
			return true
		}
	}
	return false
}

// push queues a run frame. A run that starts, or suspends on a prompt, while
// no request reads asks the TUI to follow it.
func (t *Thread) push(h header, frame []byte) {
	t.mu.Lock()
	switch h.Type {
	case agui.EventTypeRunStarted:
		t.running = true
		if h.ThreadID != "" {
			t.live = h.ThreadID
		}
	case agui.EventTypeRunFinished, agui.EventTypeRunError:
		t.running = false
	}
	t.inbox = append(t.inbox, frame)
	follow := t.consumers == 0 && (h.Type == agui.EventTypeRunStarted || h.Type == agui.EventTypeRunFinished && h.Outcome.Type == "interrupt")
	t.unfollowed = t.unfollowed || follow
	t.mu.Unlock()
	t.signal()
	if follow {
		t.post(tui.FollowRunEvent{})
	}
}

// pushMarker tells the turn reading the inbox that the connection dropped or
// came back. With no turn reading, there is nobody to tell, and a marker left
// queued would end the next turn before its run starts.
func (t *Thread) pushMarker(marker string) {
	frame, _ := json.Marshal(map[string]string{"type": marker})
	t.mu.Lock()
	if t.consumers == 0 {
		t.mu.Unlock()
		return
	}
	t.inbox = append(t.inbox, frame)
	t.mu.Unlock()
	t.signal()
}

func (t *Thread) signal() {
	select {
	case t.wake <- struct{}{}:
	default:
	}
}

// activeThread is one thread a thread_activity frame names as running.
type activeThread struct {
	ProjectDir     string `json:"project_dir"`
	ConversationID string `json:"conversation_id"`
}

// trackActivity notes from thread_activity whether the followed thread runs.
func (t *Thread) trackActivity(frame []byte) {
	var activity struct {
		Threads []activeThread `json:"threads"`
	}
	if json.Unmarshal(frame, &activity) != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	followed := activeThread{ProjectDir: t.opts.ProjectDir, ConversationID: t.following}
	t.running = slices.Contains(activity.Threads, followed)
}

func (t *Thread) onExtensionStatus(frame []byte) {
	var status struct {
		Connected bool `json:"connected"`
	}
	if json.Unmarshal(frame, &status) == nil {
		t.post(agentdomain.BrowserExtensionStatusEvent{Connected: status.Connected})
	}
}

// post queues a UI notification for the notifier goroutine.
func (t *Thread) post(event any) {
	t.mu.Lock()
	t.queue = append(t.queue, event)
	t.mu.Unlock()
	select {
	case t.notes <- struct{}{}:
	default:
	}
}

// deliverNotes hands queued notifications to the UI one at a time, since
// the UI may block until it consumed each.
func (t *Thread) deliverNotes() {
	for {
		select {
		case <-t.done:
			return
		case <-t.notes:
		}
		for {
			t.mu.Lock()
			if len(t.queue) == 0 {
				t.mu.Unlock()
				break
			}
			event := t.queue[0]
			t.queue = t.queue[1:]
			notifier := t.notifier
			t.mu.Unlock()
			if notifier != nil {
				notifier.Notify(event)
			}
		}
	}
}

// isRunFrame reports whether a frame type is an AG-UI event, which only runs
// carry. App frames are lowercase.
func isRunFrame(frameType string) bool {
	return frameType != "" && strings.ToUpper(frameType[:1]) == frameType[:1]
}
