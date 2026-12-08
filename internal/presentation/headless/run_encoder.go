package headless

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	uuid "github.com/google/uuid"

	agentdomain "github.com/inference-gateway/cli/internal/agent/domain"
	convdomain "github.com/inference-gateway/cli/internal/conversation/domain"
	formatting "github.com/inference-gateway/cli/internal/platform/formatting"
	ipc "github.com/inference-gateway/cli/internal/platform/ipc"
	logger "github.com/inference-gateway/cli/internal/platform/logger"
	models "github.com/inference-gateway/cli/internal/platform/models"
	render "github.com/inference-gateway/cli/internal/platform/render"
	agui "github.com/inference-gateway/cli/internal/protocols/agui"
	scheddomain "github.com/inference-gateway/cli/internal/scheduler/domain"
)

// Publish maps a chat event to the run state or activity its owner publishes
// for it. It reports false for an event it does not own.
type Publish func(event agentdomain.ChatEvent) (agui.Published, bool)

// startupNotes buffers the local agents' boot progress until the first run of
// the process opens: the contract allows ACTIVITY_SNAPSHOT only inside a run,
// so the notes reported before one starts are held and drained into its start.
type startupNotes struct {
	mu    sync.Mutex
	notes []agui.Published
}

func newStartupNotes() *startupNotes { return &startupNotes{} }

// note records one agent's boot progress under its stable activity identity, so
// a client keeps one entry per agent and replaces it as the agent moves along.
func (s *startupNotes) note(name, state, message string, done, total int) {
	note := agui.Published{
		ActivityType: "agent_status",
		MessageID:    "agent:" + name,
		Content:      map[string]any{"name": name, "state": state, "message": message, "done": done, "total": total},
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notes = append(s.notes, note)
}

// drain hands over everything recorded so far and empties the buffer.
func (s *startupNotes) drain() []agui.Published {
	s.mu.Lock()
	defer s.mu.Unlock()
	notes := s.notes
	s.notes = nil
	return notes
}

// Interrupts is the registry a run's interrupts are noted under, so the
// worker answering a resume knows which broker each interrupt belongs to,
// and a tool-call note carries its tool, which a screen take-over answers
// by. A nil one belongs to an unattended run, where nothing answers the resume.
type Interrupts interface {
	Note(id, reason, tool string)
	Forget(id string)
}

// answerSchema describes the resume payload of an input_required interrupt: the
// AskUserQuestion tool's answers, one entry per question it asked.
var answerSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"answers": map[string]any{
			"type": "array",
			"items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"header":         map[string]any{"type": "string"},
					"question":       map[string]any{"type": "string"},
					"selectedLabels": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"otherText":      map[string]any{"type": "string"},
				},
			},
		},
	},
}

// RunEncoder renders one agent run on the AG-UI protocol, mapping each
// ChatEvent to the run's events. An approval or question suspends the run and
// continues on the run the answer opens. history is emitted as a snapshot,
// plan is the plan accepted during the run, todoClock splits wall time between
// todos, and started is the session's spend when the run began.
type RunEncoder struct {
	writer   io.Writer
	run      *agui.Run
	model    string
	threadID string

	repo convdomain.ConversationRepository
	jobs func() []scheddomain.TrackedJob

	history []convdomain.ConversationEntry

	approvals <-chan ipc.ApprovalResponse
	questions <-chan ipc.UserQuestionResponse
	plans     <-chan ipc.PlanApprovalResponse
	modes     agentdomain.AgentModeState
	startup   *startupNotes
	interrupt Interrupts
	publish   []Publish

	plan *string

	suggestNextStep func() string

	todoClock *todoClock
	started   spend

	quiet bool
}

// spend is what a session spent: its tokens in and out, and their cost.
type spend struct {
	tokens int
	cost   float64
}

// RunEncoderDeps are the collaborators of one run's encoder. SuggestNextStep,
// when set, yields the next-step suggestion patched into the state before the
// terminal event. Quiet keeps the run off stderr for a host that owns the terminal.
type RunEncoderDeps struct {
	Model           string
	Repo            convdomain.ConversationRepository
	History         []convdomain.ConversationEntry
	Jobs            func() []scheddomain.TrackedJob
	Approvals       <-chan ipc.ApprovalResponse
	Questions       <-chan ipc.UserQuestionResponse
	Plans           <-chan ipc.PlanApprovalResponse
	Modes           agentdomain.AgentModeState
	Startup         *startupNotes
	Interrupt       Interrupts
	Publish         []Publish
	SuggestNextStep func() string
	Quiet           bool
}

