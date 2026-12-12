package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sessionsmocks "github.com/inference-gateway/cli/tests/mocks/sessions"
	storagemocks "github.com/inference-gateway/cli/tests/mocks/storage"

	constants "github.com/inference-gateway/cli/internal/platform/constants"
	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

// launcher records every worker the registry launches. Each fake worker's
// stdout is a channel the test writes lines into, and Stop closes it.
type launcher struct {
	mu       sync.Mutex
	keys     []sessionsdomain.ThreadKey
	opts     []sessionsdomain.ThreadOptions
	workers  []*sessionsmocks.FakeWorker
	lines    []chan []byte
	fail     error
	attempts int
}

func (l *launcher) launch(key sessionsdomain.ThreadKey, opts sessionsdomain.ThreadOptions) (sessionsdomain.Worker, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.attempts++
	if l.fail != nil {
		return nil, l.fail
	}
	lines := make(chan []byte, 16)
	w := &sessionsmocks.FakeWorker{}
	w.LinesReturns(lines)
	w.StopCalls(sync.OnceFunc(func() { close(lines) }))
	l.keys = append(l.keys, key)
	l.opts = append(l.opts, opts)
	l.workers = append(l.workers, w)
	l.lines = append(l.lines, lines)
	return w, nil
}

func (l *launcher) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.workers)
}

func (l *launcher) worker(i int) (*sessionsmocks.FakeWorker, chan []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.workers[i], l.lines[i]
}

func delivered(c *sessionsmocks.FakeClient) []string {
	out := make([]string, 0, c.DeliverCallCount())
	for i := range c.DeliverCallCount() {
		out = append(out, string(c.DeliverArgsForCall(i)))
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// receives waits until c got exactly want, in order.
func receives(t *testing.T, c *sessionsmocks.FakeClient, want ...string) {
	t.Helper()
	eventually(t, "client frames", func() bool { return c.DeliverCallCount() >= len(want) })
	time.Sleep(20 * time.Millisecond)
	got := delivered(c)
	if len(got) != len(want) {
		t.Fatalf("client got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("client got %q, want %q", got, want)
		}
	}
}

func handle(r *Registry, c sessionsdomain.Client, frame string) {
	r.Handle(c, []byte(frame))
}

func TestRegistryTwoClientsShareAThread(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a, b := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}

	resume := `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1","model":"m1","max_turns":5}`
	handle(r, a, resume)
	handle(r, b, resume)
	if l.count() != 1 {
		t.Fatalf("launched %d workers for one thread, want 1", l.count())
	}
	if l.keys[0] != (sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "conv-1"}) || l.opts[0].Model != "m1" || l.opts[0].MaxTurns != 5 {
		t.Fatalf("launched %+v with %+v", l.keys[0], l.opts[0])
	}
	worker, lines := l.worker(0)
	if worker.SendCallCount() != 2 || string(worker.SendArgsForCall(0)) != resume {
		t.Fatalf("worker got %d frames, want both resumes unchanged", worker.SendCallCount())
	}

	snapshotA := `{"type":"MESSAGES_SNAPSHOT","messages":[{"id":"1"}]}`
	snapshotB := `{"type":"MESSAGES_SNAPSHOT","messages":[{"id":"2"}]}`
	started := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	content := `{"type":"TEXT_MESSAGE_CONTENT","messageId":"m","delta":"hi"}`
	for _, line := range []string{snapshotA, snapshotB, started, content} {
		lines <- []byte(line)
	}
	receives(t, a, snapshotA, started, content)
	receives(t, b, snapshotB, started, content)
}

func TestRegistryApprovalFirstAnswerWins(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a, b := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	handle(r, b, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, lines := l.worker(0)

	request := `{"type":"CUSTOM","name":"approval_request","value":{"type":"approval_request","tool_name":"Write","tool_args":"{}","tool_call_id":"call-1"}}`
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	lines <- []byte(request)
	eventually(t, "both clients see the request", func() bool { return a.DeliverCallCount() == 2 && b.DeliverCallCount() == 2 })

	approve := `{"type":"approval_response","tool_call_id":"call-1","approved":true,"scope":"always"}`
	handle(r, a, approve)
	handle(r, b, `{"type":"approval_response","tool_call_id":"call-1","approved":false}`)

	if worker.SendCallCount() != 3 || string(worker.SendArgsForCall(2)) != approve {
		t.Fatalf("worker got %d frames, want the two resumes and only the first answer", worker.SendCallCount())
	}
	receives(t, b, `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`, request,
		`{"name":"approval_resolved","type":"CUSTOM","value":{"tool_call_id":"call-1"}}`)
	if a.DeliverCallCount() != 2 {
		t.Fatalf("the answering client got %q, want no approval_resolved", delivered(a))
	}
}

func TestRegistryWorkerCrashEndsOpenRun(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a := &sessionsmocks.FakeClient{}
	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)

	started := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	lines <- []byte(started)
	eventually(t, "RUN_STARTED", func() bool { return a.DeliverCallCount() == 1 })
	close(lines)
	receives(t, a, started, `{"message":"the session worker exited mid-run","runId":"run-1","type":"RUN_ERROR"}`)

	handle(r, a, `{"type":"interrupt"}`)
	if l.count() != 1 {
		t.Fatal("an interrupt must not relaunch a crashed worker")
	}
	handle(r, a, runInput(`{"messages":[{"id":"m","role":"user","content":"again"}]}`))
	if l.count() != 2 || l.keys[1].ConversationID != "conv-1" {
		t.Fatalf("the next run input must relaunch the thread's worker, launched %d", l.count())
	}
}

