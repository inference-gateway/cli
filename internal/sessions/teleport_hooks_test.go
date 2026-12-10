package sessions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	sessionsmocks "github.com/inference-gateway/cli/tests/mocks/sessions"

	sessionsdomain "github.com/inference-gateway/cli/internal/sessions/domain"
)

var hooksKey = sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "conv-1"}

func TestQuiesceInterruptsTheOpenRunAndStopsTheWorker(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	receives(t, c, `{"type":"MESSAGES_SNAPSHOT","messages":[]}`, `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)

	worker.SendCalls(func(frame []byte) error {
		if strings.Contains(string(frame), `"interrupt"`) {
			lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"interrupt","interrupts":[{"id":"int-1","reason":"tool_call","toolCallId":"call-1"}]}}`)
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	interrupts, err := r.Quiesce(ctx, hooksKey)
	if err != nil {
		t.Fatalf("Quiesce: %v", err)
	}
	var parsed []map[string]any
	if json.Unmarshal(interrupts, &parsed) != nil || len(parsed) != 1 || parsed[0]["toolCallId"] != "call-1" {
		t.Fatalf("interrupts = %s", interrupts)
	}
	if worker.StopCallCount() != 1 {
		t.Fatalf("worker Stop called %d times, want 1", worker.StopCallCount())
	}
	r.mu.Lock()
	thread := r.threads[hooksKey]
	r.mu.Unlock()
	if thread == nil || thread.worker != nil || len(thread.clients) != 1 {
		t.Fatalf("after Quiesce the thread must stay with its client and no worker: %+v", thread)
	}

	r.Settle(hooksKey)
	handle(r, c, `{"type":"run_agent_input","input":{"threadId":"conv-1","messages":[{"id":"m","role":"user","content":"again"}]}}`)
	if l.count() != 2 {
		t.Fatalf("a frame after Settle launched %d workers in total, want a relaunch", l.count())
	}
}