// NewRunEncoder builds the encoder for one run over w. Non-empty history is
// emitted as MESSAGES_SNAPSHOT right after RUN_STARTED. Approvals and questions
// broker IPC decisions, and nil channels reject or dismiss at once. Startup
// drains boot progress and Interrupt notes raised interrupts for resume.
func NewRunEncoder(w io.Writer, deps RunEncoderDeps) *RunEncoder {
	return &RunEncoder{
		writer:          w,
		todoClock:       newTodoClock(time.Now()),
		run:             agui.NewRun(w),
		model:           deps.Model,
		repo:            deps.Repo,
		history:         deps.History,
		jobs:            deps.Jobs,
		approvals:       deps.Approvals,
		questions:       deps.Questions,
		plans:           deps.Plans,
		modes:           deps.Modes,
		startup:         deps.Startup,
		interrupt:       deps.Interrupt,
		publish:         deps.Publish,
		suggestNextStep: deps.SuggestNextStep,
		quiet:           deps.Quiet,
	}
}

// Start frames the run: RUN_STARTED, the MESSAGES_SNAPSHOT of the restored
// history when the run continues an existing conversation, and the boot
// progress recorded before the run opened.
func (r *RunEncoder) Start(threadID, runID string) {
	r.threadID = threadID
	r.todoClock = newTodoClock(time.Now())
	r.started = sessionSpend(r.repo)
	r.run.Start(threadID, runID)
	if messages := snapshotMessages(r.history); len(messages) > 0 {
		r.run.Snapshot(messages)
	}
	for _, note := range r.drainStartup() {
		r.run.Activity(note.MessageID, note.ActivityType, note.Content)
	}
}

func (r *RunEncoder) drainStartup() []agui.Published {
	if r.startup == nil {
		return nil
	}
	return r.startup.drain()
}

func (r *RunEncoder) emitToolResult(result *agentdomain.ToolExecutionResult) {
	content, err := json.Marshal(result)
	if err != nil {
		logger.Error("failed to encode the tool result for the AG-UI wire", "tool_call_id", result.ToolCallID, "error", err)
	}
	r.run.ToolResult(result.ToolCallID, string(content))
}

// emitQueuedMessage surfaces a note the supervisor landed on the queue (a
// finished background job's result) that CheckingQueue drained into the
// conversation, so a client can render it as its own entry with the role the
// note carries in the conversation.
func (r *RunEncoder) emitQueuedMessage(ev agentdomain.MessageQueuedEvent, content string) {
	r.run.Message(agui.Role(ev.Message.Role), content)
}

// emitBackgroundTasks patches the supervisor's job snapshot into the state, so
// a client can show a running-task count and list, mirroring the chat TUI's
// task view.
func (r *RunEncoder) emitBackgroundTasks(jobs []scheddomain.TrackedJob) {
	running := 0
	list := make([]map[string]any, 0, len(jobs))
	for _, j := range jobs {
		if j.Status == scheddomain.JobRunning {
			running++
		}
		list = append(list, map[string]any{
			"id": j.Meta.ID, "kind": string(j.Meta.Kind), "label": j.Meta.Label, "description": j.Meta.Description,
			"detail": j.Meta.Detail, "status": string(j.Status), "started_at": j.Meta.StartedAt,
		})
	}
	r.run.PatchState(agui.StateBackgroundTasks, map[string]any{"running": running, "jobs": list})
}

// snapshotJobs patches the backgroundTasks state so a client's task view stays
// current when a job is submitted or finishes, after a tool result and after a
// drained queue note.
func (r *RunEncoder) snapshotJobs() {
	if r.jobs != nil {
		r.emitBackgroundTasks(r.jobs())
	}
}