func TestRegistryForwardsANoteToTheClientsThread(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a := &sessionsmocks.FakeClient{}
	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	w, lines := l.worker(0)

	note := `{"type":"add_note","content":"pushed"}`
	handle(r, a, note)
	if got := string(w.SendArgsForCall(w.SendCallCount() - 1)); got != note {
		t.Errorf("the worker read %q, want the note unchanged", got)
	}

	started := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	lines <- []byte(started)
	eventually(t, "RUN_STARTED", func() bool { return a.DeliverCallCount() == 1 })
	close(lines)
	receives(t, a, started, `{"message":"the session worker exited mid-run","runId":"run-1","type":"RUN_ERROR"}`)

	handle(r, a, note)
	if l.count() != 1 {
		t.Fatal("a note must not relaunch a crashed worker")
	}
}

// runInput wraps one RunAgentInput body in the frame that carries it.
func runInput(input string) string {
	return `{"type":"run_agent_input","input":` + input + `}`
}

// TestRegistryResumeContract suspends a run on one interrupt and sends the
// thread's run inputs through the registry's resume policy: the first complete
// resume reaches the worker, a resume that misses an open interrupt is refused
// with RUN_ERROR, a later resume for the same interrupt is dropped, and new
// messages always forward.
func TestRegistryResumeContract(t *testing.T) {
	resolved := runInput(`{"resume":[{"interruptId":"call-1","status":"resolved"}]}`)
	cancelled := runInput(`{"resume":[{"interruptId":"call-1","status":"cancelled"}]}`)
	partial := runInput(`{"resume":[{"interruptId":"call-2","status":"resolved"}]}`)
	message := runInput(`{"messages":[{"id":"m","role":"user","content":"more"}]}`)
	tests := []struct {
		name        string
		frames      []string
		wantWorker  []string
		wantRefused int
	}{
		{"first resume wins", []string{resolved, cancelled}, []string{resolved}, 0},
		{"incomplete resume refused", []string{partial, resolved}, []string{resolved}, 1},
		{"messages forward regardless", []string{message, resolved, message}, []string{message, resolved, message}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &launcher{}
			r := NewRegistry(l.launch, time.Hour)
			a := &sessionsmocks.FakeClient{}
			handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
			worker, lines := l.worker(0)
			lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
			lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"interrupt","interrupts":[{"id":"call-1","reason":"tool_call"}]}}`)
			eventually(t, "the suspended run", func() bool { return a.DeliverCallCount() == 2 })

			for _, frame := range tt.frames {
				handle(r, a, frame)
			}

			got := make([]string, 0, worker.SendCallCount())
			for i := 1; i < worker.SendCallCount(); i++ {
				got = append(got, string(worker.SendArgsForCall(i)))
			}
			if !slices.Equal(got, tt.wantWorker) {
				t.Fatalf("worker got %q, want %q", got, tt.wantWorker)
			}
			refused := 0
			for _, frame := range delivered(a)[2:] {
				if strings.Contains(frame, "RUN_ERROR") && strings.Contains(frame, "missing call-1") {
					refused++
				}
			}
			if refused != tt.wantRefused {
				t.Fatalf("client got %d refusals, want %d: %q", refused, tt.wantRefused, delivered(a))
			}
		})
	}
}

func TestRegistryPanelRequestsAnswerTheRequester(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"new_session","project_dir":"/proj"}`)
	_, lines := l.worker(0)

	handle(r, requester, `{"type":"list_conversations","project_dir":"/proj"}`)
	handle(r, requester, `{"type":"list_shortcuts","project_dir":"/proj"}`)
	handle(r, requester, `{"type":"list_issues","project_dir":"/proj"}`)
	handle(r, requester, `{"type":"list_files","project_dir":"/proj"}`)
	handle(r, requester, `{"type":"list_artifacts","project_dir":"/proj","id":"c-1"}`)
	handle(r, requester, `{"type":"read_artifact","project_dir":"/proj","id":"c-1","name":"shot.png"}`)
	handle(r, requester, `{"type":"write_download","project_dir":"/proj","id":"c-1","name":"report.pdf","data":"cGRm"}`)
	handle(r, requester, `{"type":"list_tasks","project_dir":"/proj","id":"c-1"}`)
	handle(r, requester, `{"type":"cancel_task","project_dir":"/proj","id":"c-1","task_id":"shell-1"}`)
	handle(r, requester, `{"type":"tool_request","project_dir":"/proj","id":"req-1","tool_name":"Bash","tool_args":"{}"}`)
	if l.count() != 1 {
		t.Fatalf("panel requests must reuse the live worker in their project dir, launched %d", l.count())
	}

	conversations := `{"type":"conversations","conversations":[]}`
	issues := `{"type":"issues","issues":[{"number":57,"title":"Fix the flaky test","state":"OPEN"}]}`
	shortcuts := `{"type":"shortcuts","shortcuts":[{"name":"clear","description":"Clear the conversation","usage":"/clear","kind":"command"}]}`
	files := `{"type":"files","files":["main.go"]}`
	artifacts := `{"type":"artifacts","id":"c-1","artifacts":[]}`
	artifact := `{"type":"artifact","id":"c-1","name":"shot.png","data":"cG5n"}`
	written := `{"type":"download_written","id":"c-1","name":"report.pdf","path":"/home/agent/.infer/artifacts/downloads/report.pdf","size":3}`
	tasks := `{"type":"tasks","tasks":[]}`
	cancelled := `{"type":"task_cancelled","task_id":"shell-1"}`
	approval := `{"type":"CUSTOM","name":"approval_request","value":{"tool_call_id":"req-1"}}`
	result := `{"type":"tool_result","id":"req-1","success":true,"output":"","error":""}`
	for _, line := range []string{conversations, shortcuts, issues, files, artifacts, artifact, written, tasks, cancelled, approval, result} {
		lines <- []byte(line)
	}
	receives(t, requester, conversations, shortcuts, issues, files, artifacts, artifact, written, tasks, cancelled, approval, result)
	if follower.DeliverCallCount() != 0 {
		t.Fatalf("the thread's follower got another client's replies: %q", delivered(follower))
	}
}

