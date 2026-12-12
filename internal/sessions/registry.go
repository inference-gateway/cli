package sessions

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	uuid "github.com/google/uuid"

	constants "github.com/inference-gateway/cli/internal/platform/constants"
	formatting "github.com/inference-gateway/cli/internal/platform/formatting"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	roomsdomain "github.com/inference-gateway/cli/internal/rooms/domain"
	scheddomain "github.com/inference-gateway/cli/internal/scheduler/domain"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

const (
	frameNewSession         = "new_session"
	frameResumeConversation = sessionsdomain.FrameResumeConversation
	frameApprovalResponse   = "approval_response"
	frameStopThread         = "stop_thread"
	frameRunAgentInput      = "run_agent_input"
	frameAddNote            = "add_note"
	frameToolRequest        = "tool_request"
	frameToolResult         = "tool_result"
	frameCompletionRequest  = "completion_request"
	frameCompletionResult   = "completion_result"
	frameThreadActivity     = "thread_activity"
	frameReadFrame          = "read_frame"
	frameScreenInput        = "screen_input"
	frameScreenControl      = "screen_control"
	frameScreenResult       = "screen_result"
	frameRewindConversation = "rewind_conversation"
	frameWriteDownload      = "write_download"
	frameDownloadWritten    = "download_written"
	frameListHistory        = "list_history"
	frameHistory            = "history"

	outboundBrowserCommand = "browser_command"
)

// historyListLimit caps a history reply, the same as the worker panel's.
const historyListLimit = 1000

// forwarded are the frames that go to the client's own thread unchanged: the
// run input that starts and continues its runs, the frame that stops one, the
// question answers and the notes a client adds to the conversation.
var forwarded = map[string]bool{
	frameRunAgentInput:       true,
	frameAddNote:             true,
	"interrupt":              true,
	"user_question_response": true,
}

// runsOnlyOnItsSession are the panel requests that act on one session's screen
// or conversation, which no other thread of the project can answer.
var runsOnlyOnItsSession = map[string]bool{
	frameReadFrame:          true,
	frameScreenInput:        true,
	frameScreenControl:      true,
	frameRewindConversation: true,
}

// replyTypes maps each panel request to the reply frames its worker answers
// with, which go back to the requester instead of the whole thread.
var replyTypes = map[string][]string{
	"list_conversations":    {"conversations"},
	"list_skills":           {"skills"},
	"list_shortcuts":        {"shortcuts"},
	"list_issues":           {"issues"},
	"list_files":            {"files"},
	"list_models":           {"models"},
	"select_model":          {"models", "mode"},
	"set_mode":              {"mode"},
	"export_conversation":   {"conversation_export"},
	"import_conversation":   {"conversation_imported"},
	frameRewindConversation: {"conversation_rewound"},
	"list_artifacts":        {"artifacts"},
	"read_artifact":         {"artifact"},
	frameWriteDownload:      {frameDownloadWritten},
	"list_tasks":            {"tasks"},
	"cancel_task":           {"task_cancelled"},
	frameReadFrame:          {"frame"},
	frameScreenInput:        {frameScreenResult},
	frameScreenControl:      {frameScreenResult},
	frameToolRequest:        {frameToolResult},
	frameCompletionRequest:  {frameCompletionResult},
	frameSelectAgent:        {frameAgent},
}

var errNoThread = errors.New("open a thread with new_session or resume_conversation first")

var errDraining = errors.New("the session's previous worker is still shutting down, try again in a moment")

var errAtRest = errors.New("the session is moving to another workspace, try again once it arrived")

// notOpenError refuses a frame that runs only on its session when that
// session is not open in its project dir.
type notOpenError struct {
	id, dir string
}

func (e notOpenError) Error() string {
	return fmt.Sprintf("session %s is not open in %s", e.id, e.dir)
}

// clientRefusal reports whether err refuses a frame for the state the client
// found the session in, which the RUN_ERROR it gets explains, as opposed to a
// fault of the registry or the worker.
func clientRefusal(err error) bool {
	var notOpen notOpenError
	return errors.Is(err, errNoThread) || errors.Is(err, errDraining) || errors.Is(err, errAtRest) || errors.As(err, &notOpen)
}

type clientFrame struct {
	Type       string `json:"type"`
	ID         string `json:"id"`
	ProjectDir string `json:"project_dir"`
	ToolCallID string `json:"tool_call_id"`
	Name       string `json:"name"`
	Data       string `json:"data"`
	Resolved   bool   `json:"resolved"`
	Input      struct {
		RunID string `json:"runId"`
	} `json:"input"`
	sessionsdomain.ThreadOptions
}

type workerLine struct {
	Type    string          `json:"type"`
	ID      string          `json:"id"`
	RunID   string          `json:"runId"`
	Name    string          `json:"name"`
	Value   json.RawMessage `json:"value"`
	Outcome struct {
		Type       string          `json:"type"`
		Interrupts json.RawMessage `json:"interrupts"`
	} `json:"outcome"`
	Snapshot struct {
		BackgroundTasks backgroundTasks `json:"backgroundTasks"`
	} `json:"snapshot"`
	Delta json.RawMessage `json:"delta"`
}