// emitJudgeVerdict reports the LLM judge's decision for a gated tool call as
// the run's activity (see judge.yaml). The judge's own identity is the stable
// entry, so a repeated verdict replaces it instead of stacking.
func (r *RunEncoder) emitJudgeVerdict(ev agentdomain.JudgeVerdictChatEvent) {
	verdict := map[string]any{
		"tool": ev.Tool, "model": ev.Model, "decision": ev.Decision, "reason": ev.Reason, "turn": ev.Turn,
	}
	r.run.Activity("judge:"+ev.Tool+":"+fmt.Sprint(ev.Turn), "judge_verdict", verdict)
}

// approvalInterrupt is the interrupt a gated tool call suspends the run on. It
// names the call and its arguments and carries the approval's context, so a
// client can render it even for a call it never saw streamed, as with
// SandboxAccess.
func approvalInterrupt(ev agentdomain.ToolApprovalRequestedEvent) agui.Interrupt {
	return agui.Interrupt{
		ID: ev.ToolCall.ID, Reason: agui.InterruptToolCall, ToolCallID: ev.ToolCall.ID, Message: ev.Context,
		Metadata: map[string]any{"toolName": ev.ToolCall.Function.Name, "arguments": ev.ToolCall.Function.Arguments},
	}
}

// planSchema describes the payload a plan interrupt's resume entry carries.
var planSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"action": map[string]any{"type": "string", "enum": []string{ipc.PlanAccept, ipc.PlanAcceptStandard, ipc.PlanReject}},
	},
	"required": []string{"action"},
}

// planInterruptID is the id of a plan's interrupt, the plan's own id.
func planInterruptID(ev agentdomain.PlanApprovalRequestedEvent) string {
	return cmp.Or(ev.PlanID, "plan")
}

// planInterrupt is the interrupt a plan suspends the run on, carrying the
// plan so a client can show it for review.
func planInterrupt(ev agentdomain.PlanApprovalRequestedEvent) agui.Interrupt {
	return agui.Interrupt{
		ID: planInterruptID(ev), Reason: agui.InterruptPlanApproval, ResponseSchema: planSchema,
		Message:  "Review the plan and decide whether to execute it",
		Metadata: map[string]any{"planId": ev.PlanID, "plan": ev.PlanContent},
	}
}

// decidePlan applies the decision on a plan the way the chat TUI does: it
// records the decision on the plan entry, and an accepted plan switches the
// agent mode it executes in and is kept for the serve worker to execute.
func (r *RunEncoder) decidePlan(ev agentdomain.PlanApprovalRequestedEvent, action agentdomain.PlanApprovalAction) {
	if updater, ok := r.repo.(interface {
		UpdatePlanStatus(agentdomain.PlanApprovalAction)
	}); ok {
		updater.UpdatePlanStatus(action)
	}
	mode, execute := planMode(action)
	if !execute {
		return
	}
	if r.modes != nil {
		r.modes.SetAgentMode(mode)
	}
	r.plan = &ev.PlanID
}

// planMode is the agent mode an accepted plan executes in, and false for a
// plan the user sent back.
func planMode(action agentdomain.PlanApprovalAction) (agentdomain.AgentMode, bool) {
	switch action {
	case agentdomain.PlanApprovalAccept:
		return agentdomain.AgentModeAutoAccept, true
	case agentdomain.PlanApprovalAcceptStandard:
		return agentdomain.AgentModeStandard, true
	}
	return agentdomain.AgentModeStandard, false
}

// AcceptedPlan reports the plan the user accepted during the run, which the
// caller executes in a fresh session.
func (r *RunEncoder) AcceptedPlan() (string, bool) {
	if r.plan == nil {
		return "", false
	}
	return *r.plan, true
}

// suspendFor ends the open run on the one interrupt it waits on: the terminal
// RUN_FINISHED carries the interrupt for the client to answer with a resume
// entry, and the run this answers belongs to the caller's continuation.
func (r *RunEncoder) suspendFor(interrupt agui.Interrupt, tool string) {
	if r.interrupt != nil {
		r.interrupt.Note(interrupt.ID, interrupt.Reason, tool)
	}
	r.run.Suspend([]agui.Interrupt{interrupt})
}