func TestRegistryCompletionResultsReachTheirOwnRequester(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower, a, b := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"new_session","project_dir":"/proj"}`)
	_, lines := l.worker(0)

	handle(r, a, `{"type":"completion_request","project_dir":"/proj","id":"c-1","prompt":"one"}`)
	handle(r, b, `{"type":"completion_request","project_dir":"/proj","id":"c-2","prompt":"two"}`)
	second := `{"type":"completion_result","id":"c-2","content":"two","error":""}`
	first := `{"type":"completion_result","id":"c-1","content":"one","error":""}`
	lines <- []byte(second)
	lines <- []byte(first)

	receives(t, a, first)
	receives(t, b, second)
	if follower.DeliverCallCount() != 0 {
		t.Fatalf("the thread's follower got another client's completions: %q", delivered(follower))
	}
}

func TestRegistryARequestTheWorkerDidNotTakeWaitsForNoReply(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	handle(r, &sessionsmocks.FakeClient{}, `{"type":"resume_conversation","project_dir":"/proj","id":"c-1"}`)
	w, lines := l.worker(0)
	poll := `{"type":"read_frame","project_dir":"/proj","id":"c-1"}`
	dropped, next := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}

	w.SendReturns(errors.New("gone"))
	handle(r, dropped, poll)
	receives(t, dropped, string(runError("", "the session worker did not take the frame: gone")))
	w.SendReturns(nil)
	handle(r, next, poll)
	frame := `{"type":"frame","id":"c-1","frame":{"data":"anBlZw==","format":"jpeg"}}`
	lines <- []byte(frame)

	receives(t, next, frame)
	if dropped.DeliverCallCount() != 1 {
		t.Fatalf("a request the worker did not take must get no later reply, got %q", delivered(dropped))
	}
}

func TestRegistryPanelRequestLaunchesInProjectDir(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a := &sessionsmocks.FakeClient{}

	handle(r, a, `{"type":"list_skills","project_dir":"/other/../proj"}`)
	if l.count() != 1 || l.keys[0].ProjectDir != "/proj" || l.keys[0].ConversationID == "" {
		t.Fatalf("expected one worker launched in /proj, got %+v", l.keys)
	}

	_, lines := l.worker(0)
	failed := `{"type":"RUN_ERROR","message":"inference gateway not available"}`
	lines <- []byte(failed)
	receives(t, a, failed)
}

func TestRegistryRejectsBadFrames(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a := &sessionsmocks.FakeClient{}

	handle(r, a, `{"type":"new_session","project_dir":"relative/dir"}`)
	handle(r, a, runInput(`{"messages":[{"id":"m","role":"user","content":"no thread yet"}]}`))
	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj"}`)
	if l.count() != 0 {
		t.Fatalf("bad frames launched %d workers", l.count())
	}
	got := delivered(a)
	if len(got) != 3 || !strings.Contains(got[0], "absolute path") || !strings.Contains(got[1], "open a thread") || !strings.Contains(got[2], "conversation id") {
		t.Fatalf("expected three RUN_ERRORs explaining the rejection, got %q", got)
	}
}

