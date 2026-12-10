# AG-UI Output Format

`infer headless` can emit its stdout stream as [AG-UI protocol](https://github.com/ag-ui-protocol/ag-ui)
events instead of the legacy CLI-specific JSON lines:

```bash
infer headless --format ag-ui "fix the failing test"
```

The default (`--format json`) is unchanged. With `ag-ui`, stdout carries exclusively
newline-delimited AG-UI events, serialized with the official AG-UI Go SDK
(`github.com/ag-ui-protocol/ag-ui/sdks/community/go/pkg/core/events`), so any AG-UI client can
decode them with `events.EventFromJSON` without a custom adapter. AG-UI is transport agnostic, so
a subprocess host reading stdout is a fully valid transport.

Every event the CLI writes is a standard AG-UI 1.0 event. The frozen upstream specification,
[`spec/1.0/schema.json`](https://github.com/ag-ui-protocol/ag-ui/tree/main/spec/1.0) with the
[AG-UI docs](https://docs.ag-ui.com/), is their definition, and the test suite validates every
event against it. This page lists which events the CLI writes and when, and spells out what is
ours: the state keys, the activity types, the interrupt reasons and the one CUSTOM event.

## Transports

The same frames travel on every transport. A frame with an uppercase `type` is an AG-UI event and
belongs to a run. A frame with a lowercase `type` is an app frame, in either direction.

| Transport | Carries |
| --- | --- |
| `infer headless --format ag-ui` stdout | The events of one run, for a subprocess host |
| `infer headless --serve` stdio | Events on stdout, app frames on stdin, one run per turn. See [Serve worker](#serve-worker) |
| The `infer daemon` WebSocket binding | Both, relayed unchanged between the thread's worker and its clients. See [Daemon Binding Protocol](browser-extension-protocol.md) |

## Event mapping

| Agent lifecycle moment | AG-UI event(s) |
| --- | --- |
| Run start | `RUN_STARTED` with `threadId` = session id, `runId` = fresh per-run id, then `STATE_SNAPSHOT` seeding every state key |
| Resume via `--session-id` | `MESSAGES_SNAPSHOT` of the restored history, right after the snapshot |
| Local A2A agent starting | `ACTIVITY_SNAPSHOT` `agent_status` keyed `agent:<name>`, content `name`, `state`, `message`, `done`/`total`. See [Activity](#activity) |
| User / assistant message | `TEXT_MESSAGE_START` / `TEXT_MESSAGE_CONTENT` / `TEXT_MESSAGE_END`, role on START |
| Reasoning | `REASONING_MESSAGE_START` / `_CONTENT` / `_END`, role `reasoning`, before the same message's text |
| Assistant tool call | `TOOL_CALL_START` / `TOOL_CALL_ARGS` / `TOOL_CALL_END`, none carrying a `parentMessageId` |
| Tool result | `TOOL_CALL_RESULT` whose `content` is the raw JSON execution result (no `"Result of tool call:"` prefix) |
| LLM step completes | `STATE_DELTA` patching `usage` |
| Todo-list change | `STATE_DELTA` patching `todos`, each item with `started_at`, `completed_at` and `elapsed_ms` once it has them |
| Wait on the user starts or ends | `STATE_DELTA` patching `todos`: the item in progress drops `started_at` for the wait |
| Background job submitted or finished | `STATE_DELTA` patching `backgroundTasks` (`running`, `jobs`) |
| Background job finished | The landed note as a text message with its conversation role, first line `[<Kind> Completed\|Failed: <label>]` |
| Screen recording starts or ends | `STATE_DELTA` patching `screenRecording` with `active`, and the frame while it runs |
| Computer tool pointer or keyboard action | `ACTIVITY_SNAPSHOT` `computer_use` keyed `computer_use:<toolCallId>`, the action and its screen coordinates. See [Activity](#activity) |
| Tool call cancelled before it ran | `ACTIVITY_SNAPSHOT` `tool_progress` keyed `tool:<toolCallId>` with `status` `cancelled`. See [Activity](#activity) |
| Conversation optimized to fit the context window | `ACTIVITY_SNAPSHOT` `optimization_status` keyed `optimization`. See [Activity](#activity) |
| LLM judge verdict (`auto-with-judge`) | `ACTIVITY_SNAPSHOT` `judge_verdict` keyed `judge:<tool>:<turn>`. See [Activity](#activity) |
| Serve turn ended with a suggested next step | `STATE_DELTA` patching `nextStepSuggestion`, right before the terminal event. See [State](#state) |
| Approval request (`--require-approval`) | `RUN_FINISHED` with outcome `interrupt`, the interrupt's `reason` `tool_call` and its `toolCallId`. See [Interrupts](#interrupts) |
| AskUserQuestion form | `RUN_FINISHED` with outcome `interrupt`, the interrupt's `reason` `input_required` and a `responseSchema` |
| Successful exit | `RUN_FINISHED` with outcome `success`, `usage` and `result` |
| Stop (`interrupt` frame) | `RUN_FINISHED` with outcome `cancelled` and `usage` |
| Failure or panic | `RUN_ERROR` with the error message and the `usage` accrued so far |

Every run is bracketed by `RUN_STARTED` and exactly one terminal `RUN_FINISHED` or `RUN_ERROR`, and
no run-scoped event is written outside a run. Three writers intentionally emit between runs, none
scoped to a run: `WriteCustom` for a panel-initiated `tool_request`'s approval prompt,
`WriteMessagesSnapshot` for a panel's `new_session` or `resume_conversation` answer, and
`WriteRunError` for a refused frame or a failure before any run starts (gateway down, unknown model).

## Activity

`ACTIVITY_SNAPSHOT` carries progress a client keeps as its own entry, replaced on every snapshot
with the same `messageId`:

| `activityType` | `messageId` | `content` |
| --- | --- | --- |
| `agent_status` | `agent:<name>` | `name`, `state`, `message`, pull progress `done`/`total` |
| `judge_verdict` | `judge:<tool>:<turn>` | `tool`, `model`, `decision`, `reason`, `turn` |
| `computer_use` | `computer_use:<toolCallId>` | `toolCallId`, `action`, pointer `x`/`y` in screen coordinates, `screenWidth`, `screenHeight` |
| `tool_progress` | `tool:<toolCallId>` | `toolCallId`, `toolName`, `status`, `message` |
| `optimization_status` | `optimization` | `message` and the message counts `originalCount` and `optimizedCount` |
| `bash_output` | `bash:<toolCallId>` | `toolCallId`, `output` (the latest chunk, not the whole output so far), `complete` |

A tool's `status` moves through `queued`, `starting`, `running` and `saving` to `completed` or
`failed`. A call the user stopped before it ran reports `cancelled` and gets no further status.
`optimization_status` is written once the worker has optimized the conversation to fit the context window, and
the counts are the messages before and after. `bash_output` carries one chunk per snapshot, so a client that shows the whole output
appends each chunk instead of replacing what it has.

A computer-use action is written just before the Computer tool performs a
pointer (`move`, `click`, `double_click`, `triple_click`) or keyboard (`type`,
`key`) action. Keyboard actions carry no `x` and `y`. The pointer coordinates
are already scaled to the screen, and `screenWidth`/`screenHeight` give the
space they are relative to. The entry is replaced on every snapshot, so a
client keeps one action entry per tool call.

Agent boot progress observed before the first run opens is held and written right after that run's
`RUN_STARTED`, so no run-scoped event precedes a run.

`backgroundTasks.jobs` entries carry `id`, `kind`, `label`, `description`, `detail`, `status` and
`started_at`.

## State

The run's state is one object. The `STATE_SNAPSHOT` after `RUN_STARTED` carries every key, and each
change is a `STATE_DELTA` with one JSON Patch `add` on that key, so a change to one key never
replaces the others:

| Key | Value |
| --- | --- |
| `todos` | The todo list, `[]` until the agent writes one |
| `usage` | The cumulative token usage, the same list the terminal event carries, `[]` until the first model request |
| `backgroundTasks` | `{"running": <count>, "jobs": [...]}` |
| `nextStepSuggestion` | The one-line next-step suggestion of the turn that ended, `""` until a serve run publishes one |
| `screenRecording` | `active` (bool). While a recording runs also `path`, `region` `{x, y, width, height}`, `frameWidth`, `frameHeight` |
| `sessionStats` | `{"totalToolCalls", "cost", "contextWindow"}` as in `RUN_FINISHED.result`, `{}` until the first model request |

A disabled, failed or discarded suggestion publishes nothing, so `nextStepSuggestion` stays at its seeded `""`, and the
suggestion call's tokens land in the same session totals the terminal event carries. A turn with a message already
queued behind it, a failed or cancelled run and a subagent's worker ask for no suggestion at all.

While a recording runs, its `region` and `frameWidth`/`frameHeight` are in the
frame space the recorder captures - the same space screenshots and their
annotations use - so a client can overlay it without rescaling. When it is off,
only `active` remains.

A continuation run (see below) opens with a `STATE_SNAPSHOT` seeded from the state the interrupted
run left, so a client keeps one state object across the pair.

## Usage and result

After a run that made at least one model request, the terminal event carries `usage`: one
`TokenUsage` entry with `model`, `inputTokens`, `outputTokens` and `cachedInputTokens`, cumulative
across the session (not just this run). `RUN_FINISHED.result` keeps what `usage` has no field for.
When no model request was made the event has neither. `contextWindow` is omitted when the model's
context window is unknown:

| Key | Meaning |
| --- | --- |
| `totalToolCalls` | Tool calls issued across the session |
| `cost` | Total session cost, in the configured currency |
| `runTokens` | Tokens in and out this run spent, a run that suspended on an approval included. All of a session that rolled over during the run |
| `runCost` | What this run cost, in the configured currency |
| `contextWindow` | Model context window in tokens (omitted when unknown) |
| `todoTimes` | The run's wall time split between its todos: `runMs`, `outsideMs` and the `ms` of each (omitted without a todo list) |

## Interrupts

A tool call that needs approval and an `AskUserQuestion` form both suspend the run the AG-UI way: the
run ends with `RUN_FINISHED` whose `outcome` is `interrupt` and lists what the run waits on. The
answer is a resume entry on the next run, sent as a `run_agent_input` frame on stdin, and the
continuation run writes the `TOOL_CALL_RESULT` for the same `toolCallId`:

```json
{"type":"RUN_FINISHED","threadId":"s1","runId":"r1","outcome":{"type":"interrupt","interrupts":[
  {"id":"call-1","reason":"tool_call","toolCallId":"call-1","message":"<approval context>",
   "metadata":{"toolName":"Bash","arguments":"{\"command\":\"ls\"}"}}]}}
```

```json
{"type":"run_agent_input","input":{"resume":[{"interruptId":"call-1","status":"resolved"}]}}
```

- `status` `resolved` approves the tool call, `cancelled` declines it.
- An approval's `metadata` names the call (`toolName`, `arguments` as a JSON string) and its
  `message` carries the approval's context, such as the judge's escalation note, when there is one.
  A client renders the prompt from the interrupt alone, even for a call the run never streamed,
  such as a `SandboxAccess` grant whose id is the gated call's id plus `-sandbox`.
- A question's interrupt has `reason` `input_required` and a `responseSchema` describing the
  `payload` the answer carries: `{"answers": [{header, question, selectedLabels, otherText}]}`,
  the AskUserQuestion tool's own shape. Its `metadata.questions` lists the questions it asks.
  `cancelled` dismisses the form and the tool takes its dismissed path.
- An accepted plan suspends the run too. Its interrupt has `reason` `plan_approval`, the plan's id as
  `id` and the plan in `metadata` (`planId`, `plan`). The resume `payload` is
  `{"action": "accept" | "accept_standard" | "reject"}`: `accept` executes it in auto-accept mode,
  `accept_standard` executes it approving each step, and `reject` (or `cancelled`) keeps planning.
  The worker records the decision on the plan, switches the agent mode and runs the plan as the
  next turn, in a fresh conversation whose id the next `RUN_STARTED` carries as `threadId`.
- A resume must answer every open interrupt of the run. The daemon refuses one that misses an
  interrupt with `RUN_ERROR`, keeps the first resume for a thread and drops the later ones.
- `RecordStart` requires approval outside auto-accept mode by default, gated by
  `computer_use.recording.require_approval`, so run with `--require-approval` to receive it as an
  interrupt. Without an approver it is blocked.

The legacy `approval_response` and `user_question_response` stdin lines of `json` mode are still
accepted by the worker, and `{"type":"plan_approval_response","plan_id":"...","action":"accept"}` decides
a plan the same way, but the resume entry is the contract.

A running recording is a `backgroundTasks` job with kind `recording`, and the run waits for it
(up to `a2a.task.agent_mode_max_wait_seconds`) instead of finishing, so send the stop request as a
`run_agent_input` on stdin. A recording still running when the run ends anyway is finalized as
the process exits, after the terminal event, so no `screenRecording` patch with `active: false`
follows it: clear the indicator on `RUN_FINISHED` or `RUN_ERROR`.

Text and reasoning stream as the model produces them, one `TEXT_MESSAGE_CONTENT` or
`REASONING_MESSAGE_CONTENT` per chunk. Tool calls are written whole once the model's step completes.

## What stays custom and why

AG-UI covers the run. What it has nothing for stays ours, as app frames with a lowercase `type`
on the serve worker's stdin and the daemon binding, with their shapes in the
[Daemon Binding Protocol](browser-extension-protocol.md):

- The handshake (`browser_hello`, `browser_hello_ack`), which carries the token and the version
- Opening a thread (`new_session`, `resume_conversation`) and stopping a run (`interrupt`)
- The panel requests and their replies (`list_*`, `select_model`, `set_mode`, `select_agent`, `tool_request`, `completion_request`)
- The browser commands (`browser_command`, `browser_result`), which a worker exchanges with the
  user's browser through the daemon
- The state of the extension connection (`browser_extension_status`), which belongs to a
  connection and not to a run

One CUSTOM event remains: `approval_request` (and `approval_resolved` for the thread's other
clients) for a panel `tool_request`, which runs outside any run and so cannot suspend one with an
interrupt. It is answered with the `approval_response` frame. Everything else that used to be
CUSTOM is now an interrupt, a state key, an activity or `usage`.

## Subprocess hosts

A host that runs the agent itself, such as CI, a script or infer-action, spawns
`infer headless --format ag-ui <task>` and feeds each stdout line to its AG-UI client. To resume a
thread, it passes the `threadId` from `RUN_STARTED` back as `--session-id` on the next invocation,
and the new run opens with a `MESSAGES_SNAPSHOT` of the history. The desktop app and the opentask
extension do not spawn the CLI: they are clients of the daemon binding.

## Serve worker

`infer headless --serve --session-id <id>` keeps one long-lived worker per thread instead of one process per
prompt. It takes no task and implies `--format ag-ui`. Stdin carries app frames (lowercase `type`) and stdout
carries AG-UI events (uppercase `type`), the vocabulary the daemon's WebSocket binding speaks, so a host relays
lines without translating them.

| Stdin frame | Effect |
| --- | --- |
| `{"type":"run_agent_input","input":{...}}` | Starts a run with the new messages, queued mid-run. `resume` answers interrupts. Empty input resumes |
| `{"type":"interrupt"}` | Cancels the running turn, which ends with `RUN_FINISHED` outcome `cancelled` |
| `{"type":"browser_result","id":"...",...}` | Answers the `browser_command` carrying the same `id` |
| `new_session`, `resume_conversation` | A `MESSAGES_SNAPSHOT`, then a `STATE_DELTA` on `usage` and `sessionStats` after any model request |
| `list_*`, `select_model`, `set_mode`, `select_agent`, `tool_request`, `completion_request` | Answered with the [panel frames](browser-extension-protocol.md) for the worker's dir |
| `approval_response` | Answers a pending `tool_request`'s CUSTOM `approval_request` |
| `plan_approval_response` | Decides the plan a `plan_approval` interrupt waits on, like its resume entry |

`input` is a `RunAgentInput`. `messages` holds the new messages only, since the worker owns
history. A user message's `content` is a string or content parts: `{"type":"text","text":...}` and
`{"type":"image","mimeType":...,"data":"<base64>","filename":...}`. Each file is saved to the project's
tmp dir. PNG, JPEG, GIF and WebP images reach the model as image parts, and other files as a note naming
the saved path. Files over 10 MiB are skipped. A `#N` token in a text part, at the start or after
whitespace, is expanded by the worker like the chat TUI's: the issue's title, body and most recent
comments replace it, and a failed fetch leaves the raw token in place. An `@<path>` token is expanded
the same way: a text file is inlined as a fenced block, a Markdown file as its `## Summary` section when
it has one, an image becomes a note naming its path, and an unreadable path stays as the raw token.

Each turn is one AG-UI run: `RUN_STARTED` with `threadId` set to the conversation the worker holds (a
rollover or an accepted plan moves it on to a new one, which a client follows), then exactly one
`RUN_FINISHED` or `RUN_ERROR`. Each serve run opens with `MESSAGES_SNAPSHOT`, including the newly submitted user messages. `select_model`
switches the model the next turns use. Without `--model` and `agent.model`, the worker falls back to the gateway's
first model, so it can answer panel frames in an unconfigured project.

Pausing computer use is stopping the run with `interrupt` and continuing it with an empty
`run_agent_input`, which starts a new run on the thread.

With `browser_use.backend: extension` the worker binds no port. A browser tool writes a
[`browser_command`](browser-extension-protocol.md) line on stdout and waits for the `browser_result` line with
the same `id` on stdin, so the host relays both to the extension.

Stdin EOF lets the running turn and any queued messages finish, then shuts the worker down together with the
gateway, MCP servers and containers it started. Send `interrupt` first for a faster stop.

### Image request size

The agent keeps original images in stored history. For model requests, large inline images are
compressed to JPEG at up to 1600 pixels on the longest edge. Inline images share a 2 MiB byte
budget, newest first. Older images that do not fit are replaced with an explicit note, while
text and tool-call history remain intact. This bounds accumulated screenshot data without
rewriting the saved session. The model can reopen a source image when it needs older detail.