// backgroundTasks is the worker's backgroundTasks state key: how many jobs it
// still runs, which keeps the worker alive after the user's turn.
type backgroundTasks struct {
	Running int `json:"running"`
}

// runningJobs reads the job count a STATE_DELTA patches into backgroundTasks,
// or nil when the delta touches another key.
func runningJobs(delta json.RawMessage) *int {
	var ops []struct {
		Path  string          `json:"path"`
		Value backgroundTasks `json:"value"`
	}
	if json.Unmarshal(delta, &ops) != nil {
		return nil
	}
	for _, op := range ops {
		if op.Path == "/backgroundTasks" {
			return &op.Value.Running
		}
	}
	return nil
}

// workerInterrupt is one interrupt a suspended run's terminal line waits on.
type workerInterrupt struct {
	ID string `json:"id"`
}

// Registry is the daemon's thread registry. It runs one worker per thread,
// relays frames both ways and stops idle workers. The first answer wins for a
// resume or a panel approval. finished and away outlive their threads to answer
// AgentsDone, and draining holds threads whose reaped worker has not exited, so
// no second worker writes the same conversation.
type Registry struct {
	launch      sessionsdomain.LaunchWorker
	idle        time.Duration
	browser     sessionsdomain.BrowserRelay
	agents      sessionsdomain.ResolveAgent
	history     sessionsdomain.InputHistory
	maxDownload int64
	mu          sync.Mutex
	closed      bool
	threads     map[sessionsdomain.ThreadKey]*thread
	subs        map[sessionsdomain.Client]*thread
	approvals   map[string]*thread
	all         map[sessionsdomain.Client]struct{}
	lastActive  time.Time
	finished    map[sessionsdomain.ThreadKey]bool
	away        map[sessionsdomain.ThreadKey]bool
	draining    map[sessionsdomain.ThreadKey]struct{}
}

// thread is one project dir plus conversation id and the worker running it,
// which is nil until launched, after it exits and while at rest. interruptsRaw
// is the suspended run's interrupts as written, for checkpoints, and suspended
// is the terminal line replayed to new followers while they are open.
type thread struct {
	key           sessionsdomain.ThreadKey
	opts          sessionsdomain.ThreadOptions
	worker        sessionsdomain.Worker
	clients       map[sessionsdomain.Client]struct{}
	waiting       map[string][]sessionsdomain.Client
	runID         string
	interrupts    map[string]struct{}
	interruptsRaw json.RawMessage
	suspended     []byte
	jobs          int
	active        time.Time
	launchErr     error
	atRest        bool
}

// NewRegistry builds a registry that launches workers with launch and stops
// the ones nobody follows once they sat idle for idle.
func NewRegistry(launch sessionsdomain.LaunchWorker, idle time.Duration) *Registry {
	return &Registry{
		launch:     launch,
		idle:       idle,
		threads:    make(map[sessionsdomain.ThreadKey]*thread),
		subs:       make(map[sessionsdomain.Client]*thread),
		approvals:  make(map[string]*thread),
		all:        make(map[sessionsdomain.Client]struct{}),
		lastActive: time.Now(),
		finished:   make(map[sessionsdomain.ThreadKey]bool),
		away:       make(map[sessionsdomain.ThreadKey]bool),
		draining:   make(map[sessionsdomain.ThreadKey]struct{}),
	}
}

// RouteBrowser wires the relay worker browser_command frames take to the
// extension connection. Call it once before any worker launches, which is what
// lets pump read the field without the registry lock.
func (r *Registry) RouteBrowser(relay sessionsdomain.BrowserRelay) {
	r.browser = relay
}

// ResolveAgents wires how a thread opened with an agent option gets that
// agent's options. Call it once before the first frame, like RouteBrowser.
func (r *Registry) ResolveAgents(resolve sessionsdomain.ResolveAgent) {
	r.agents = resolve
}

// LimitDownloads caps the file a write_download carries, refused here before
// it is relayed anywhere. Call it once before the first frame, like RouteBrowser.
func (r *Registry) LimitDownloads(maxBytes int64) {
	r.maxDownload = maxBytes
}

// KeepHistory records what people type into every thread and answers
// list_history from it, so a thread whose worker runs on another workspace
// recalls the same history as a local one. Call it once before the first
// frame, like RouteBrowser.
func (r *Registry) KeepHistory(store sessionsdomain.InputHistory) {
	r.history = store
}

// Attach registers a connected client so thread_activity frames reach it even
// before it follows any thread, and answers with what streams right now - a
// client that attaches mid-run learns nothing else until the next run state
// change. Detach drops it again.
func (r *Registry) Attach(c sessionsdomain.Client) {
	r.mu.Lock()
	r.all[c] = struct{}{}
	r.lastActive = time.Now()
	frame := r.activityFrame()
	r.mu.Unlock()
	c.Deliver(frame)
}