func TestRegistryLaunchFailureReachesTheClient(t *testing.T) {
	l := &launcher{fail: errors.New("no such binary")}
	r := NewRegistry(l.launch, time.Hour)
	a := &sessionsmocks.FakeClient{}

	handle(r, a, `{"type":"new_session","project_dir":"/proj"}`)
	if got := delivered(a); len(got) != 1 || !strings.Contains(got[0], "no such binary") || !strings.Contains(got[0], "RUN_ERROR") {
		t.Fatalf("expected a RUN_ERROR naming the launch failure, got %q", got)
	}

	handle(r, a, runInput(`{"threadId":"t1","runId":"r1","messages":[]}`))
	if got := delivered(a); len(got) != 2 || !strings.Contains(got[1], "no such binary") {
		t.Fatalf("expected the cached launch failure on the next frame, got %q", got)
	}
	if l.attempts != 1 {
		t.Fatalf("expected one launch attempt, got %d", l.attempts)
	}
}

func TestRegistryResolvesANewThreadsAgentBeforeLaunch(t *testing.T) {
	resolve := func(dir string, opts sessionsdomain.ThreadOptions) (sessionsdomain.ThreadOptions, error) {
		if opts.Agent != "reviewer" {
			return sessionsdomain.ThreadOptions{}, errors.New(`unknown agent "ghost"; available agents: reviewer`)
		}
		opts.Model, opts.SystemPrompt = "provider/agent", "body from "+dir
		return opts, nil
	}
	tests := []struct {
		name      string
		frame     string
		wantOpts  sessionsdomain.ThreadOptions
		wantError string
	}{
		{
			name:     "no agent launches with the options as sent",
			frame:    `{"type":"resume_conversation","project_dir":"/proj","id":"c-1","model":"provider/own"}`,
			wantOpts: sessionsdomain.ThreadOptions{Model: "provider/own"},
		},
		{
			name:  "a known agent launches with what it resolved to",
			frame: `{"type":"resume_conversation","project_dir":"/proj","id":"c-1","agent":"reviewer","model":"provider/own","custom_instructions":"siblings"}`,
			wantOpts: sessionsdomain.ThreadOptions{
				Agent: "reviewer", Model: "provider/agent", SystemPrompt: "body from /proj", CustomInstructions: "siblings",
			},
		},
		{
			name:      "an unknown agent fails the open with a RUN_ERROR naming the available agents",
			frame:     `{"type":"resume_conversation","project_dir":"/proj","id":"c-1","agent":"ghost"}`,
			wantError: `available agents: reviewer`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &launcher{}
			r := NewRegistry(l.launch, time.Hour)
			r.ResolveAgents(resolve)
			c := &sessionsmocks.FakeClient{}

			handle(r, c, tt.frame)

			key := sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "c-1"}
			if tt.wantError != "" {
				if got := delivered(c); len(got) != 1 || !strings.Contains(got[0], "RUN_ERROR") || !strings.Contains(got[0], tt.wantError) {
					t.Fatalf("client got %q, want one RUN_ERROR containing %q", got, tt.wantError)
				}
				if l.attempts != 0 || !reflect.DeepEqual(r.Options(key), sessionsdomain.ThreadOptions{}) {
					t.Fatalf("an unknown agent launched %d workers or left a thread behind", l.attempts)
				}
				return
			}
			if l.count() != 1 || !reflect.DeepEqual(l.opts[0], tt.wantOpts) {
				t.Fatalf("launched %d workers with %+v, want one with %+v", l.count(), l.opts, tt.wantOpts)
			}
			if got := r.Options(key); !reflect.DeepEqual(got, tt.wantOpts) {
				t.Fatalf("a teleport would open the thread with %+v, want %+v", got, tt.wantOpts)
			}
		})
	}
}