// continueRun swaps in the run that continues the suspended one: its state
// snapshot seeds what the interrupted run carried, so the answer lands in the
// next run with the same state.
func (r *RunEncoder) continueRun(interruptID string) {
	if r.interrupt != nil {
		r.interrupt.Forget(interruptID)
	}
	r.run = agui.NewContinuationRun(r.writer, r.run.State())
	r.run.Start(r.threadID, uuid.New().String())
}

// applyPublished renders one owner-published value in the run: a state key
// patch or an activity entry.
func (r *RunEncoder) applyPublished(published agui.Published) {
	switch {
	case published.StateKey != "":
		r.run.PatchState(published.StateKey, published.StateValue)
	case published.ActivityType != "":
		r.run.Activity(published.MessageID, published.ActivityType, published.Content)
	}
}

// emitPublished renders an event the encoder does not map itself as the value
// its owner publishes for it.
func (r *RunEncoder) emitPublished(event agentdomain.ChatEvent) {
	for _, publish := range r.publish {
		if published, ok := publish(event); ok {
			r.applyPublished(published)
			return
		}
	}
}

// Handle renders one agent ChatEvent into the run's AG-UI stream. The usage
// state is patched after each LLM step, so a client's readout climbs gradually
// instead of jumping at the terminal event.
//
//nolint:gocyclo,cyclop // cohesive event switch. Each case renders one ChatEvent variant
func (r *RunEncoder) Handle(event agentdomain.ChatEvent) {
	switch ev := event.(type) {
	case agentdomain.ChatChunkEvent:
		if ev.ReasoningContent != "" {
			r.run.Reasoning(ev.ReasoningContent)
		}
		if ev.Content != "" {
			r.run.Text(ev.Content)
		}
	case agentdomain.ChatCompleteEvent:
		r.run.CloseMessage()
		for _, tc := range ev.ToolCalls {
			r.run.ToolCall(tc.ID, tc.Function.Name, tc.Function.Arguments)
		}
		if usage := sessionUsage(r.model, r.repo); usage != nil {
			r.run.PatchState(agui.StateUsage, usage)
			r.run.PatchState(agui.StateSessionStats, sessionExtras(r.model, r.repo))
		}
		if err := render.CompletionErr(ev); err != nil {
			r.run.Fail(err)
		}
	case agentdomain.ChatErrorEvent:
		r.run.Fail(ev.Error)
	case agentdomain.UserMessageChatEvent:
		r.run.Message("user", ev.Content)
	case agentdomain.ToolExecutionCompletedEvent:
		for _, result := range ev.Results {
			if result != nil {
				r.emitToolResult(result)
			}
		}
		r.snapshotJobs()
	case agentdomain.MessageQueuedEvent:
		if ev.RequestID == ipc.UserMessageRequestID {
			r.emitQueuedMessage(ev, formatting.ExtractTextFromContent(ev.Message.Content, nil))
		} else if note, ok := render.QueuedNote(ev); ok {
			r.emitQueuedMessage(ev, note)
		}
		r.snapshotJobs()
	case agentdomain.BackgroundTasksChangedEvent:
		r.snapshotJobs()
	case agentdomain.TodoUpdateChatEvent:
		r.run.PatchState(agui.StateTodos, ev.Todos)
		r.todoClock.observe(time.Now(), ev.Todos)
	case agentdomain.JudgeVerdictChatEvent:
		r.emitJudgeVerdict(ev)
		if !r.quiet {
			render.JudgeStderr(ev)
		}
	case agentdomain.ToolExecutionProgressEvent:
		r.run.Activity("tool:"+ev.ToolCallID, "tool_progress", map[string]any{
			"toolCallId": ev.ToolCallID, "toolName": ev.ToolName, "status": ev.Status, "message": ev.Message,
		})
	case agentdomain.ToolCancelledEvent:
		r.run.Activity("tool:"+ev.ToolCallID, "tool_progress", map[string]any{
			"toolCallId": ev.ToolCallID, "toolName": ev.ToolName, "status": "cancelled", "message": "",
		})
	case agentdomain.OptimizationStatusEvent:
		r.run.Activity("optimization", "optimization_status", map[string]any{
			"message": ev.Message, "originalCount": ev.OriginalCount, "optimizedCount": ev.OptimizedCount,
		})
	case agentdomain.BashOutputChunkEvent:
		r.run.Activity("bash:"+ev.ToolCallID, "bash_output", map[string]any{
			"toolCallId": ev.ToolCallID, "output": ev.Output, "complete": ev.IsComplete,
		})
	case agentdomain.ToolApprovalRequestedEvent:
		r.suspendFor(approvalInterrupt(ev), ev.ToolCall.Function.Name)
		render.AnswerApproval(ev, r.approvals)
		r.continueRun(ev.ToolCall.ID)
	case agentdomain.PlanApprovalRequestedEvent:
		r.suspendFor(planInterrupt(ev), "")
		action := render.AnswerPlan(ev, r.plans)
		r.continueRun(planInterruptID(ev))
		r.decidePlan(ev, action)
	case agentdomain.UserQuestionRequestedEvent:
		r.suspendFor(agui.Interrupt{
			ID: ev.ToolCallID, Reason: agui.InterruptInputRequired, ResponseSchema: answerSchema,
			Metadata: map[string]any{"questions": ev.Questions},
		}, "")
		render.AnswerQuestions(ev, r.questions)
		r.continueRun(ev.ToolCallID)
	default:
		r.emitPublished(event)
	}
}