// Handle routes one client frame. new_session and resume_conversation make
// the client follow that thread, panel requests run on a worker in their
// project dir, and approval_response answers the approval it names once.
func (r *Registry) Handle(c sessionsdomain.Client, frame []byte) {
	var f clientFrame
	if err := json.Unmarshal(frame, &f); err != nil {
		logger.Debug("sessions dropped an undecodable client frame", "error", err)
		return
	}
	if f.Type == frameApprovalResponse {
		r.answer(c, f.ToolCallID, frame)
		return
	}
	if f.Type == frameStopThread {
		r.stopThread(f)
		return
	}
	if f.Type == frameListHistory {
		c.Deliver(r.historyReply(c, f))
		return
	}
	if f.Type == frameWriteDownload && r.maxDownload > 0 {
		if size := base64Size(f.Data); size > r.maxDownload {
			c.Deliver(downloadRefusal(f, fmt.Sprintf("%s is %s, over the %s a download may be - raise daemon.max_download_mb to take it", f.Name, formatting.FormatBytes(size), formatting.FormatBytes(r.maxDownload))))
			return
		}
	}
	if f.Type == frameSelectAgent {
		resolved, err := r.resolveSelectAgent(c, f)
		if err != nil {
			c.Deliver(agentRefusal(f.Agent, err))
			return
		}
		frame = resolved
	}
	t, w, err := r.route(c, f, frame)
	if err != nil {
		logRoutingFailure(f, t, err)
		c.Deliver(runError(f.Input.RunID, err.Error()))
		return
	}
	if w == nil {
		return
	}
	if err := w.Send(frame); err != nil {
		logger.Warn("sessions could not deliver a frame to the thread's worker", append(t.tags(), "frame", f.Type, "error", err)...)
		r.unwait(t, c, f)
		c.Deliver(runError(f.Input.RunID, fmt.Sprintf("the session worker did not take the frame: %v", err)))
		return
	}
	if f.Type == frameRunAgentInput {
		r.recordInput(t, frame)
	}
}

// recordInput keeps the messages of a run_agent_input a person typed into the
// thread's project history. What an agent or a room composed is left out, as
// the worker's own panel leaves it out.
func (r *Registry) recordInput(t *thread, frame []byte) {
	if r.history == nil || !typedByPerson(t.opts) {
		return
	}
	for _, text := range inputTexts(frame) {
		if err := r.history.AppendHistory(context.Background(), t.key.ProjectDir, text); err != nil {
			logger.Warn("sessions could not record the input history", append(t.tags(), "error", err)...)
		}
	}
}

func typedByPerson(opts sessionsdomain.ThreadOptions) bool {
	invokedBy := opts.Origin.InvokedBy
	return opts.Subagent == nil && opts.Origin.SentBy == "" &&
		invokedBy != scheddomain.SubagentInvokedByAgent && invokedBy != roomsdomain.InvokedByRoom
}

// historyReply answers list_history for the frame's project dir, or the
// requester's own thread's when it names none, without touching any worker.
// A frame naming neither is refused like any other panel request.
func (r *Registry) historyReply(c sessionsdomain.Client, f clientFrame) []byte {
	dir, err := r.historyDir(c, f)
	if err != nil {
		return runError("", err.Error())
	}
	reply := struct {
		Type    string   `json:"type"`
		ID      string   `json:"id,omitempty"`
		History []string `json:"history"`
	}{Type: frameHistory, ID: f.ID, History: []string{}}
	if r.history != nil {
		loaded, loadErr := r.history.LoadHistory(context.Background(), dir, historyListLimit)
		if loadErr != nil {
			logger.Warn("sessions could not load the input history", "project_dir", dir, "error", loadErr)
		}
		reply.History = append(reply.History, loaded...)
	}
	encoded, _ := json.Marshal(reply)
	return encoded
}

func (r *Registry) historyDir(c sessionsdomain.Client, f clientFrame) (string, error) {
	if f.ProjectDir != "" {
		return projectDir(f.ProjectDir)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	own := r.subs[c]
	if own == nil {
		return "", errNoThread
	}
	return own.key.ProjectDir, nil
}

// logRoutingFailure logs a frame the registry could not route, with the
// thread's tags when the frame reached one and the frame's own project dir
// and conversation id otherwise, as far as the frame declared them. A refusal
// the client's own state explains is a debug line, the rest a warning.
func logRoutingFailure(f clientFrame, t *thread, err error) {
	log := logger.Warn
	if clientRefusal(err) {
		log = logger.Debug
	}
	if t != nil {
		log("sessions could not route a client frame to its thread", append(t.tags(), "frame", f.Type, "error", err)...)
		return
	}
	args := []any{"frame", f.Type, "project_dir", f.ProjectDir, "error", err}
	if f.Type == frameResumeConversation {
		args = append(args, "conversation_id", f.ID)
	}
	log("sessions has no thread for a client frame", args...)
}

// Detach drops a disconnected client. Its thread keeps running an open turn
// and is stopped once idle.
func (r *Registry) Detach(c sessionsdomain.Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t := r.subs[c]; t != nil {
		delete(t.clients, c)
		t.active = time.Now()
	}
	delete(r.subs, c)
	delete(r.all, c)
	r.lastActive = time.Now()
}

// Run stops idle workers until ctx ends, then stops every worker and waits
// for them to exit.
func (r *Registry) Run(ctx context.Context) {
	ticker := time.NewTicker(max(r.idle/2, time.Millisecond))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			r.stopAll()
			return
		case now := <-ticker.C:
			r.reap(now)
		}
	}
}