func TestRegistryReapsIdleWorkers(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, 20*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()

	followed, left := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, followed, `{"type":"new_session","project_dir":"/a"}`)
	handle(r, left, `{"type":"new_session","project_dir":"/b"}`)
	kept, _ := l.worker(0)
	reaped, lines := l.worker(1)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	eventually(t, "the snapshot reply", func() bool { return left.DeliverCallCount() == 1 })
	r.Detach(left)

	eventually(t, "the idle worker to stop", func() bool { return reaped.StopCallCount() == 1 })
	time.Sleep(60 * time.Millisecond)
	if kept.StopCallCount() != 0 {
		t.Fatal("a followed thread's worker was reaped")
	}

	cancel()
	<-done
	if kept.StopCallCount() != 1 {
		t.Fatal("shutdown must stop every worker")
	}
	handle(r, followed, runInput(`{"messages":[{"id":"m","role":"user","content":"after shutdown"}]}`))
	if l.count() != 2 {
		t.Fatal("no worker may launch after shutdown")
	}
}

const (
	suspendedSnapshot = `{"type":"MESSAGES_SNAPSHOT","messages":[]}`
	suspendedStart    = `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	suspendedRun      = `{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"interrupt","interrupts":[{"id":"call-1","reason":"tool_call","toolCallId":"call-1"}]}}`
)

// suspendThread follows conv-1 with c and has its worker suspend the run on
// one approval interrupt.
func suspendThread(t *testing.T, r *Registry, l *launcher, c *sessionsmocks.FakeClient) (*sessionsmocks.FakeWorker, chan []byte) {
	t.Helper()
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, lines := l.worker(0)
	for _, line := range []string{suspendedSnapshot, suspendedStart, suspendedRun} {
		lines <- []byte(line)
	}
	receives(t, c, suspendedSnapshot, suspendedStart, suspendedRun)
	return worker, lines
}

func TestRegistryReplaysASuspendedRunToANewFollower(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	first := &sessionsmocks.FakeClient{}
	_, lines := suspendThread(t, r, l, first)

	second := &sessionsmocks.FakeClient{}
	handle(r, second, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	lines <- []byte(suspendedSnapshot)
	receives(t, second, suspendedSnapshot, suspendedRun)
	receives(t, first, suspendedSnapshot, suspendedStart, suspendedRun)

	continued := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-2"}`
	lines <- []byte(continued)
	receives(t, second, suspendedSnapshot, suspendedRun, continued)
	third := &sessionsmocks.FakeClient{}
	handle(r, third, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	lines <- []byte(suspendedSnapshot)
	receives(t, third, suspendedSnapshot)
}

func TestRegistryKeepsASuspendedWorkerForTheApprovalTimeout(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Minute)
	c := &sessionsmocks.FakeClient{}
	worker, _ := suspendThread(t, r, l, c)
	r.Detach(c)

	r.reap(time.Now().Add(2 * time.Minute))
	time.Sleep(20 * time.Millisecond)
	if worker.StopCallCount() != 0 {
		t.Fatal("a worker waiting on an open approval was reaped at the idle timeout")
	}
	r.reap(time.Now().Add(constants.ApprovalTimeout + time.Minute))
	eventually(t, "the suspended worker to stop after the approval timeout", func() bool { return worker.StopCallCount() == 1 })
}

// TestRegistryStopsAThreadOnRequest deletes a conversation the way the desktop
// does: the client stops following and sends stop_thread, and the worker stops
// at once instead of waiting out the idle timeout.
func TestRegistryStopsAThreadOnRequest(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/a","id":"conv-1"}`)
	worker, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	eventually(t, "the snapshot reply", func() bool { return c.DeliverCallCount() == 1 })
	r.Detach(c)

	handle(r, c, `{"type":"stop_thread","project_dir":"/other","id":"conv-1"}`)
	handle(r, c, `{"type":"stop_thread","project_dir":"relative","id":"conv-1"}`)
	time.Sleep(20 * time.Millisecond)
	if worker.StopCallCount() != 0 {
		t.Fatal("a stop_thread for another key must not stop the worker")
	}

	handle(r, c, `{"type":"stop_thread","project_dir":"/a","id":"conv-1"}`)
	eventually(t, "the worker to stop", func() bool { return worker.StopCallCount() == 1 })
}