// Finish writes the current run's one terminal event, RUN_FINISHED carrying the
// usage and the session extras or the failure the run ended with. A wired
// suggestion source patches its next-step suggestion into the state first, so
// a client reads it before the terminal event. It returns the run error for
// the caller's exit code and telemetry.
func (r *RunEncoder) Finish() error {
	r.publishNextStepSuggestion()
	extras := sessionExtras(r.model, r.repo)
	if times := r.todoClock.summary(time.Now()); extras != nil && times != nil {
		extras["todoTimes"] = times
	}
	if extras != nil {
		run := runSpend(r.started, sessionSpend(r.repo))
		extras["runTokens"], extras["runCost"] = run.tokens, run.cost
	}
	if err := r.run.Finish(extras, sessionUsage(r.model, r.repo)); err != nil {
		return fmt.Errorf("agent error: %w", err)
	}
	return nil
}

// publishNextStepSuggestion patches the run's state with the one-line
// next-step suggestion the source yields, the ghost text the chat TUI offers.
// A failed run, an unwired source and an empty suggestion publish nothing.
func (r *RunEncoder) publishNextStepSuggestion() {
	if r.suggestNextStep == nil || r.run.Err() != nil {
		return
	}
	if suggestion := r.suggestNextStep(); suggestion != "" {
		r.run.PatchState(agui.StateNextStepSuggestion, suggestion)
	}
}

// sessionUsage builds the per-session token totals as the usage list the
// terminal event carries, nil when the run made no LLM requests (e.g. a
// shortcut answer), so no terminal event carries usage.
func sessionUsage(model string, repo convdomain.ConversationRepository) []agui.TokenUsage {
	tokens, ok := sessionTokens(repo)
	if !ok {
		return nil
	}
	usage := agui.TokenUsage{
		Model:        model,
		InputTokens:  agui.TokenCount(int64(tokens.TotalInputTokens)),
		OutputTokens: agui.TokenCount(int64(tokens.TotalOutputTokens)),
	}
	if tokens.TotalCachedTokens > 0 {
		usage.CachedInputTokens = agui.TokenCount(int64(tokens.TotalCachedTokens))
	}
	return []agui.TokenUsage{usage}
}

// sessionExtras builds what the terminal event's result keeps on top of usage:
// the session cost, the model's context window and its total tool calls. nil
// when the run made no LLM requests, so the terminal event carries no result.
func sessionExtras(model string, repo convdomain.ConversationRepository) map[string]any {
	_, ok := sessionTokens(repo)
	if !ok {
		return nil
	}
	result := map[string]any{
		"totalToolCalls": countToolCalls(repo.GetMessages()),
		"cost":           repo.GetSessionCostStats().TotalCost,
	}
	if window, ok := models.LookupContextWindow(model); ok {
		result["contextWindow"] = window
	}
	return result
}

// sessionSpend is what the session spent so far, nothing without a repo.
func sessionSpend(repo convdomain.ConversationRepository) spend {
	if repo == nil {
		return spend{}
	}
	tokens := repo.GetSessionTokens()
	return spend{tokens: tokens.TotalInputTokens + tokens.TotalOutputTokens, cost: repo.GetSessionCostStats().TotalCost}
}