// route picks the frame's thread and returns it along with the worker to
// send to, nil worker when the frame has nowhere to go.
func (r *Registry) route(c sessionsdomain.Client, f clientFrame, frame []byte) (*thread, sessionsdomain.Worker, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case f.Type == frameNewSession || f.Type == frameResumeConversation:
		t, err := r.openLocked(c, f)
		if err != nil {
			return nil, nil, err
		}
		return r.awaitWorkerLocked(t, c, f)
	case forwarded[f.Type]:
		t := r.subs[c]
		if t == nil {
			return nil, nil, errNoThread
		}
		if f.Type == frameRunAgentInput {
			forward, err := resumePolicyLocked(t, frame)
			if err != nil || !forward {
				return t, nil, err
			}
		}
		if t.worker == nil && f.Type != frameRunAgentInput {
			return t, nil, nil
		}
		w, err := r.workerLocked(t)
		return t, w, err
	case replyTypes[f.Type] != nil:
		t, err := r.pickLocked(c, f)
		if err != nil {
			return nil, nil, err
		}
		return r.awaitWorkerLocked(t, c, f)
	}
	return nil, nil, nil
}

// awaitWorkerLocked returns t's worker and queues c for the replies f asks
// for. A frame no worker takes queues nothing, so a refused request never
// takes the reply of a later one.
func (r *Registry) awaitWorkerLocked(t *thread, c sessionsdomain.Client, f clientFrame) (*thread, sessionsdomain.Worker, error) {
	w, err := r.workerLocked(t)
	if err != nil {
		return t, nil, err
	}
	for _, key := range replyKeys(f) {
		t.wait(key, c)
	}
	return t, w, nil
}

// unwait takes c out of the reply queues of a frame its worker did not take.
func (r *Registry) unwait(t *thread, c sessionsdomain.Client, f clientFrame) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, key := range replyKeys(f) {
		t.unwait(key, c)
	}
}

// replyKeys names the reply queues a client frame waits in: the snapshot of
// the thread it opens, or the replies of its panel request.
func replyKeys(f clientFrame) []string {
	if f.Type == frameNewSession || f.Type == frameResumeConversation {
		return []string{agui.EventTypeMessagesSnapshot}
	}
	keys := make([]string, 0, len(replyTypes[f.Type]))
	for _, reply := range replyTypes[f.Type] {
		keys = append(keys, replyKey(reply, f.ID))
	}
	return keys
}

// openLocked gets or creates the thread a new_session or resume_conversation
// names and makes c follow it. Options apply when the thread's worker launches.
func (r *Registry) openLocked(c sessionsdomain.Client, f clientFrame) (*thread, error) {
	dir, err := projectDir(f.ProjectDir)
	if err != nil {
		return nil, err
	}
	id := f.ID
	if f.Type == frameNewSession {
		id = uuid.NewString()
	}
	if id == "" {
		return nil, errors.New("resume_conversation needs the conversation id")
	}
	key := sessionsdomain.ThreadKey{ProjectDir: dir, ConversationID: id}
	t := r.threads[key]
	if t == nil {
		opts, err := r.resolveAgent(dir, f.ThreadOptions)
		if err != nil {
			return nil, err
		}
		t = newThread(key, opts)
		r.threads[key] = t
	}
	if prev := r.subs[c]; prev != nil && prev != t {
		delete(prev.clients, c)
		prev.active = time.Now()
	}
	r.subs[c] = t
	t.clients[c] = struct{}{}
	return t, nil
}

// resolveAgent overlays the agent a new thread names onto its options, so the
// thread keeps what the agent resolved to for its relaunches and teleports.
func (r *Registry) resolveAgent(dir string, opts sessionsdomain.ThreadOptions) (sessionsdomain.ThreadOptions, error) {
	if opts.Agent == "" || r.agents == nil {
		return opts, nil
	}
	return r.agents(dir, opts)
}