// TestRegistryKeepsWorkersWithBackgroundJobs leaves a thread whose worker
// reported a running background job: the reaper waits until the worker's
// backgroundTasks state says the job is done.
func TestRegistryKeepsWorkersWithBackgroundJobs(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, 20*time.Millisecond)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	defer func() {
		cancel()
		<-done
	}()

	left := &sessionsmocks.FakeClient{}
	handle(r, left, `{"type":"new_session","project_dir":"/a"}`)
	worker, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	eventually(t, "the snapshot reply", func() bool { return left.DeliverCallCount() == 1 })
	lines <- []byte(`{"type":"STATE_DELTA","delta":[{"op":"add","path":"/backgroundTasks","value":{"running":1,"jobs":[]}}]}`)
	eventually(t, "the state delta", func() bool { return left.DeliverCallCount() == 2 })
	r.Detach(left)

	time.Sleep(60 * time.Millisecond)
	if worker.StopCallCount() != 0 {
		t.Fatal("a worker with a running background job was reaped")
	}

	lines <- []byte(`{"type":"STATE_DELTA","delta":[{"op":"add","path":"/backgroundTasks","value":{"running":0,"jobs":[]}}]}`)
	eventually(t, "the idle worker to stop", func() bool { return worker.StopCallCount() == 1 })
}

// TestRegistryRoutesWorkerBrowserCommands sends browser_command lines from two
// workers: each routes through the relay and the browser_result carrying the
// command's id goes back to the worker that asked, while the thread's clients
// never see the browser frames.
func TestRegistryRoutesWorkerBrowserCommands(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	var mu sync.Mutex
	var relayed []string
	r.RouteBrowser(func(ctx context.Context, frame []byte) []byte {
		mu.Lock()
		relayed = append(relayed, string(frame))
		mu.Unlock()
		var cmd struct {
			ID     string `json:"id"`
			Action string `json:"action"`
		}
		_ = json.Unmarshal(frame, &cmd)
		if cmd.Action == "fail" {
			return []byte(`{"type":"browser_result","id":"` + cmd.ID + `","error":"no browser extension connected on port 52789"}`)
		}
		return []byte(`{"type":"browser_result","id":"` + cmd.ID + `","title":"Example Domain"}`)
	})

	a, b := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, a, `{"type":"resume_conversation","project_dir":"/a","id":"conv-a"}`)
	handle(r, b, `{"type":"resume_conversation","project_dir":"/b","id":"conv-b"}`)
	workerA, linesA := l.worker(0)
	workerB, linesB := l.worker(1)

	linesA <- []byte(`{"type":"browser_command","id":"cmd-a","action":"navigate","url":"https://a.example","timeout_ms":123}`)
	linesB <- []byte(`{"type":"browser_command","id":"cmd-b","action":"fail","timeout_ms":123}`)

	eventually(t, "both commands relayed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(relayed) == 2
	})
	eventually(t, "both workers answered", func() bool {
		return workerA.SendCallCount() == 2 && workerB.SendCallCount() == 2
	})
	if got := string(workerA.SendArgsForCall(1)); got != `{"type":"browser_result","id":"cmd-a","title":"Example Domain"}` {
		t.Fatalf("worker A answered with %q, want its own browser_result by id", got)
	}
	if got := string(workerB.SendArgsForCall(1)); !strings.Contains(got, `"id":"cmd-b"`) || !strings.Contains(got, "no browser extension connected") {
		t.Fatalf("worker B answered with %q, want the command's id and the no-extension wording", got)
	}
	if got := delivered(a); strings.Contains(strings.Join(got, "\n"), "browser_command") {
		t.Fatalf("worker A's clients received the browser frames: %q", got)
	}
}

// TestRegistryBroadcastsThreadActivity mirrors streaming to a client that
// follows nothing: the attach answers with what streams right now, every
// attached client gets a thread_activity frame naming the threads with an open
// run, and a detached one stops receiving it.
func TestRegistryBroadcastsThreadActivity(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a, watcher := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	r.Attach(watcher)
	if got := delivered(watcher); len(got) != 1 || got[0] != `{"threads":[],"type":"thread_activity"}` {
		t.Fatalf("watcher got %q on attach, want an empty activity snapshot", got)
	}

	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)

	started := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	lines <- []byte(started)
	eventually(t, "the watcher to learn of the open run", func() bool {
		return watcher.DeliverCallCount() >= 2
	})
	time.Sleep(20 * time.Millisecond)
	got := delivered(watcher)
	if len(got) != 2 || !strings.Contains(got[1], `"type":"thread_activity"`) || !strings.Contains(got[1], `"conversation_id":"conv-1"`) {
		t.Fatalf("watcher got %q, want a thread_activity naming conv-1", got)
	}

	lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"success"}}`)
	eventually(t, "the watcher to learn the run ended", func() bool {
		return watcher.DeliverCallCount() >= 3
	})
	time.Sleep(20 * time.Millisecond)
	if got := delivered(watcher); len(got) != 3 || got[2] != `{"threads":[],"type":"thread_activity"}` {
		t.Fatalf("watcher got %q, want the run end with an empty thread list", got)
	}

	r.Detach(watcher)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-2"}`)
	time.Sleep(20 * time.Millisecond)
	if n := watcher.DeliverCallCount(); n != 3 {
		t.Fatalf("a detached watcher got %d frames, want 3", n)
	}
	if joined := strings.Join(delivered(a), "\n"); !strings.Contains(joined, started) {
		t.Fatalf("the follower got %q, want its own run events untouched", joined)
	}
}