// runSpend is what a run spent: the session's spend since it started, or all
// of it when the session rolled over to a fresh one during the run.
func runSpend(started, now spend) spend {
	if now.tokens < started.tokens {
		return now
	}
	return spend{tokens: now.tokens - started.tokens, cost: now.cost - started.cost}
}

func sessionTokens(repo convdomain.ConversationRepository) (convdomain.SessionTokenStats, bool) {
	if repo == nil {
		return convdomain.SessionTokenStats{}, false
	}
	tokens := repo.GetSessionTokens()
	return tokens, tokens.RequestCount > 0
}

// countToolCalls sums the tool calls recorded on the session's assistant messages.
func countToolCalls(entries []convdomain.ConversationEntry) int {
	count := 0
	for _, e := range entries {
		if e.Message.ToolCalls != nil {
			count += len(*e.Message.ToolCalls)
		}
	}
	return count
}

// snapshotMessages maps the conversation entries restored for the run to the
// AG-UI messages of a MESSAGES_SNAPSHOT: id, role, text content, assistant
// toolCalls, tool toolCallId, and error when the tool execution failed.
func snapshotMessages(entries []convdomain.ConversationEntry) []agui.Message {
	messages := make([]agui.Message, 0, len(entries))
	for _, entry := range entries {
		if entry.Hidden {
			continue
		}
		msg := agui.Message{ID: uuid.New().String(), Role: agui.Role(entry.Message.Role)}
		msg.Content = formatting.ExtractTextFromContent(entry.Message.Content, nil)
		if toolCalls := entry.Message.ToolCalls; toolCalls != nil {
			calls := make([]agui.ToolCall, 0, len(*toolCalls))
			for _, tc := range *toolCalls {
				calls = append(calls, agui.ToolCall{
					ID:       tc.ID,
					Type:     string(tc.Type),
					Function: agui.FunctionCall{Name: tc.Function.Name, Arguments: tc.Function.Arguments},
				})
			}
			msg.ToolCalls = calls
		}
		if entry.Message.ToolCallID != nil {
			msg.ToolCallID = *entry.Message.ToolCallID
			if entry.ToolExecution != nil && !entry.ToolExecution.Success {
				msg.Error = entry.ToolExecution.Error
			}
		}
		messages = append(messages, msg)
	}
	return messages
}

// startupEmitter reports local A2A agent startup (image pull, container start,
// health check) as the run's agent_status activity entries, buffered until the
// first run opens, so a client can show progress instead of silence while a
// multi-GB image pulls.
func startupEmitter(notes *startupNotes) func(name, state, message string, done, total int) {
	return notes.note
}

// emitAGUIRunError writes a RUN_ERROR event for a failure that happens before
// the run starts (gateway down, unknown model, ...) so stdout consumers see the
// failure instead of silence.
func emitAGUIRunError(w io.Writer, err error) {
	r := agui.NewRun(w)
	r.Fail(errors.New(render.Truncate(err.Error(), render.ErrorMessageLimit)))
	_ = r.Finish(nil, nil)
}

// renderAGUI renders the whole stream as one run of newline-delimited AG-UI
// events: RUN_STARTED, per-turn deltas, tool calls and stats, then Finish's one
// terminal event. ponytail: intermediate job state changes are not published,
// bridge the UI notifier in if a client needs them.
func renderAGUI(events <-chan agentdomain.ChatEvent, w io.Writer, approvals <-chan ipc.ApprovalResponse, questions <-chan ipc.UserQuestionResponse, interrupts Interrupts, sessionID, model string, repo convdomain.ConversationRepository, history []convdomain.ConversationEntry, jobs func() []scheddomain.TrackedJob, startup *startupNotes, publish ...Publish) error {
	r := NewRunEncoder(w, RunEncoderDeps{
		Model: model, Repo: repo, History: history, Jobs: jobs,
		Approvals: approvals, Questions: questions, Interrupt: interrupts, Startup: startup, Publish: publish,
	})
	r.Start(sessionID, uuid.New().String())
	for event := range events {
		r.Handle(event)
	}
	return r.Finish()
}