// pickLocked picks the thread a panel request runs on: the client's own when
// it is in the requested project dir, else the thread of the session the
// request names unless it is at rest mid-teleport, its worker relaunched where
// the session lives, else any live one there,
// else a fresh thread in that dir that nobody follows. A request in
// runsOnlyOnItsSession runs on the thread it names or fails.
func (r *Registry) pickLocked(c sessionsdomain.Client, f clientFrame) (*thread, error) {
	own := r.subs[c]
	if f.ProjectDir == "" {
		if own == nil {
			return nil, errNoThread
		}
		return own, nil
	}
	dir, err := projectDir(f.ProjectDir)
	if err != nil {
		return nil, err
	}
	named := r.threads[sessionsdomain.ThreadKey{ProjectDir: dir, ConversationID: f.ID}]
	if runsOnlyOnItsSession[f.Type] {
		if named == nil {
			return nil, notOpenError{id: f.ID, dir: dir}
		}
		return named, nil
	}
	if own != nil && own.key.ProjectDir == dir {
		return own, nil
	}
	if named != nil && !named.atRest {
		return named, nil
	}
	for _, t := range r.threads {
		if t.key.ProjectDir == dir && t.worker != nil {
			return t, nil
		}
	}
	key := sessionsdomain.ThreadKey{ProjectDir: dir, ConversationID: uuid.NewString()}
	t := newThread(key, sessionsdomain.ThreadOptions{})
	r.threads[key] = t
	return t, nil
}

// workerLocked returns t's worker, launching it first when it is not running.
func (r *Registry) workerLocked(t *thread) (sessionsdomain.Worker, error) {
	t.active = time.Now()
	r.lastActive = t.active
	if t.atRest {
		return nil, errAtRest
	}
	if t.worker != nil {
		return t.worker, nil
	}
	if r.closed {
		return nil, errors.New("the daemon is shutting down")
	}
	if t.launchErr != nil {
		return nil, t.launchErr
	}
	if _, draining := r.draining[t.key]; draining {
		return nil, errDraining
	}
	w, err := r.launch(t.key, t.opts)
	if err != nil {
		clear(t.waiting)
		t.launchErr = fmt.Errorf("launching the session worker in %s: %w", t.key.ProjectDir, err)
		if len(t.clients) == 0 {
			delete(r.threads, t.key)
		}
		return nil, t.launchErr
	}
	t.worker = w
	go r.pump(t, w)
	return w, nil
}

// answer sends the first approval_response for a pending approval to its
// worker and tells the thread's other clients it is resolved. Later answers
// find nothing pending and are dropped.
func (r *Registry) answer(c sessionsdomain.Client, toolCallID string, frame []byte) {
	r.mu.Lock()
	t := r.approvals[toolCallID]
	delete(r.approvals, toolCallID)
	var w sessionsdomain.Worker
	var others []sessionsdomain.Client
	if t != nil {
		w = t.worker
		others = t.clientsExcept(c)
		t.active = time.Now()
	}
	r.mu.Unlock()

	if w == nil {
		return
	}
	if err := w.Send(frame); err != nil {
		c.Deliver(runError("", fmt.Sprintf("the session worker did not take the approval: %v", err)))
		return
	}
	resolved := approvalResolved(toolCallID)
	for _, other := range others {
		other.Deliver(resolved)
	}
}