func TestAThreadAtRestLaunchesNoWorkerUntilItSettles(t *testing.T) {
	frames := map[string]string{
		"a screen poll naming the session": `{"type":"read_frame","project_dir":"/proj","id":"conv-1"}`,
		"the follower's next message":      `{"type":"run_agent_input","input":{"threadId":"conv-1","messages":[{"id":"m","role":"user","content":"again"}]}}`,
	}
	for name, frame := range frames {
		t.Run(name, func(t *testing.T) {
			l := &launcher{}
			r := NewRegistry(l.launch, time.Hour)
			follower := &sessionsmocks.FakeClient{}
			handle(r, follower, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
			if _, err := r.Quiesce(t.Context(), hooksKey); err != nil {
				t.Fatalf("Quiesce: %v", err)
			}

			sender := follower
			if strings.Contains(frame, "read_frame") {
				sender = &sessionsmocks.FakeClient{}
			}
			handle(r, sender, frame)
			if l.count() != 1 {
				t.Fatalf("a frame for a thread at rest launched a worker: %d launches, want 1", l.count())
			}
			refusal := string(runError("", errAtRest.Error()))
			eventually(t, "the refusal to reach the sender", func() bool { return slices.Contains(delivered(sender), refusal) })

			r.Settle(hooksKey)
			handle(r, sender, frame)
			if l.count() != 2 {
				t.Fatalf("a frame after Settle launched %d workers in total, want 2", l.count())
			}
		})
	}
}

func TestAThreadAtRestRefusesFramesBeforeItsWorkerExits(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	follower := &sessionsmocks.FakeClient{}
	handle(r, follower, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, _ := l.worker(0)
	worker.StopCalls(func() {})

	ctx, cancel := context.WithCancel(t.Context())
	quiesced := make(chan error, 1)
	go func() { _, err := r.Quiesce(ctx, hooksKey); quiesced <- err }()
	eventually(t, "Quiesce to stop the worker", func() bool { return worker.StopCallCount() == 1 })

	sent := worker.SendCallCount()
	poller := &sessionsmocks.FakeClient{}
	handle(r, poller, `{"type":"read_frame","project_dir":"/proj","id":"conv-1"}`)
	receives(t, poller, string(runError("", errAtRest.Error())))
	if worker.SendCallCount() != sent {
		t.Fatal("the poll reached the worker being stopped")
	}

	cancel()
	if err := <-quiesced; !errors.Is(err, context.Canceled) {
		t.Fatalf("Quiesce = %v, want the cancelled wait for the worker", err)
	}
}

func TestAScreenPollRefusedAtRestLeavesTheNextFrameToItsRequester(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	handle(r, &sessionsmocks.FakeClient{}, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	if _, err := r.Quiesce(t.Context(), hooksKey); err != nil {
		t.Fatalf("Quiesce: %v", err)
	}
	refused, next := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	poll := `{"type":"read_frame","project_dir":"/proj","id":"conv-1"}`
	handle(r, refused, poll)
	receives(t, refused, string(runError("", errAtRest.Error())))

	r.Settle(hooksKey)
	handle(r, next, poll)
	_, lines := l.worker(1)
	frame := `{"type":"frame","id":"conv-1","frame":{"data":"anBlZw==","format":"jpeg"}}`
	lines <- []byte(frame)
	receives(t, next, frame)
	if refused.DeliverCallCount() != 1 {
		t.Fatalf("the refused poll must get no later frame, got %q", delivered(refused))
	}
}

func TestQuiesceWithoutARunStopsTheWorkerAtRest(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	handle(r, &sessionsmocks.FakeClient{}, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, _ := l.worker(0)

	interrupts, err := r.Quiesce(t.Context(), hooksKey)
	if err != nil || interrupts != nil {
		t.Fatalf("Quiesce = %s, %v", interrupts, err)
	}
	if worker.StopCallCount() != 1 || worker.SendCallCount() != 1 {
		t.Fatalf("an idle worker is stopped without an interrupt: stops %d, sends %d", worker.StopCallCount(), worker.SendCallCount())
	}
	if _, err := r.Quiesce(t.Context(), sessionsdomain.ThreadKey{ProjectDir: "/none", ConversationID: "x"}); err != nil {
		t.Fatalf("Quiesce of an unknown thread: %v", err)
	}
}

func TestQuiesceGivesUpWhenTheRunNeverEnds(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	eventually(t, "the run to open", func() bool { return c.DeliverCallCount() == 1 })

	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := r.Quiesce(ctx, hooksKey); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Quiesce = %v, want the deadline", err)
	}
}

func TestDeliverReachesTheThreadsFollowers(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	a, b, other := &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}, &sessionsmocks.FakeClient{}
	handle(r, a, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	handle(r, b, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	handle(r, other, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-2"}`)

	r.Deliver(hooksKey, []byte(`{"type":"session_teleported"}`))
	receives(t, a, `{"type":"session_teleported"}`)
	receives(t, b, `{"type":"session_teleported"}`)
	if other.DeliverCallCount() != 0 {
		t.Fatal("a client of another thread got the frame")
	}
	r.Deliver(sessionsdomain.ThreadKey{ProjectDir: "/none", ConversationID: "x"}, []byte(`{}`))
}

func TestRequestReturnsThePanelReply(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	done := make(chan struct{})
	var reply []byte
	var err error
	go func() {
		defer close(done)
		reply, err = r.Request(t.Context(), []byte(`{"type":"export_conversation","project_dir":"/proj","id":"conv-1"}`), "conversation_export")
	}()
	eventually(t, "a worker to launch", func() bool { return l.count() == 1 })
	worker, lines := l.worker(0)
	eventually(t, "the request to reach the worker", func() bool { return worker.SendCallCount() == 1 })
	lines <- []byte(`{"type":"thread_activity","threads":[]}`)
	lines <- []byte(`{"type":"conversation_export","id":"conv-1","digest":"abc"}`)
	<-done
	if err != nil || !strings.Contains(string(reply), `"digest":"abc"`) {
		t.Fatalf("Request = %s, %v", reply, err)
	}
	r.mu.Lock()
	subscribed := len(r.subs) + len(r.all)
	r.mu.Unlock()
	if subscribed != 0 {
		t.Fatalf("the request client is still attached: %d", subscribed)
	}
}

func TestRequestFailsOnARunError(t *testing.T) {
	l := &launcher{fail: errors.New("no binary")}
	r := NewRegistry(l.launch, time.Hour)
	_, err := r.Request(t.Context(), []byte(`{"type":"export_conversation","project_dir":"/proj","id":"conv-1"}`), "conversation_export")
	if err == nil || !strings.Contains(err.Error(), "no binary") {
		t.Fatalf("Request = %v, want the launch failure", err)
	}
	_, err = r.Request(t.Context(), []byte(`{"type":"export_conversation","project_dir":"relative","id":"conv-1"}`), "conversation_export")
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("Request = %v, want the project_dir refusal", err)
	}
}

func TestIdleTracksThreadsAndClients(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	if _, idle := r.Idle(); !idle {
		t.Fatal("a fresh registry is idle")
	}
	c := &sessionsmocks.FakeClient{}
	r.Attach(c)
	if _, idle := r.Idle(); idle {
		t.Fatal("an attached client is not idle")
	}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	receives(t, c, `{"threads":[],"type":"thread_activity"}`, `{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	r.Detach(c)
	if _, idle := r.Idle(); idle {
		t.Fatal("a thread with a worker is not idle")
	}
	r.reap(time.Now().Add(2 * time.Hour))
	since, idle := r.Idle()
	if !idle || time.Since(since) > time.Second {
		t.Fatalf("after reaping the registry is idle since just now: %v %v", since, idle)
	}
}

func TestAgentsDoneOnlyWhenEveryLastRunFinishedWithoutWaiting(t *testing.T) {
	started := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`
	finished := `{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1"}`
	suspended := `{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"interrupt","interrupts":[{"id":"call-1","reason":"tool_call"}]}}`
	failed := `{"type":"RUN_ERROR","threadId":"conv-1","runId":"run-1","message":"boom"}`
	resumed := `{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-2"}`
	resumedDone := `{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-2"}`
	tests := []struct {
		name     string
		lines    []string
		exit     bool
		wantDone bool
	}{
		{"no run", nil, false, false},
		{"run still open", []string{started}, false, false},
		{"run finished", []string{started, finished}, false, true},
		{"run waits on an approval", []string{started, suspended}, false, false},
		{"run ended by an error", []string{started, failed}, false, false},
		{"worker exited mid-run", []string{started}, true, false},
		{"approval answered and finished", []string{started, suspended, resumed, resumedDone}, false, true},
		{"finished run outlives its worker", []string{started, finished}, true, true},
		{"approval outlives its worker", []string{started, suspended}, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &launcher{}
			r := NewRegistry(l.launch, time.Hour)
			c := &sessionsmocks.FakeClient{}
			handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
			_, lines := l.worker(0)
			for _, line := range tt.lines {
				lines <- []byte(line)
			}
			eventually(t, "the worker lines", func() bool { return c.DeliverCallCount() >= len(tt.lines) })
			if tt.exit {
				close(lines)
				eventually(t, "the worker to exit", func() bool {
					r.mu.Lock()
					defer r.mu.Unlock()
					thread := r.threads[hooksKey]
					return thread == nil || thread.worker == nil
				})
			}
			if done := r.AgentsDone(); done != tt.wantDone {
				t.Fatalf("AgentsDone() = %v, want %v", done, tt.wantDone)
			}
		})
	}
}

func TestAgentsDoneOnceASessionTeleportedAway(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	r.TeleportedAway(hooksKey)
	if !r.AgentsDone() {
		t.Fatal("AgentsDone() = false for a session that left without running here")
	}
	r.TeleportedHere(hooksKey)
	if r.AgentsDone() {
		t.Fatal("AgentsDone() = true for a session that came back and never ran")
	}
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	lines <- []byte(`{"type":"RUN_ERROR","threadId":"conv-1","runId":"run-1","message":"interrupted"}`)
	eventually(t, "the interrupted run", func() bool { return c.DeliverCallCount() == 2 })
	if r.AgentsDone() {
		t.Fatal("AgentsDone() = true for an interrupted session that is still here")
	}

	r.TeleportedAway(hooksKey)
	if !r.AgentsDone() {
		t.Fatal("AgentsDone() = false after the interrupted session teleported away")
	}
}

func TestAgentsDoneWaitsOnASessionThatArrivedAndNeverRan(t *testing.T) {
	arrived := sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "conv-2"}
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	_, lines := l.worker(0)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1"}`)
	eventually(t, "the finished run", func() bool { return c.DeliverCallCount() == 2 })

	r.TeleportedHere(arrived)
	if r.AgentsDone() {
		t.Fatal("AgentsDone() = true while a session that teleported here never ran")
	}
	r.TeleportedAway(arrived)
	if !r.AgentsDone() {
		t.Fatal("AgentsDone() = false once the session that never ran left again")
	}
}

func TestAllTeleportedAway(t *testing.T) {
	other := sessionsdomain.ThreadKey{ProjectDir: "/proj", ConversationID: "conv-2"}
	type teleport struct {
		key  sessionsdomain.ThreadKey
		away bool
	}
	tests := []struct {
		name      string
		teleports []teleport
		want      bool
	}{
		{name: "nothing teleported"},
		{name: "the only session left", teleports: []teleport{{hooksKey, true}}, want: true},
		{name: "it came back", teleports: []teleport{{hooksKey, true}, {hooksKey, false}}},
		{name: "another session is still here", teleports: []teleport{{other, false}, {hooksKey, true}}},
		{name: "both left", teleports: []teleport{{other, false}, {hooksKey, true}, {other, true}}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRegistry((&launcher{}).launch, time.Hour)
			for _, teleport := range tt.teleports {
				if teleport.away {
					r.TeleportedAway(teleport.key)
				} else {
					r.TeleportedHere(teleport.key)
				}
			}
			if got := r.AllTeleportedAway(); got != tt.want {
				t.Fatalf("AllTeleportedAway() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAgentsDoneIgnoresTheRunAReapedWorkerDrains(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	c := &sessionsmocks.FakeClient{}
	handle(r, c, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1"}`)
	worker, lines := l.worker(0)
	lines <- []byte(`{"type":"MESSAGES_SNAPSHOT","messages":[]}`)
	lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"run-1"}`)
	lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"run-1","outcome":{"type":"interrupt","interrupts":[{"id":"call-1","reason":"tool_call"}]}}`)
	eventually(t, "the suspended run", func() bool { return c.DeliverCallCount() == 3 })
	worker.StopCalls(func() {
		lines <- []byte(`{"type":"RUN_STARTED","threadId":"conv-1","runId":"drain"}`)
		lines <- []byte(`{"type":"RUN_FINISHED","threadId":"conv-1","runId":"drain"}`)
		close(lines)
	})

	r.Detach(c)
	r.reap(time.Now().Add(2 * time.Hour))
	eventually(t, "the reaped worker to drain", func() bool { return worker.StopCallCount() == 1 && len(lines) == 0 })
	time.Sleep(20 * time.Millisecond)

	if r.AgentsDone() {
		t.Fatal("AgentsDone() = true after a reaped worker drained its approval")
	}
}

func TestOptionsReturnsWhatTheThreadWasOpenedWith(t *testing.T) {
	l := &launcher{}
	r := NewRegistry(l.launch, time.Hour)
	handle(r, &sessionsmocks.FakeClient{}, `{"type":"resume_conversation","project_dir":"/proj","id":"conv-1","model":"provider/model","max_turns":500}`)

	opts := r.Options(hooksKey)
	if opts.Model != "provider/model" || opts.MaxTurns != 500 {
		t.Fatalf("Options = %+v, want the model and turn limit the thread was opened with", opts)
	}
	if unknown := r.Options(sessionsdomain.ThreadKey{ProjectDir: "/none", ConversationID: "x"}); unknown.MaxTurns != 0 || unknown.Model != "" {
		t.Fatalf("Options of a thread that is not open = %+v, want zero", unknown)
	}
}