func TestRegistryPanelRequestsPreferTheSessionsOwnThread(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	first, second, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, first, `{"type":"new_session","project_dir":"/proj"}`)
	handle(r, second, `{"type":"resume_conversation","project_dir":"/proj","id":"c-2"}`)
	_, lines := l.worker(1)

	handle(r, requester, `{"type":"read_frame","project_dir":"/proj","id":"c-2"}`)
	if l.count() != 2 {
		t.Fatalf("a request naming a live session must run on its thread, launched %d", l.count())
	}
	frame := `{"type":"frame","id":"c-2","frame":{"data":"anBlZw==","format":"jpeg"}}`
	lines <- []byte(frame)
	receives(t, requester, frame)
	if second.DeliverCallCount() != 0 || first.DeliverCallCount() != 0 {
		t.Fatalf("the frame must reach the requester only, followers got %q and %q", delivered(first), delivered(second))
	}
}

func TestRegistryRewindsOnlyTheSessionItNames(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"resume_conversation","project_dir":"/proj","id":"c-1"}`)

	handle(r, requester, `{"type":"rewind_conversation","project_dir":"/proj","id":"c-2","content":"hi"}`)
	receives(t, requester, `{"message":"session c-2 is not open in /proj","type":"RUN_ERROR"}`)
	if l.count() != 1 {
		t.Fatalf("a rewind of a session that is not open must not reach another one, launched %d", l.count())
	}

	_, lines := l.worker(0)
	owner := &sessionsmocks.FakeClient{}
	handle(r, owner, `{"type":"rewind_conversation","project_dir":"/proj","id":"c-1","content":"hi"}`)
	rewound := `{"type":"conversation_rewound","id":"c-1","messages":[]}`
	lines <- []byte(rewound)
	receives(t, owner, rewound)
	if follower.DeliverCallCount() != 0 {
		t.Fatalf("the answer must reach the requester only, the follower got %q", delivered(follower))
	}
}

func TestRegistryReadFrameRunsOnlyOnTheSessionItNames(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"resume_conversation","project_dir":"/proj","id":"c-1"}`)

	handle(r, requester, `{"type":"read_frame","project_dir":"/proj","id":"c-2"}`)
	receives(t, requester, `{"message":"session c-2 is not open in /proj","type":"RUN_ERROR"}`)
	if l.count() != 1 {
		t.Fatalf("a frame for a session that is not open must not borrow or launch a worker, launched %d", l.count())
	}

	w, _ := l.worker(0)
	w.Stop()
	key := sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "c-1"}
	eventually(t, "the worker exit", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.threads[key].worker == nil
	})
	handle(r, requester, `{"type":"read_frame","project_dir":"/proj","id":"c-1"}`)
	if l.count() != 2 || l.keys[1] != key {
		t.Fatalf("a frame for an open session must relaunch its own worker, launched %v", l.keys)
	}
}

func TestRegistryLaunchesNoSecondWorkerWhileAReapedOneDrains(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Minute)
	c := &sessionsmocks.FakeClient{}
	resume := `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`
	handle(r, c, resume)
	worker, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	eventually(t, "the snapshot", func() bool { return c.DeliverCallCount() >= 1 })
	exit := make(chan struct{})
	worker.StopCalls(func() {
		<-exit
		close(lines)
	})
	r.Detach(c)
	r.reap(time.Now().Add(2 * time.Minute))
	eventually(t, "the reaped worker to be stopped", func() bool { return worker.StopCallCount() == 1 })

	handle(r, c, resume)
	if l.count() != 1 {
		t.Fatalf("launched %d workers while the first still drains, want 1", l.count())
	}
	eventually(t, "the refusal", func() bool {
		got := delivered(c)
		return got[len(got)-1] == string(runError("", errDraining.Error()))
	})

	close(exit)
	eventually(t, "the thread to launch again once the worker exited", func() bool {
		handle(r, c, resume)
		return l.count() == 2
	})
}