// resumePolicyLocked checks a run input's resume entries against the open
// interrupts of the thread's last suspended run. The first resume wins and
// forwards. A resume that answers nothing open is dropped, and one that misses
// an open interrupt is refused.
func resumePolicyLocked(t *thread, frame []byte) (bool, error) {
	answered := resumeIDs(frame)
	if len(answered) == 0 {
		return true, nil
	}
	if len(t.interrupts) == 0 {
		return false, nil
	}
	var missing []string
	for id := range t.interrupts {
		if !slices.Contains(answered, id) {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return false, fmt.Errorf("the resume must answer every open interrupt of the run: missing %s", strings.Join(missing, ", "))
	}
	t.interrupts = nil
	return true, nil
}

// resumeIDs reads the interrupt ids one run_agent_input frame's resume answers.
func resumeIDs(frame []byte) []string {
	var f struct {
		Input struct {
			Resume []struct {
				InterruptID string `json:"interruptId"`
			} `json:"resume"`
		} `json:"input"`
	}
	if json.Unmarshal(frame, &f) != nil {
		return nil
	}
	ids := make([]string, 0, len(f.Input.Resume))
	for _, entry := range f.Input.Resume {
		if entry.InterruptID != "" && !slices.Contains(ids, entry.InterruptID) {
			ids = append(ids, entry.InterruptID)
		}
	}
	return ids
}

// inputTexts reads the texts of one run_agent_input frame's messages: a string
// content as it is, a parts content by its text parts.
func inputTexts(frame []byte) []string {
	var f struct {
		Input struct {
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		} `json:"input"`
	}
	if json.Unmarshal(frame, &f) != nil {
		return nil
	}
	texts := make([]string, 0, len(f.Input.Messages))
	for _, message := range f.Input.Messages {
		texts = append(texts, contentText(message.Content))
	}
	return texts
}

func contentText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	var texts []string
	for _, part := range parts {
		if part.Type == string(agui.InputContentTypeText) {
			texts = append(texts, part.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// openInterrupts names the interrupts a suspended run waits on, nil when the
// run ended without them.
func openInterrupts(l workerLine) map[string]struct{} {
	if l.Outcome.Type != "interrupt" {
		return nil
	}
	var interrupts []workerInterrupt
	_ = json.Unmarshal(l.Outcome.Interrupts, &interrupts)
	ids := make(map[string]struct{}, len(interrupts))
	for _, interrupt := range interrupts {
		ids[interrupt.ID] = struct{}{}
	}
	return ids
}

// pump delivers each worker line to its targets until the worker exits. A run
// state change also broadcasts a thread_activity frame to every attached
// client. browser_command lines do not reach clients: they route through the
// relay to the extension connection, which answers with a browser_result the
// worker's Browser tools resolve.
func (r *Registry) pump(t *thread, w sessionsdomain.Worker) {
	for line := range w.Lines() {
		if r.browser != nil && isBrowserCommand(line) {
			go r.relayBrowserCommand(t, w, line)
			continue
		}
		targets, activity, replay := r.targets(t, line)
		for _, c := range targets {
			c.Deliver(line)
			if replay != nil {
				c.Deliver(replay)
			}
		}
		r.deliver(activity)
	}
	r.exited(t, w)
}

// deliver sends one frame to every attached client, followers included. A nil
// frame is skipped, and Deliver never blocks, so the lock is never held while
// delivering.
func (r *Registry) deliver(line []byte) {
	if line == nil {
		return
	}
	r.mu.Lock()
	clients := slices.Collect(maps.Keys(r.all))
	r.mu.Unlock()
	for _, c := range clients {
		c.Deliver(line)
	}
}

// activityFrame names the threads with an open run, sorted, so clients that
// follow nothing can still see what streams elsewhere. Called with the lock
// held.
func (r *Registry) activityFrame() []byte {
	threads := make([]threadRun, 0, len(r.threads))
	for key, t := range r.threads {
		if t.runID == "" {
			continue
		}
		threads = append(threads, threadRun{ProjectDir: key.ProjectDir, ConversationID: key.ConversationID})
	}
	slices.SortFunc(threads, func(a, b threadRun) int {
		if c := strings.Compare(a.ProjectDir, b.ProjectDir); c != 0 {
			return c
		}
		return strings.Compare(a.ConversationID, b.ConversationID)
	})
	data, _ := json.Marshal(map[string]any{"type": frameThreadActivity, "threads": threads})
	return data
}

// threadRun names one streaming thread on the wire.
type threadRun struct {
	ProjectDir     string `json:"project_dir"`
	ConversationID string `json:"conversation_id"`
}

// relayBrowserCommand sends one worker browser_command to the extension and
// writes the browser_result carrying the same id back to the worker's stdin, so
// the worker's Browser tools resolve without binding a port. A failed command
// is the thread's log record, since the relay itself never knows the thread.
func (r *Registry) relayBrowserCommand(t *thread, w sessionsdomain.Worker, command []byte) {
	result := r.browser(context.Background(), command)
	if failure := browserResultFailure(result); failure != "" {
		logger.Warn("a browser command failed for the thread", append(t.tags(), "error", failure)...)
	}
	if err := w.Send(result); err != nil {
		logger.Debug("sessions could not answer a browser_command", "error", err)
	}
	r.mu.Lock()
	if r.threads[t.key] == t {
		t.active = time.Now()
	}
	r.mu.Unlock()
}

// browserResultFailure extracts the error a failed browser_result carries,
// empty when the relay answered a result.
func browserResultFailure(result []byte) string {
	var res struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(result, &res)
	return res.Error
}

// isBrowserCommand reports whether a worker line is a browser_command frame,
// which routes to the extension instead of the thread's clients. The substring
// check spares the decode on every streamed line that cannot be one.
func isBrowserCommand(line []byte) bool {
	if !bytes.Contains(line, []byte(outboundBrowserCommand)) {
		return false
	}
	var msg struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(line, &msg) != nil {
		return false
	}
	return msg.Type == outboundBrowserCommand
}

// targets tracks the run and the pending approvals a worker line reveals and
// returns who gets it, plus a thread_activity frame to broadcast when the
// open-run state changed. A reply goes to the oldest client waiting for it, a
// failure before any run to everyone concerned, and the rest to all clients of
// the thread.
func (r *Registry) targets(t *thread, line []byte) ([]sessionsdomain.Client, []byte, []byte) {
	var l workerLine
	if err := json.Unmarshal(line, &l); err != nil {
		logger.Debug("sessions dropped an undecodable worker line", "error", err)
		return nil, nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	t.active = time.Now()
	key := l.Type
	var activity []byte
	switch l.Type {
	case agui.EventTypeRunStarted:
		t.runID = l.RunID
		t.interrupts, t.interruptsRaw, t.suspended = nil, nil, nil
		r.recordRun(t, false)
		activity = r.activityFrame()
	case agui.EventTypeRunFinished:
		t.runID = ""
		t.interrupts = openInterrupts(l)
		t.interruptsRaw, t.suspended = nil, nil
		if t.interrupts != nil {
			t.interruptsRaw, t.suspended = l.Outcome.Interrupts, slices.Clone(line)
		}
		r.recordRun(t, t.interrupts == nil)
		activity = r.activityFrame()
	case "STATE_SNAPSHOT":
		t.jobs = l.Snapshot.BackgroundTasks.Running
	case "STATE_DELTA":
		if jobs := runningJobs(l.Delta); jobs != nil {
			t.jobs = *jobs
		}
	case agui.EventTypeRunError:
		t.interrupts, t.interruptsRaw, t.suspended = nil, nil, nil
		if t.runID == "" {
			concerned := t.takeWaiters()
			maps.Copy(concerned, t.clients)
			return slices.Collect(maps.Keys(concerned)), nil, nil
		}
		t.runID = ""
		activity = r.activityFrame()
	case frameToolResult:
		delete(r.approvals, l.ID)
		key = replyKey(frameToolResult, l.ID)
	case frameScreenResult:
		key = replyKey(frameScreenResult, l.ID)
	case frameCompletionResult:
		key = replyKey(frameCompletionResult, l.ID)
	case agui.EventTypeCustom:
		if l.Name == "approval_request" {
			id := approvalToolCallID(l.Value)
			r.approvals[id] = t
			if requester := t.peek(replyKey(frameToolResult, id)); requester != nil {
				return []sessionsdomain.Client{requester}, nil, nil
			}
		}
	}
	if requester := t.pop(key); requester != nil {
		var replay []byte
		if key == agui.EventTypeMessagesSnapshot {
			replay = t.suspended
		}
		return []sessionsdomain.Client{requester}, activity, replay
	}
	return slices.Collect(maps.Keys(t.clients)), activity, nil
}

// recordRun notes for AgentsDone how the run of a thread stands. A worker the
// registry already let go drains a pending approval into one more run on its
// way out, which says nothing about the agent, so only an attached worker counts.
func (r *Registry) recordRun(t *thread, finished bool) {
	if t.worker != nil && r.threads[t.key] == t {
		r.finished[t.key] = finished
	}
}

// exited forgets a worker that is gone. A run it left open ends with
// RUN_ERROR, and clients still waiting on it get one too, so nobody hangs.
func (r *Registry) exited(t *thread, w sessionsdomain.Worker) {
	r.mu.Lock()
	if t.worker != w {
		r.mu.Unlock()
		return
	}
	t.worker = nil
	t.interrupts, t.interruptsRaw, t.suspended = nil, nil, nil
	r.lastActive = time.Now()
	for id, owner := range r.approvals {
		if owner == t {
			delete(r.approvals, id)
		}
	}
	concerned := t.takeWaiters()
	message := "the session worker exited before it answered"
	var activity []byte
	if t.runID != "" {
		maps.Copy(concerned, t.clients)
		message = "the session worker exited mid-run"
		activity = r.activityFrame()
	}
	line := runError(t.runID, message)
	t.runID = ""
	if len(t.clients) == 0 && r.threads[t.key] == t {
		delete(r.threads, t.key)
	}
	r.mu.Unlock()

	for c := range concerned {
		c.Deliver(line)
	}
	r.deliver(activity)
}

// reap stops the workers of threads nobody follows that are on the user's
// turn, with no open run, no pending reply and no background job, and sat
// idle for the registry's idle timeout. A run suspended on an open interrupt
// waits as long as an approval does, so a client that reattaches can still
// answer it.
func (r *Registry) reap(now time.Time) {
	r.mu.Lock()
	idle := map[sessionsdomain.ThreadKey]sessionsdomain.Worker{}
	for key, t := range r.threads {
		if len(t.clients) > 0 || t.runID != "" || len(t.waiting) > 0 || t.jobs > 0 || now.Sub(t.active) < r.idleFor(t) {
			continue
		}
		if t.worker != nil {
			idle[key] = t.worker
			r.draining[key] = struct{}{}
			t.worker = nil
		}
		delete(r.threads, key)
		r.lastActive = now
	}
	r.mu.Unlock()
	for key, w := range idle {
		go r.drain(key, w)
	}
}

// drain stops a reaped worker and lets its thread launch again once it exited.
func (r *Registry) drain(key sessionsdomain.ThreadKey, w sessionsdomain.Worker) {
	w.Stop()
	r.mu.Lock()
	delete(r.draining, key)
	r.mu.Unlock()
}

// idleFor is how long a thread nobody follows may sit before reap stops it.
func (r *Registry) idleFor(t *thread) time.Duration {
	if len(t.interrupts) > 0 {
		return max(r.idle, constants.ApprovalTimeout)
	}
	return r.idle
}

// stopThread stops the worker of the thread a stop_thread frame names, the way
// a client drops a deleted conversation. The worker's exit does the bookkeeping:
// an open run ends with RUN_ERROR for its followers and an unfollowed thread is
// forgotten. A thread with no worker is left alone.
func (r *Registry) stopThread(f clientFrame) {
	dir, err := projectDir(f.ProjectDir)
	if err != nil || f.ID == "" {
		return
	}
	r.mu.Lock()
	t := r.threads[sessionsdomain.ThreadKey{ProjectDir: dir, ConversationID: f.ID}]
	var w sessionsdomain.Worker
	if t != nil {
		w = t.worker
	}
	r.mu.Unlock()
	if w != nil {
		go w.Stop()
	}
}

// stopAll stops every worker in parallel and waits for them to exit. No
// worker launches afterwards.
func (r *Registry) stopAll() {
	r.mu.Lock()
	r.closed = true
	var workers []sessionsdomain.Worker
	for key, t := range r.threads {
		if t.worker != nil {
			workers = append(workers, t.worker)
			t.worker = nil
		}
		delete(r.threads, key)
	}
	r.mu.Unlock()

	var wg sync.WaitGroup
	for _, w := range workers {
		wg.Go(w.Stop)
	}
	wg.Wait()
}

func newThread(key sessionsdomain.ThreadKey, opts sessionsdomain.ThreadOptions) *thread {
	return &thread{
		key:     key,
		opts:    opts,
		clients: make(map[sessionsdomain.Client]struct{}),
		waiting: make(map[string][]sessionsdomain.Client),
		active:  time.Now(),
	}
}

// tags are the log tags carrying the thread's identity.
func (t *thread) tags() []any {
	return []any{"project_dir", t.key.ProjectDir, "conversation_id", t.key.ConversationID}
}

func (t *thread) wait(key string, c sessionsdomain.Client) {
	t.waiting[key] = append(t.waiting[key], c)
}

// unwait takes one wait of c out of the key's queue.
func (t *thread) unwait(key string, c sessionsdomain.Client) {
	queue := t.waiting[key]
	if i := slices.Index(queue, c); i >= 0 {
		queue = slices.Delete(queue, i, i+1)
	}
	if len(queue) == 0 {
		delete(t.waiting, key)
		return
	}
	t.waiting[key] = queue
}

func (t *thread) peek(key string) sessionsdomain.Client {
	if queue := t.waiting[key]; len(queue) > 0 {
		return queue[0]
	}
	return nil
}

func (t *thread) pop(key string) sessionsdomain.Client {
	queue := t.waiting[key]
	if len(queue) == 0 {
		return nil
	}
	if len(queue) == 1 {
		delete(t.waiting, key)
	} else {
		t.waiting[key] = queue[1:]
	}
	return queue[0]
}

// takeWaiters empties every reply queue and returns the clients that were
// waiting, each once.
func (t *thread) takeWaiters() map[sessionsdomain.Client]struct{} {
	waiters := make(map[sessionsdomain.Client]struct{})
	for _, queue := range t.waiting {
		for _, c := range queue {
			waiters[c] = struct{}{}
		}
	}
	clear(t.waiting)
	return waiters
}

func (t *thread) clientsExcept(c sessionsdomain.Client) []sessionsdomain.Client {
	others := make([]sessionsdomain.Client, 0, len(t.clients))
	for other := range t.clients {
		if other != c {
			others = append(others, other)
		}
	}
	return others
}

// replyKey names a reply queue. A tool_result, a completion_result and a
// screen_result are matched by their request id, every other reply by its type.
func replyKey(reply, id string) string {
	if reply == frameToolResult || reply == frameCompletionResult || reply == frameScreenResult {
		return reply + ":" + id
	}
	return reply
}

func projectDir(dir string) (string, error) {
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("project_dir must be an absolute path, got %q", dir)
	}
	return filepath.Clean(dir), nil
}

func approvalToolCallID(value json.RawMessage) string {
	var v struct {
		ToolCallID string `json:"tool_call_id"`
	}
	_ = json.Unmarshal(value, &v)
	return v.ToolCallID
}

// base64Size is the byte count a standard base64 string decodes to, without
// decoding it.
func base64Size(data string) int64 {
	return int64(base64.StdEncoding.DecodedLen(len(data)) - strings.Count(data, "="))
}

func downloadRefusal(f clientFrame, message string) []byte {
	data, _ := json.Marshal(map[string]string{"type": frameDownloadWritten, "id": f.ID, "name": f.Name, "error": message})
	return data
}

func runError(runID, message string) []byte {
	frame := map[string]string{"type": agui.EventTypeRunError, "message": message}
	if runID != "" {
		frame["runId"] = runID
	}
	data, _ := json.Marshal(frame)
	return data
}

func approvalResolved(toolCallID string) []byte {
	data, _ := json.Marshal(map[string]any{
		"type":  agui.EventTypeCustom,
		"name":  "approval_resolved",
		"value": map[string]string{"tool_call_id": toolCallID},
	})
	return data
}