func TestRegistryRefusesAnOversizedDownloadBeforeRelaying(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	r.LimitDownloads(4)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"write_download","project_dir":"/proj","id":"c-1","name":"big.bin","data":"AAAAAAAA"}`)
	if l.count() != 0 {
		t.Fatalf("an oversized download must not reach a worker, launched %d", l.count())
	}
	got := delivered(c)
	if len(got) != 1 || !strings.Contains(got[0], `"type":"download_written"`) || !strings.Contains(got[0], "6B") || !strings.Contains(got[0], "daemon.max_download_mb") {
		t.Fatalf("the refusal must name the size and the cap, got %q", got)
	}

	handle(r, c, `{"type":"write_download","project_dir":"/proj","id":"c-1","name":"ok.bin","data":"AAAA"}`)
	if l.count() != 1 {
		t.Fatalf("a download under the cap must reach a worker, launched %d", l.count())
	}
}

func TestRegistryPanelRequestsRelaunchTheNamedSessionsWorker(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"new_session","project_dir":"/proj"}`)
	handle(r, follower, `{"type":"new_session","project_dir":"/proj"}`)
	id := l.keys[0].ConversationID
	r.mu.Lock()
	r.threads[l.keys[0]].worker = nil
	r.mu.Unlock()

	handle(r, requester, `{"type":"list_artifacts","project_dir":"/proj","id":"`+id+`"}`)
	if l.count() != 3 || l.keys[2] != l.keys[0] {
		t.Fatalf("a request naming a known session must relaunch that session's worker, not borrow another, launched %d: %v", l.count(), l.keys)
	}
	if relaunched, _ := l.worker(2); relaunched.SendCallCount() != 1 {
		t.Fatalf("the relaunched worker must take the frame, got %d sends", relaunched.SendCallCount())
	}
}

// inputHistory is an input history store that keeps entries in memory, by
// project dir.
func inputHistory() (*storagemocks.FakeShellHistoryStorage, func(project string) []string) {
	var mu sync.Mutex
	kept := map[string][]string{}
	store := &storagemocks.FakeShellHistoryStorage{}
	store.AppendHistoryCalls(func(_ context.Context, project, command string) error {
		mu.Lock()
		defer mu.Unlock()
		kept[project] = append(kept[project], command)
		return nil
	})
	store.LoadHistoryCalls(func(_ context.Context, project string, _ int) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, kept[project]...), nil
	})
	return store, func(project string) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string{}, kept[project]...)
	}
}

func TestRegistryKeepsTheInputHistoryByProjectDir(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	store, kept := inputHistory()
	r.KeepHistory(store)
	person, requester := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, person, `{"type":"new_session","project_dir":"/proj"}`)
	handle(r, person, `{"type":"run_agent_input","input":{"threadId":"t","runId":"r1","messages":[{"role":"user","content":"first"},{"role":"user","content":[{"type":"text","text":"second"},{"type":"image","data":"aW1n"}]}]}}`)
	if got := kept("/proj"); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("recorded %q, want the two typed texts", got)
	}

	handle(r, requester, `{"type":"list_history","project_dir":"/proj","id":"q-1"}`)
	handle(r, requester, `{"type":"list_history","project_dir":"/nowhere"}`)
	handle(r, requester, `{"type":"list_history"}`)
	receives(t, requester,
		`{"type":"history","id":"q-1","history":["first","second"]}`,
		`{"type":"history","history":[]}`,
		`{"message":"open a thread with new_session or resume_conversation first","type":"RUN_ERROR"}`)
	if l.count() != 1 {
		t.Fatalf("list_history must launch no worker, launched %d", l.count())
	}
	if person.DeliverCallCount() != 0 {
		t.Fatalf("the thread's follower got the requester's reply: %q", delivered(person))
	}
}

func TestRegistryRecordsNoHistoryForWhatAgentsAndRoomsCompose(t *testing.T) {
	for name, open := range map[string]string{
		"a parent agent's spawn": `{"type":"new_session","project_dir":"/proj","subagent":{"parent":"p","depth":1}}`,
		"an agent's message":     `{"type":"new_session","project_dir":"/proj","origin":{"sent_by":"s-1"}}`,
		"a room's turn":          `{"type":"new_session","project_dir":"/proj","origin":{"invoked_by":"room"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			l := &launcher{}
			r := NewRegistry(l.launch, time.Hour)
			store, kept := inputHistory()
			r.KeepHistory(store)
			c := &sessionsmocks.FakeClient{}
			handle(r, c, open)
			handle(r, c, `{"type":"run_agent_input","input":{"threadId":"t","runId":"r1","messages":[{"role":"user","content":"composed"}]}}`)
			if got := kept("/proj"); len(got) != 0 {
				t.Fatalf("recorded %q, want nothing", got)
			}
		})
	}
}
