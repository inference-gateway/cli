# Daemon Binding Protocol

Every client of [`infer daemon`](daemon.md) talks to the agent through one
localhost AG-UI WebSocket binding: the opentask
[extension](https://github.com/inference-gateway/opentask), the desktop app, and
`infer chat` or a standalone `infer headless` reaching the user's browser. Each
thread (a project dir plus a conversation id) runs in its own session worker,
and the binding relays the worker's AG-UI events to the thread's clients as bare
frames. The same socket lets the CLI drive the **user's real browser** through
the extension instead of a Playwright-launched one. This document is the wire
contract the clients implement. The events themselves are defined in
[AG-UI Output Format](ag-ui-output.md).

## Transport

- `infer daemon` listens on `ws://127.0.0.1:<port>/ws` (default port `52789`)
  when `daemon.yaml` sets `binding.enabled`, or when `browser_use` is enabled
  with `backend: extension`. The port and the token come from
  `daemon.yaml` → `binding.port` / `binding.token`, falling back to
  `browser_use.yaml` → `extension.port` / `extension.token`. Clients dial in —
  MV3 service workers cannot listen.
- Only the daemon binds the port. `infer chat` and a standalone `infer headless`
  reach the browser as browser clients through the daemon (`client: "browser"` in
  the hello) and start `infer daemon` when nothing is listening. A session
  worker's `browser_command` stdout lines are routed to the extension connection
  by the daemon, and each `browser_result` goes back to that worker by `id`.
  Commands serialize across threads because one browser serves them.
- The same listener serves plain HTTP routes beside `/ws`: `/artifacts/`, `/a2a`,
  the [web terminal](web-terminal.md) at `/terminal/` and a session's latest
  screen frame at `/screen/`. A terminal tab is not a binding client itself,
  the `infer chat --daemon` it runs in a PTY is.
- The daemon started this way runs in the background and outlives the `infer`
  process that started it. It shares that process's terminal, so closing the
  terminal stops it too, and the next browser call starts another. It loads the
  config of the directory it was started from and runs everything that config
  enables, including channels, the scheduler and the heartbeat. Stop it by
  signalling the pid in `~/.infer/run/daemon.pid`.
- Every frame is a single JSON text message with a `type` discriminator.
  AG-UI events use an uppercase `type` and app frames a lowercase one. Unknown
  `type` values MUST be ignored (forward compatibility).
- Auth is a shared token (`extension.token` in `browser_use.yaml`, copied
  into the extension options). Browser WebSocket clients cannot set headers,
  so the token rides in the first message.
- One extension connection at a time. A newly authenticated extension
  replaces the previous one (service workers restart at will). Any number of
  desktop connections can be open next to it. The CLI sends WS pings every ~20s
  to keep the service worker alive.
- Only `chrome-extension://`, `moz-extension://`, `safari-web-extension://`
  (or absent) `Origin` headers are accepted.

Enable with either file:

```yaml
# ~/.infer/daemon.yaml, the binding on its own
binding:
  enabled: true
  port: 52789
  token: <shared secret>
```

```yaml
# ~/.infer/browser_use.yaml, the binding together with browser use
enabled: true
backend: extension
extension:
  port: 52789
  token: <shared secret - infer init seeds one, and init --overwrite keeps it>
```

## Handshake

Client → CLI, first frame, within 5 seconds of connecting:

```json
{"type": "browser_hello", "token": "<shared secret>", "client": "extension", "extension_version": "1.9.2"}
```

- `client` names the kind of client: `extension`, `desktop`, `browser`, `tui` (`infer chat --daemon`),
  `cli` (`infer daemon` subcommands), `subagent-parent` or `daemon` (a peer daemon). Only `extension`, or
  an absent value, is the browser extension. Every other value is a client and never takes the
  extension's place.
- Any hello with a valid token is accepted.

CLI → client on success:

```json
{"type": "browser_hello_ack"}
```

On failure the CLI closes the socket with code `1008` (policy violation) and the reason as its text:
`not authenticated` for a token it does not accept, `no hello frame`, `malformed hello` or
`unexpected frame type`. A daemon still running with the token it started with refuses a client that read
a newer one, so `infer chat --daemon` then names the daemon's pid to stop.

The ack carries the host facts the daemon declares, such as `workspace`, `version` and `storage_id`
(see [Daemon to daemon](#daemon-to-daemon)). The frames are the AG-UI 1.0 ones: interrupts, run
`usage`, the one state object, `ACTIVITY_SNAPSHOT` and `run_agent_input`.

## Browser extension status

CLI → client, the state of the extension connection, sent to every client that
is not the extension: once when the client connects, and again whenever the
extension attaches or detaches. The frame for a client that just connected names
the state at that moment, so its first frame is always a status one:

```json
{"type": "browser_extension_status", "connected": true, "extension_version": "1.9.2", "protocol_version": 1}
```

- `connected` is whether an extension is attached right now.
  `extension_version` is the version the attached extension declared in its
  hello, and travels only while one is attached.
- `protocol_version` is this frame's own schema version (`1` today), independent
  of the handshake's, for clients to gate what they render or how they parse the
  frame.

There is deliberately no frame and no CUSTOM event for pausing or resuming
browser use: a client stops the run, which ends with outcome `cancelled`, and
continues with a new run on the thread.

## Browser commands (CLI → extension)

One shape, six actions. Only the fields relevant to the action are set.
`timeout_ms` is the per-action budget the extension must enforce.

A command that finds no extension attached fails with
`no browser extension connected on port <port>`, unless `extension.open` in
`browser_use.yaml` names a command: then the daemon runs it detached, waits
for the extension's hello until the command's deadline, and relays. The
computer image sets it to `chromium`, so the first browser command opens the
browser the extension is preloaded in.

Every action except `tabs` acts only on the **controlled tab**, the one the
extension opened for the agent: the first `navigate` creates it and the
others stick to it. There is deliberately no fallback to the user's focused
tab - a command without a controlled tab fails with the error
`no controlled tab: navigate to a page first`.

```json
{"type": "browser_command", "id": "<uuid>", "action": "navigate",   "url": "https://example.com", "timeout_ms": 30000}
{"type": "browser_command", "id": "<uuid>", "action": "click",      "selector": "button.submit", "timeout_ms": 30000}
{"type": "browser_command", "id": "<uuid>", "action": "type",       "selector": "input[name=q]", "text": "hello", "press_enter": true, "timeout_ms": 30000}
{"type": "browser_command", "id": "<uuid>", "action": "read",       "selector": "", "timeout_ms": 30000}
{"type": "browser_command", "id": "<uuid>", "action": "screenshot", "timeout_ms": 30000}
{"type": "browser_command", "id": "<uuid>", "action": "tabs",       "timeout_ms": 30000}
```

- `navigate`: open the URL in the controlled tab (`chrome.tabs.update`, or
  `chrome.tabs.create` when none exists). Only `http:` and `https:` URLs are
  accepted - every other scheme (`file:`, `chrome:`, `data:`, `javascript:`,
  custom ones) fails in `browser_result.error` with the error
  `navigate only accepts http and https URLs, not <scheme>`, because the
  extension holds `<all_urls>` and this scheme filter is what keeps
  model-driven navigation off local and privileged pages. The protocol has no tab id yet (additive
  later).
- `click`: `document.querySelector(selector).click()` semantics.
- `type`: replace the element's value with `text`, dispatch `input`/`change`,
  then a keyboard Enter when `press_enter` is true.
- `read`: `innerText` of the selector (empty selector means `body`). **Must
  redact secrets:** never return the `value` of `<input type="password">`,
  inputs whose `autocomplete` is `current-password`/`new-password`/
  `one-time-code`, or inputs whose name/id/aria-label matches
  `/pass|secret|token|otp|cvc|card/i` — substitute `"[redacted]"`. `innerText`
  already excludes input values. This rule binds any richer extraction.
- `screenshot`: capture the visible controlled tab
  (`chrome.tabs.captureVisibleTab`) and return it as base64 in the result's
  `image` field. Passwords render masked by the browser, so no extra redaction
  is required.
- `tabs`: enumerate the open tabs (`chrome.tabs.query`) and return them in
  the result's `tabs` array, flagging the active one. The action is opt-in:
  until the user enables **Let the agent list open tabs** under
  Options -> Orchestrator -> CLI Bridge, it fails with the error
  `the tabs action is off: enable "List open tabs" in Options -> Orchestrator -> CLI Bridge`.

Extension → CLI, exactly one result per command id:

```json
{"type": "browser_result", "id": "<uuid>", "url": "https://example.com/", "title": "Example", "content": "...", "events": [], "error": ""}
{"type": "browser_result", "id": "<uuid>", "image": "<base64>", "image_mime_type": "image/png", "url": "...", "title": "..."}
{"type": "browser_result", "id": "<uuid>", "tabs": [{"index": 0, "url": "...", "title": "...", "active": true}]}
```

- `error != ""` means the command failed. Other fields may be empty.
- `content` is only meaningful for `read`. `image`/`image_mime_type` for
  `screenshot`. `tabs` for `tabs`. `events` carries optional browser-initiated
  notices (console lines etc.) and may always be empty.
- `url`/`title` reflect the controlled tab after the action.

## Threads

A connection follows at most one thread at a time, because AG-UI events carry
no thread id outside `RUN_STARTED` / `RUN_FINISHED`. The desktop app opens one
connection per thread. The only frame the CLI sends on connect is the extension status frame, so a client must ask for a thread itself.

Client → CLI, start a new conversation in a project, or resume a stored one.
Both make the connection follow that thread:

```json
{"type": "new_session", "project_dir": "/abs/path/to/project", "model": "openai/gpt-4o", "mode": "standard"}
{"type": "resume_conversation", "project_dir": "/abs/path/to/project", "id": "<conversation id>"}
```

- `project_dir` is required and absolute. The thread's worker runs with it as
  its working dir, so the project's `.infer/` config, storage, skills and
  sandbox apply.
- Optional thread options override the project's config for this thread's
  worker. They apply when the worker launches, so they have no effect on a
  thread whose worker is already running:
  `model`, `mode` (`standard`, `plan`, `auto`, `auto-with-judge`),
  `system_prompt`, `custom_instructions`, `sandbox_directories` (array of
  paths added to the user's `sandbox.yaml` allowed list), `max_turns` and
  `subagent` (`{"parent": "<conversation id>", "depth": 1, "tools": [...]}`,
  set by a worker's Agent tool when the thread is a subagent it spawned).
- `agent` names a [Markdown agent](subagents.md) the thread runs as, looked
  up in the [agent locations](subagents.md#locations-and-precedence) of
  `<project_dir>` and the home dir. The daemon
  the thread is opened on resolves it before the worker launches, the same
  overlay a named subagent gets: the agent's body is the system prompt, a
  front-matter `model` replaces `model`, and
  `tools` / `disallowedTools` restrict the worker's tools. An empty, `inherit`
  or alias model keeps the thread's `model`, and `custom_instructions` still
  append. The agent resolves into `model`, `system_prompt`, `tools` and
  `disallowed_tools`, which a workspace relay and a teleport
  carry instead of the name. An unknown agent fails the open with a
  `RUN_ERROR` naming the available agents.
- `workspace` and `workspace_dir` place a thread whose conversation no lease
  places: the registered workspace that holds it and its source code there.
  A client sends them when it opens a session it listed on a remote
  workspace (`list_conversations` on a relayed thread). The daemon relays the
  thread there and never starts it locally, even when the workspace cannot
  be reached.
- `resume_conversation` requires `id`. A worker that resumes a long-idle
  conversation can roll it over to a new id, so resume with the last `threadId`
  you saw.

CLI → client, the thread's history as an AG-UI snapshot (empty for a new
session):

```json
{"type": "MESSAGES_SNAPSHOT", "messages": [{"id": "...", "role": "user", "content": "..."}]}
```

When the conversation made model requests, a `STATE_DELTA` follows at once with
the session's totals, so a client's meters show them before the next run. It
patches the same two state keys a run patches, `usage` with the cumulative token
list and `sessionStats` with the tool calls, cost and context window
`RUN_FINISHED.result` also carries, and a fresh conversation sends none:

```json
{"type": "STATE_DELTA", "delta": [
  {"op": "add", "path": "/sessionStats", "value": {"totalToolCalls": 7, "cost": 0.0412, "contextWindow": 128000}},
  {"op": "add", "path": "/usage", "value": [{"model": "openai/gpt-4o", "inputTokens": 4821, "outputTokens": 310, "cachedInputTokens": 3100}]}
]}
```

A client that rebuilds its view from the `MESSAGES_SNAPSHOT` must keep or
re-apply this state afterwards, since the delta arrives right behind it.

After that the client receives every event the thread's worker writes, one
bare [AG-UI](https://docs.ag-ui.com/) event per frame, in the same encoding as
`infer headless --format ag-ui` (see `docs/ag-ui-output.md`). Every client
following the thread receives the same frames. Each agent turn is one run:
`RUN_STARTED` with `threadId` set to the conversation id, then exactly one
`RUN_FINISHED` or `RUN_ERROR`. A stopped turn ends with `RUN_FINISHED` and
outcome `{"type": "cancelled"}`.

Client → CLI, start the thread's next run with a message (queued if the agent
is busy, exactly like typing in the TUI). `input` is an AG-UI `RunAgentInput`
whose `messages` holds the new messages only, since the worker owns the history:

```json
{
  "type": "run_agent_input",
  "input": {
    "threadId": "<conversation id>",
    "runId": "<uuid>",
    "messages": [{"id": "<uuid>", "role": "user", "content": [
      {"type": "text", "text": "please also check the docs page"},
      {"type": "image", "mimeType": "image/png", "data": "<base64>", "filename": "shot.png"}
    ]}]
  }
}
```

- `content` is a string or content parts. Each file part is saved to the
  project's tmp dir. PNG, JPEG, GIF and WebP images reach the model as image
  parts, and other files as a note naming the saved path. Files over 10 MiB are
  skipped.
- One frame is one control line, capped at 160 MiB to accommodate ten
  10 MiB attachments after base64 encoding. Oversized lines are discarded
  without closing the control channel.
- An input with no messages and no `resume` continues the thread after a
  stopped run, which is how a paused computer-use session resumes.
- A `#N` token in a text part, at the start or after whitespace, is expanded
  by the worker before the run: the issue's title, body and most recent
  comments replace the token, the way the chat TUI expands it. A failed
  fetch leaves the raw token in place.
- An `@<path>` token in a text part is expanded by the worker before the
  run, the way the chat TUI expands it: a text file is inlined as a fenced
  block, a Markdown file as its `## Summary` section when it has one, and an
  image becomes a note naming its path. A path that does not resolve to a
  readable file within the size limits stays in place as the raw token.

Client → CLI, stop the turn currently streaming (a no-op when nothing runs):

```json
{"type": "interrupt"}
```

When the CLI cannot route a frame (a relative `project_dir`, a `run_agent_input`
before any `new_session`, a worker that fails to start), it answers the sender
with a `RUN_ERROR` that has no `runId`. When a thread's worker exits mid-turn,
every client of the thread gets a `RUN_ERROR` carrying the open run's `runId`.
The next `run_agent_input` starts a new worker for the thread.

Client → CLI, stop a thread's worker at once, which is what a client sends
when it deletes the conversation instead of leaving the worker to idle out:

```json
{"type": "stop_thread", "project_dir": "/abs/path/to/project", "id": "<conversation id>"}
```

- Followers of the thread with a run open get a `RUN_ERROR` for it, exactly
  as when a worker exits mid-turn, and a thread with no running worker is
  left alone.
- When another workspace owns the session, the CLI deletes the session's
  runtime there (a Kubernetes `Orchestrator` with its volumes) and releases the
  lease, so the session continues from the CLI's own copy.
- When the session teleported home, the CLI deletes the runtime it left on the
  workspace it came from.

CLI → client, only the sender receives it:

```json
{"type": "thread_stopped", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "workspace": "k8s-dev"}
```

- `workspace` names the workspace whose runtime was deleted, and is
  absent when the session ran on the CLI itself. `error` replaces it when the
  runtime could not be deleted, and the lease then stays.

## Active threads

CLI → client, to every connected client whenever a thread opens or ends a run,
so a client that follows no thread can still see what streams elsewhere - the
desktop app runs its threads on its own connections:

```json
{"type": "thread_activity", "threads": [{"project_dir": "/abs/path/to/project", "conversation_id": "<uuid>"}]}
```

- `threads` names every thread with an open run, sorted, empty when none. The
  frame carries no AG-UI events and is advisory: a client that follows a thread
  ignores it, and one that follows nothing may offer a listed thread to the
  user and follow it with `resume_conversation` to mirror its stream.
- Clients that know nothing of this frame ignore it, per the unknown-type rule.

## Interrupts

A tool call that needs approval or an `AskUserQuestion` form suspends the run:
it ends with `RUN_FINISHED` whose `outcome` is `interrupt`. Every client of the
thread receives it:

```json
{"type": "RUN_FINISHED", "threadId": "<conversation id>", "runId": "<run>", "outcome": {"type": "interrupt", "interrupts": [
  {"id": "call_1", "reason": "tool_call", "toolCallId": "call_1"}
]}}
```

- `reason` is `tool_call` for an approval, with the `toolCallId` of the call
  and `metadata` naming it (`toolName`, `arguments`), plus a `message` with the
  approval's context when there is one. A `SandboxAccess` grant is never
  streamed as a tool call, so the interrupt is all a client sees of it.
- `reason` is `input_required` for a question, with a `responseSchema`
  describing the answer's `payload` and `metadata.questions` listing the
  questions.
- `reason` is `plan_approval` for a plan the agent asks to execute, with the
  plan in `metadata` (`planId`, `plan`). The answer's `payload` is
  `{"action": "accept" | "accept_standard" | "reject"}`, and an accepted plan
  runs as the next turn in a new conversation, whose id the `RUN_STARTED`
  that follows carries as `threadId`.

Client → CLI, the user's decision, as a `run_agent_input` carrying resume
entries and no messages:

```json
{"type": "run_agent_input", "input": {"resume": [{"interruptId": "call_1", "status": "resolved"}]}}
```

- `resolved` approves the call, `cancelled` declines it or dismisses the form.
  A question's answer travels in the entry's `payload`.
- A resume answers every open interrupt of the run. The daemon refuses one that
  misses an interrupt with a `RUN_ERROR` naming the missing ids.
- A client that starts following the thread while its run is suspended gets
  the suspended `RUN_FINISHED` again right after its `MESSAGES_SNAPSHOT`. A
  worker whose run waits on an open interrupt is kept for at least the
  5 minute approval timeout after its last client left, so a reattaching
  client can still answer.
- The first resume wins. The daemon drops the later ones for the same
  interrupts, and the thread's other clients learn the decision from the
  `RUN_STARTED` of the continuation run that follows, whose `STATE_SNAPSHOT`
  carries the interrupted run's state. That run writes the `TOOL_CALL_RESULT`
  for the same `toolCallId`.

## Conversations

Client → CLI, list a project's stored conversations (the same ones `infer`
resumes from, under `~/.infer/projects/<project-slug>/conversations`):

```json
{"type": "list_conversations", "project_dir": "/abs/path/to/project"}
```

CLI → client, newest-first (sorted by `updated_at` descending):

```json
{"type": "conversations", "conversations": [{"id": "<uuid>", "title": "...", "updated_at": "2026-08-16T12:00:00Z", "message_count": 12}]}
```

- `title` is the conversation's title (an auto-derived first-message preview
  until a better one is generated). `updated_at` is RFC 3339. `message_count`
  is the number of stored messages.
- `token_stats` (`request_count`, `total_input_tokens`, `total_output_tokens`, …)
  and `cost_stats` (`TotalCost`, `Currency`, …) carry the session's usage, the
  columns of the chat TUI's conversation picker.
- The list is capped at 50 conversations, the 50 most recently updated.
- The array is empty when the project runs without conversation persistence
  (`storage.enabled: false`).

## Session artifacts

Client → CLI, list the files a session saved under its artifacts dir
(`~/.infer/projects/<project-slug>/artifacts/<conversation id>/`), which is
what the chat TUI's `/artifacts` view and its `⬇ artifacts` indicator ask for:

```json
{"type": "list_artifacts", "project_dir": "/abs/path/to/project", "id": "<conversation id>"}
```

CLI → client, newest-first (sorted by `modified_at` descending):

```json
{"type": "artifacts", "id": "<conversation id>", "artifacts": [{"name": "20261028-202514.mp4", "size": 60416, "modified_at": "2026-10-28T20:25:18Z"}]}
```

Client → CLI, read one of them:

```json
{"type": "read_artifact", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "name": "20261028-202514.mp4"}
```

CLI → client:

```json
{"type": "artifact", "id": "<conversation id>", "name": "20261028-202514.mp4", "data": "<base64>"}
```

- Both run on the worker of the workspace that owns the session, so a session
  that teleported lists and reads the artifacts in its pod. The daemon relays
  them there like any other project-scoped request, resuming a suspended
  Orchestrator on the way, and an unreachable owner answers with a `RUN_ERROR`
  without a `runId`.
- Only the files directly under the session's artifacts dir are listed or read.
  `name` is one file name, so a path, `..` or an empty name is refused and a
  session that saved nothing yet lists as empty.
- `data` carries the whole file base64 encoded in one frame, capped at the
  owning daemon's `max_artifact_mb` (default 1024 MB), so a client must accept
  frames a third larger. A larger file answers `error` naming its size.
- `error` replaces the payload when the dir cannot be read or the file is
  missing.

Files cross the binding in both directions through two folders the CLI owns on
the computer the session runs on, both created on first use and kept apart from
the person's own downloads:

- `~/.infer/artifacts/downloads/`: files a client pushed onto the computer with
  `write_download` below.
- `~/.infer/artifacts/uploads/`: files the agent, or a person at the computer,
  stages for clients to pull. `list_artifacts` lists them next to the session's
  own artifacts and `read_artifact` reads one by name when the session's
  artifacts dir has no file of that name, so an agent hands a file over without
  saving it as a session artifact.

Client → CLI, write a file into the computer's downloads folder, which is what
the desktop app sends when a file is dropped onto an agent's computer tile:

```json
{"type": "write_download", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "name": "report.pdf", "data": "<base64>"}
```

CLI → client:

```json
{"type": "download_written", "id": "<conversation id>", "name": "report.pdf", "path": "/home/agent/.infer/artifacts/downloads/report.pdf", "size": 60416}
```

- Runs on the worker of the workspace that owns the session, relayed by the
  daemon like `read_artifact`, so a teleported session receives the file in its
  pod and an unreachable owner answers a `RUN_ERROR` without a `runId`.
- `name` is one file name, so a path, `..` or an empty name is refused. A name
  already present gets a `-2`, `-3`, ... suffix before its extension instead of
  overwriting, and the reply's `name` and `path` say where the file landed.
- `data` carries the whole file base64 encoded in one frame, capped at
  `max_download_mb` (default 10 MB). The daemon a client talks to refuses a
  larger file with `error` naming its size and the cap before relaying it
  anywhere, and the owning worker checks its own cap again. Every inbound frame
  is also capped at 64 MB, so a `max_download_mb` above 48 is cut by that limit.
- `error` replaces `path` and `size` when the name is refused, the file is over
  the cap or the folder cannot be written.

## Session screen

Client → CLI, the latest frame of the screen a session's worker streams
(`computer_use.screenshot.streaming_enabled`), which the web terminal's live
view polls through `GET /screen/?id=<conversation id>` on the same listener:

```json
{"type": "read_frame", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "have": "f-1"}
```

CLI → client:

```json
{"type": "frame", "id": "<conversation id>",
 "frame": {"id": "f-1", "timestamp": "2026-11-04T12:00:00Z", "data": "<base64>", "width": 1280, "height": 800, "format": "jpeg"}}
```

- `have` is optional: the `frame.id` of the frame the client already shows. When
  the latest frame is still that one, the reply is
  `{"type": "frame", "id": "<conversation id>", "unchanged": true}` with no
  `frame`. Without `have` the full frame is always sent.
- A screen that stands still keeps its frame: a capture that shows what the
  latest frame shows is not stored again, so the frame's `id` only changes
  when the picture does. `GET /screen/` serves that id as the `ETag` and
  answers `304 Not Modified` to a matching `If-None-Match`.
- The frame comes from the worker that runs the session, so it is the screen
  of the workspace the session teleported to, relayed by the daemon like
  `read_artifact`.
- With `project_dir` it runs only on the thread of the session `id` names,
  relaunching that session's worker when it is not running. A session that is
  not open there answers a `RUN_ERROR`, never another session's screen.
- `error` replaces `frame` when the worker streams no screen or captured
  nothing yet.
- While a person holds the screen the worker captures twice a second and once
  more right after each `screen_input`. A `read_frame` that follows an input
  waits up to a second for that capture, so its frame shows the input's effect.

The same listener takes the screen's take-over, for the web terminal's
**Take over**: `POST /screen/?id=<conversation id>` with the same bearer token
(the body also accepts `{"type": "screen_control", "project_dir": "...", "id": "...",
"action": "take_over" | "hand_back"}` and `{"type": "screen_input", "project_dir":
"...", "id": "...", "input": {...}}` in the `frame`-response shape of the panel):

```json
{"type": "screen_control", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "action": "take_over"}
```

CLI → client, one reply per request id:

```json
{"type": "screen_result", "id": "<request id>", "held": true}
```

A refusal carries its `error` and, when a caller matches the refusal itself, its stable `code`:

```json
{"type": "screen_result", "id": "<request id>", "held": true, "error": "unsupported screen input \"press\"", "code": "unsupported_input"}
```

- `take_over` claims the screen for the person - the second claim while it is
  held, from another tab or viewer, errors - and resolves as rejected the
  approval box the worker's `Computer` call parks on, so the person decides.
- `hand_back` releases the screen and queues the worker's continue message.
- `screen_input` carries one person input in the frame space the GET's image
  answers in: `{"kind": "move" | "click" | "double_click" | "mouse_down" |
  "mouse_up" | "scroll" | "type" | "key", "x", "y", "text", "combo", "button",
  "direction", "amount"}`. It drives the display directly - no approval, no
  judge and no conversation entry.
- `mouse_down` holds `button` down at `x`, `y` and `mouse_up` lets it go there,
  so a `mouse_down`, one or more `move` and a `mouse_up` drag. A button still
  down at the `hand_back` is released first.
- An input for a screen nobody holds errors, and the HTTP POST answers it with
  `409 Conflict`, so a stale tab cannot drive what it handed back.

## Project-scoped requests

`list_conversations`, `list_history`, `list_skills`, `list_shortcuts`,
`list_issues`, `list_files`, `list_tasks`, `cancel_task`, `list_models`,
`select_model`, `set_mode`, `select_agent`, `tool_request`, `completion_request`,
`list_artifacts`, `read_artifact`, `write_download` and `read_frame` carry an optional `project_dir`.
They run on the connection's thread when it is in that project, else on the
thread of the session `id` names when the daemon knows it, relaunching its
worker where the session lives, else on any running worker there, else on a
fresh worker started in that project, except `read_frame` (see
[Session screen](#session-screen)). Without `project_dir` they run on the
connection's thread. Their replies go to the requesting connection only.

## Notes

Client → CLI, keep text the client produced in the conversation of the connection's thread, such as the output of a
command it ran itself:

```json
{"type": "add_note", "content": "..."}
```

The frame has no reply and starts no run. The worker stores the content as an assistant entry, so the model sees it
on the next turn and the conversation keeps it. A thread with no running worker drops the note.

## Input history

The panel's arrow-up recall shares the CLI's input history, kept per project:
the daemon appends the text of every `run_agent_input` a person sent to the
same store the TUI's arrow-up navigation uses (trimmed, consecutive duplicates
skipped), and answers `list_history` from it itself, so a thread whose worker
runs on another workspace recalls the same list. Every client, the TUI, the
desktop app and the browser extension, reads and feeds this one store.

Client → CLI, list recent input history:

```json
{"type": "list_history", "project_dir": "/abs/path/to/project"}
```

CLI → client, the most recent entries, oldest first (empty when history
storage is unavailable. Capped at 1000 entries):

```json
{"type": "history", "history": ["fix the tests", "task check"]}
```

Multi-line entries round-trip with real newlines in the JSON strings.

## Skills

The panel offers a "/" autocomplete of the agent's skills. It asks the CLI for
the merged, scope-tagged list the CLI already resolves (project, `.agents`,
user, plugin, catalog), so the menu mirrors what the TUI offers.

Client → CLI, list the available skills:

```json
{"type": "list_skills", "project_dir": "/abs/path/to/project"}
```

CLI → client, the discovered skills (empty when skills are unavailable):

```json
{"type": "skills", "skills": [{"name": "tmux", "description": "...", "scope": "user"}]}
```

- `name` is the qualified skill name (`pluginName:skillName` for plugin skills).
- `scope` is one of `project`, `agents`, `user`, `plugin`, `catalog`. Name
  conflicts are already resolved by precedence, so each name appears once.
  Unknown scopes are ignored by the extension.

## Shortcuts

The chat TUI's "/" menu also lists the shortcut registry: the built-in
commands and the custom shortcuts defined in YAML. A client asks the CLI for
those entries and merges them with the skills of `list_skills` itself. Where
a skill and a registry entry share a name the TUI keeps the registry entry.

Client → CLI, list the shortcut registry:

```json
{"type": "list_shortcuts", "project_dir": "/abs/path/to/project"}
```

CLI → client, the registry's entries sorted by name:

```json
{"type": "shortcuts", "shortcuts": [{"name": "clear", "description": "Clear the conversation", "usage": "/clear", "kind": "command"}]}
```

- `name` is the entry's name without the leading "/".
- `kind` is `command` for a built-in and `shortcut` for a custom shortcut, the
  badge the TUI shows.
- The frame only lists. The worker does not run a `/<name>` it receives in a
  `run_agent_input` message, so a client runs what it offers: a snippet
  shortcut through `completion_request`, and anything else through its own
  command surface.

## GitHub issues

The panel offers a "#" autocomplete of the current project's GitHub issues,
the menu the chat TUI's input offers. It asks the CLI for the open issues the
GitHub issue service resolves for the worker's project dir. A `#N` token a
client sends in a `run_agent_input` message is expanded by the worker the
same way, so a daemon client types "#" exactly like the TUI.

Client → CLI, list the project's open issues:

```json
{"type": "list_issues", "project_dir": "/abs/path/to/project"}
```

CLI → client, the open issues, newest first (empty wherever the TUI's trigger
shows nothing - no git repo, no `gh`, no auth, or a failed `gh` call):

```json
{"type": "issues", "issues": [{"number": 57, "title": "Fix the flaky test", "state": "OPEN"}]}
```

- `number` and `title` are the issue's own, `state` is its GitHub state as
  the issue service's list returns it.
- The list is the service's recent-open-issues list, so its internal cap
  applies.

## Project files

The panel offers an "@" autocomplete of the current project's files, the menu
the chat TUI's input offers. An `@<path>` token a client sends in a
`run_agent_input` message is expanded by the worker the same way.

Client → CLI, list the project's files:

```json
{"type": "list_files", "project_dir": "/abs/path/to/project"}
```

CLI → client, the files the worker offers for `@<path>` expansion (empty when
the project dir cannot be walked):

```json
{"type": "files", "files": ["cmd/infer/main.go", "README.md", "~/.infer/config.yaml"]}
```

- Paths are relative to the worker's project dir, followed by the user's
  `~/.infer` files as `~/.infer/<path>`. Each is usable as-is after an "@".
- Hidden files, ignored directories and files over the expansion size limits
  are left out, as in the TUI's menu.

## Background jobs

A worker's shells, subagents, recordings and A2A tasks live in that worker, so a
client lists and stops them there. Follow the session first, since these frames
answer for the worker they reach.

Client → CLI, list the jobs:

```json
{"type": "list_tasks", "project_dir": "/abs/path/to/project", "id": "<conversation id>"}
```

CLI → client, the running and recently finished jobs:

```json
{"type": "tasks", "tasks": [{"id": "shell-1", "kind": "shell", "label": "shell-1", "detail": "go build ./...", "status": "running", "started_at": "2026-11-06T10:00:00Z"}]}
```

- `status` is `running`, `completed` or `failed`.
- A finished job also has `completed_at` and `output`. A subagent has its
  `session_id`, and `stats` once it ends.

Client → CLI, stop a job:

```json
{"type": "cancel_task", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "task_id": "shell-1"}
```

CLI → client, once the job was told to stop. `error` says why it could not be:

```json
{"type": "task_cancelled", "task_id": "shell-1"}
```

The job ends a moment later, so list the jobs again to see it finished.

## Models

The extension offers model pickers (e.g. the default model when installing the
task workflow). It asks the CLI for the models the CLI itself is configured
with, so the extension never hardcodes a model list.

Client → CLI:

```json
{"type": "list_models", "project_dir": "/abs/path/to/project"}
```

CLI → client, the configured model ids (empty when unavailable):

```json
{"type": "models", "models": ["anthropic/claude-sonnet-4-5", "ollama_cloud/deepseek-v4"], "current": "anthropic/claude-sonnet-4-5"}
```

- Each entry is a `provider/model` id exactly as the CLI would accept it.
- The first entry is the CLI's default model.
- `catalog`, when the worker fetched the gateway's models, holds their gateway
  entries (`id`, `context_window`, `pricing`, `modalities`), the details the
  chat TUI's model picker shows.

Client → CLI, switch the thread's model for its next turns (same effect as
`/model` in the TUI). The CLI answers with a fresh `models` frame, where
`current` shows whether the switch took effect, followed by a `mode` frame.
A thread whose `agent` pins a model keeps it, and `current` still reports it:

```json
{"type": "select_model", "model": "openai/gpt-4o"}
```

## Main agent

Client → CLI, switch the Markdown agent the thread runs as for its next
turns, keeping its conversation (the agent dropdown under the chat TUI's
input). The daemon resolves the agent from the thread's project and the user's
agent dirs, then the built-ins, and hands the worker its instructions, model
and tool policy, so a worker on another workspace needs no agent file:

```json
{"type": "select_agent", "agent": "explore", "project_dir": "/abs/path/to/project"}
```

CLI → client, the agent the thread runs as afterwards and its model:

```json
{"type": "agent", "agent": "explore", "model": "openai/gpt-4o"}
```

- `error != ""` means the thread kept its agent: an unknown agent, a missing
  `agent`, or a turn still running. `agent` then names the one it runs as.
- The worker keeps its system prompt and tool definitions, so the prompt cache
  holds. The agent's instructions are appended to the conversation once, and a
  call to a tool it may not use is refused when it runs.
- Selecting the agent the conversation already runs as appends nothing, so a
  client may send it again after it reconnects.

## Completions

A client can ask the thread's model one question outside any run, the way the
chat TUI's snippet shortcuts (`/git commit`) do in a daemon chat. The worker
answers with its own gateway and model, so the call runs wherever the session
runs, a remote workspace included.

Client → CLI:

```json
{"type": "completion_request", "project_dir": "/abs/path/to/project", "id": "<uuid>", "model": "openai/gpt-4o", "prompt": "...", "max_tokens": 1000}
```

CLI → client, exactly one result per request id:

```json
{"type": "completion_result", "id": "<uuid>", "content": "...", "reasoning": "", "error": ""}
```

- `model` is optional. Without it the call runs on the thread's current model.
  `system` and `max_tokens` are optional too.
- `content` is the answer. A reasoning model that put its whole answer in its
  reasoning leaves `content` empty and the answer in `reasoning`.
- `error != ""` means the call failed. The result is matched by `id`, so
  concurrent requests each get their own.

## Agent mode

The panel can toggle the thread's agent mode (the same state as the TUI's
shift+tab cycle. It also governs `tool_request` approvals). Modes travel as
their canonical keys: `standard`, `plan`, `auto`, `auto-with-judge`.

CLI → client, after every `set_mode` and `select_model`:

```json
{"type": "mode", "mode": "standard"}
```

Client → CLI, switch the mode. Unknown values are ignored. The CLI answers
with a fresh `mode` frame either way:

```json
{"type": "set_mode", "mode": "auto"}
```

## Artifacts (generated images)

Chat text can reference files the agent saved under the artifacts dir
(`~/.infer/projects/<project-slug>/artifacts/<...>`, e.g. `ImageGeneration`
output). An MV3 extension cannot load a local file path in `<img>`, so it
rewrites a markdown image whose URL contains
`/.infer/projects/<project-slug>/artifacts/<relative-path>` onto this route and
renders it inline:

```text
GET http://127.0.0.1:<port>/artifacts/<project-slug>/<relative-path>
```

The daemon serves the file read-only from that project's artifacts dir. The
route is unauthenticated, because a browser `<img>` tag cannot send the token,
but it rides the binding's loopback listener and answers only from inside
`~/.infer/projects/<project-slug>/artifacts/`: a slug that is not a single
local path segment, or a relative path that does not stay under the artifacts
dir (`filepath.IsLocal`), answers 404, as do missing files and directories.
Listing a session's artifacts, or reading one from the workspace that owns the
session, goes over the authenticated socket instead, see
[Session artifacts](#session-artifacts).

## Tool approvals

An agent tool call that needs approval suspends the run as an interrupt (see
[Interrupts](#interrupts)). A panel `tool_request` runs outside any run, so its
approval is the one CUSTOM event left, the extension point AG-UI keeps for what
the protocol has no event for.

CLI → client, only the requesting client receives it:

```json
{
  "type": "CUSTOM",
  "name": "approval_request",
  "value": {"type": "approval_request", "tool_name": "Bash", "tool_args": "{\"command\":\"rm -rf ...\"}", "tool_call_id": "<request id>"}
}
```

- `tool_args` is the raw tool-call arguments JSON string (may be empty).

Client → CLI, the user's decision:

```json
{"type": "approval_response", "tool_call_id": "<request id>", "approved": true}
```

- `approved: false` rejects. The panel reads only `tool_call_id` and `approved`,
  so a `scope` field is ignored: an approval decides the call it names and
  nothing else.
- The first answer wins. Later answers for the same `tool_call_id` are
  ignored. The other clients of the thread that saw the request receive
  `{"type": "CUSTOM", "name": "approval_resolved", "value": {"tool_call_id": "<request id>"}}`.

## Tool calls (client → CLI)

A client can invoke any of the CLI's tools (see `docs/tools-reference.md`)
through the binding. The CLI routes each request through its **normal tool
execution pipeline** — the same permissions, allowlists, and approval flow as a
tool call made by the agent. The protocol stays generic: new capabilities need
no new frame types.

Client → CLI:

```json
{"type": "tool_request", "project_dir": "/abs/path/to/project", "id": "<uuid>", "tool_name": "Bash", "tool_args": "{\"command\":\"gh api user\"}"}
```

CLI → client, exactly one result per request id:

```json
{"type": "tool_result", "id": "<uuid>", "success": true, "output": "...", "error": ""}
```

- `tool_name`/`tool_args` use the same vocabulary as `approval_request`:
  `tool_args` is the raw tool-arguments JSON string.
- The approval flow applies: a CUSTOM `approval_request` whose `tool_call_id`
  is the request `id` may precede the result (see [Tool approvals](#tool-approvals)).
  A denial produces `{"success": false, "error": ...}` — never a dropped id.
- `success: false` / `error != ""` means failure. For `Bash`, `output` is the
  combined stdout/stderr. A non-zero exit sets `success: false` with `output`
  still populated.
- An unknown `tool_name` yields one failed result, not a closed socket.
- The client enforces its own timeout and MUST ignore a late `tool_result`
  with an unknown id. If the socket drops before the result, the CLI drops it —
  no queuing or replay.
- Primary consumer: the extension performs all GitHub API access as `Bash`
  requests running `gh api ...` with the user's own `gh` auth. Allowlisting
  `gh api` in the CLI's bash-allow configuration avoids an approval prompt per
  call.

## Rooms

A room is a named group of agents in one project. The daemon routes each post, delivers it to the members it
reaches, logs their answers, and streams the room to its followers. See [Rooms](rooms.md).

Client → CLI, answered with `rooms` to the requesting client only:

```json
{"type": "list_rooms"}
```

```json
{
  "type": "rooms",
  "rooms": [
    {
      "name": "release",
      "project": "/Users/me/Repositories/app",
      "members": [
        {"agent": "tester", "session_id": "room-release-tester", "activity": "idle"},
        {"agent": "writer", "session_id": "room-release-writer", "activity": "running"}
      ]
    }
  ]
}
```

Client → CLI, answered with the room's `room_snapshot`, after which the client gets every `room_post` and
`room_activity` of the room until it sends `leave_room` or disconnects:

```json
{"type": "follow_room", "room": "release"}
```

```json
{"type": "room_snapshot", "room": {"name": "release", "project": "/Users/me/Repositories/app", "mode": "standard", "members": []}, "posts": []}
```

```json
{
  "type": "room_post",
  "room": "release",
  "post": {
    "id": "6f1c...",
    "author": "user",
    "text": "@tester run the suite",
    "mentions": ["tester"],
    "routes": [{"member": "tester", "probability": 1}],
    "time": "2026-11-23T10:30:00Z"
  }
}
```

```json
{"type": "room_activity", "room": "release", "member": "tester", "activity": "waiting", "mode": "standard"}
```

Client → CLI, entering a room as the user. `join_room` follows the room exactly like `follow_room`. The first
time the user ever enters it, the daemon also logs a join, which the room's first `max_members` members answer
with a welcome. A reconnect sends `follow_room`, which never welcomes:

```json
{"type": "join_room", "room": "release"}
```

```json
{"type": "room_post", "room": "release", "post": {"id": "9a2e...", "author": "user", "kind": "join", "text": "joined #release", "time": "2026-11-23T10:29:00Z"}}
```

Client → CLI, posting as the user. The daemon routes and logs the post, streams it to the followers, and
answers the poster with `room_posted`, the logged post plus the notices for its author:

```json
{"type": "post_room", "room": "release", "text": "@tester run the suite"}
```

```json
{
  "type": "room_posted",
  "room": "release",
  "post": {"id": "6f1c...", "author": "user", "text": "@tester run the suite", "routes": [{"member": "tester", "probability": 1}]},
  "notices": []
}
```

Client → CLI, emptying the room's log. Every follower of the room, and the client that cleared it, gets
`room_cleared`. A client showing the room empties it:

```json
{"type": "clear_room", "room": "release"}
```

```json
{"type": "room_cleared", "room": "release"}
```

A member whose run waits on a tool call, such as one the judge rejected and the member escalated, posts the
call to its room. The `text` is the note the call came with: the judge's reason and the member's justification:

```json
{
  "type": "room_post",
  "room": "release",
  "post": {
    "id": "b41d...",
    "author": "tester",
    "kind": "approval",
    "text": "Rejected by judge: tests were not asked for\nNeeded for: finding why main is red\nBecause: the suite shows which test fails",
    "approval": {"id": "call_7-escalation", "tool": "Bash", "arguments": "{\"command\":\"go test ./...\"}"},
    "time": "2026-11-23T10:31:00Z"
  }
}
```

Client → CLI, deciding that call as the user, `approve` or `reject`. The member's run continues with the
decision, the room logs a `decision` post naming the call, and the client that decided gets
`room_approval_decided`. Only the first decision counts. A later one, or one for a call that no longer waits,
answers `RUN_ERROR`:

```json
{"type": "decide_room_approval", "room": "release", "member": "tester", "tool_call_id": "call_7-escalation", "decision": "approve"}
```

```json
{"type": "room_approval_decided", "room": "release", "member": "tester", "tool_call_id": "call_7-escalation", "decision": "approve"}
```

```json
{
  "type": "room_post",
  "room": "release",
  "post": {
    "id": "0c9f...",
    "author": "room",
    "kind": "decision",
    "text": "You approved tester's Bash call.",
    "approval": {"id": "call_7-escalation", "tool": "Bash", "arguments": "{\"command\":\"go test ./...\"}", "decision": "approve"},
    "time": "2026-11-23T10:32:00Z"
  }
}
```

Client → CLI, stopping the members at work in a room: every one, or the one `member` names. Each stopped
member's run is interrupted, it drops the posts it held and goes idle, and the room notes `<member> was
stopped.` A call it was waiting on closes with a `decision` post. The answer, `room_stopped`, names who was
stopped, nobody when nobody was at work. A `member` outside the room answers `RUN_ERROR`:

```json
{"type": "stop_room", "room": "release", "member": "tester"}
```

```json
{"type": "room_stopped", "room": "release", "members": ["tester"]}
```

Client → CLI, stopping the follow. Nothing answers it:

```json
{"type": "leave_room", "room": "release"}
```

- `author` is `user` for a post a client wrote, the member's agent for its answer or its call waiting for
  approval, and `room` for the room's own notes, such as a decision or a member waiting on a question in its
  own chat.
- `activity` is `running` while a member runs a turn, `waiting` while its run waits on an approval or a
  question, and `idle` otherwise.
- `role` on a member is the job title its agent file names, such as `tester`, absent when it names none. A
  client shows it after the name, `jeff (tester)`.
- `mode` is the agent mode the room runs its members in, from the room's `mode` in `rooms.yaml`: on the
  snapshot as the room has it when followed, and on `room_activity` as the member's turn runs in it. The
  daemon reads `rooms.yaml` again for every turn, so a client shows the mode it last got.
- `kind` is `join` for the user's first entry into a room, `approval` for a member's call waiting for the user,
  `decision` for the room's line that closes one, and absent for a message. An approval is open until a
  `decision` post with the same `approval.id` follows it. A call decided in the member's own chat, or one
  whose run ended first, is closed with a `decision` post without `approval.decision`.
- `usage` on a post is what it cost, `tokens` in and out and their `cost`: routing a post of the user's through
  the decision model, its input tokens with no `cost`, and for a member's answer, or the room's note that it
  passed a post on, what the member's turn spent, from the `runTokens` and `runCost` of its worker's
  `RUN_FINISHED`. A turn that failed ends on `RUN_ERROR`, which reports no spend, so its note has no `usage`.
  It is absent when the post cost nothing, such as a ping. A room's total is the `usage` of every post in its
  log, so a cleared room starts over. `cost` stays `0` for a model without a price.
- `routes` is empty for a post that reached nobody. `probability` is `1` for a pinged member, every member of
  an `@all` post included, and the decision model's answer otherwise. For a post that pings nobody, `routes`
  are the members it is offered to in turn, best first. Only the first gets it, and the next only after the
  one before replied `PASS`, which the room notes.
- A member's post carries `mentions` and `routes` too when it pings other members, who get it as their next
  turn, and `hop`, how many member turns lie between the user's post and it. A chain of such hand-overs
  stops at `rooms.router.max_hops`, which the room notes.
- An unknown room, an empty post or a log that cannot be read answers `RUN_ERROR` with a `message`.
- A member's session is an ordinary thread: follow `room-<room>-<agent>` with `resume_conversation` to watch
  the member work, answer its question, or decide its approval there instead of in the room.

## Workspaces

A workspace is where a session's agent runs: this daemon, a standalone daemon reachable over TLS, or a
Kubernetes `Orchestrator` per session. `~/.infer/daemon.yaml` registers them by name, see
[infer daemon](daemon.md#workspaces-and-teleports).

Client → CLI:

```json
{"type": "list_workspaces"}
```

CLI → client, only the requesting client receives it:

```json
{
  "type": "workspaces",
  "workspaces": [
    {"name": "laptop", "kind": "local", "reachable": true, "capabilities": {"version": "0.238.0", "storage": "jsonl"}},
    {"name": "k8s-dev", "kind": "kubernetes", "reachable": false, "error": "the Inference Gateway operator is not installed ..."}
  ]
}
```

- The local workspace comes first. An unreachable workspace is reported with its `error`, never hidden.
- `capabilities` is what the workspace declared about itself: version, storage id, orchestrator count, image, auth.

## Teleports

A teleport sends a session to another workspace. The source daemon quiesces the thread's worker, packs a
checkpoint and streams it to the target's daemon, the target restores it and claims the session's lease,
and the source tells the thread's clients where the session lives now. The checkpoint carries the
conversation unless both daemons share one storage backend, the interrupts the last run was suspended
on, a git bundle of `HEAD` with the credential-free `origin` URL and a patch of the uncommitted and
untracked changes (minus what `sandbox.yaml` denies), the listed extra files, the voice samples library
when the workspace sets `forward_voice_samples`, and the workspace's `forward_env` values sealed to the
target's certificate. A teleport happens between turns: an open run
is interrupted first.

Client → CLI:

```json
{
  "type": "teleport_session",
  "teleport_id": "<uuid>",
  "project_dir": "/abs/path/to/project",
  "id": "<conversation id>",
  "target": "k8s-dev",
  "files": ["build/out.bin"]
}
```

CLI → client, only the requesting client receives it, once per stage:

```json
{"type": "teleport_progress", "teleport_id": "<uuid>", "stage": "provisioning"}
```

- `stage` is one of `provisioning`, `checkpointing`, `restoring`, `ready` and `failed`. A `failed` stage
  carries `message` and leaves the session on the source with its lease intact.
- `teleport_id` is the client's idempotency key: a retry with the same id after `ready` answers `ready`
  at once and teleports nothing twice.
- A session another live workspace owns is refused with `failed`, unless `target` names the daemon it
  left, which brings it back (see [Daemon to daemon](#daemon-to-daemon)).
- `files` are extra files relative to the project that travel although git does not track them. A file
  outside the project, or one `sandbox.yaml` denies, fails the teleport.

```json
{"type": "teleport_cancel", "teleport_id": "<uuid>"}
```

Cancels a teleport before `ready`. The session stays on the source, which relaunches its worker on the
next frame.

CLI → the requesting client and every client of the thread, after `ready`:

```json
{
  "type": "session_teleported",
  "session": {"project_dir": "/abs/path/to/project", "conversation_id": "<conversation id>", "slug": "project"},
  "workspace": "k8s-dev",
  "addr": "",
  "workspace_dir": "/workspace/project/<conversation id>",
  "cancelled_interrupts": [{"id": "<interrupt id>", "reason": "tool_call", "toolCallId": "<tool call id>"}]
}
```

- Clients keep using `resume_conversation` with their own `project_dir`: the source daemon relays the
  thread to the owning workspace's daemon and rewrites `project_dir` to `workspace_dir` on the way. Killing
  the source daemon after `ready` does not touch the target.
- `addr` is the target's binding when a client can dial it directly (a daemon-kind workspace), with
  `project_dir` set to `workspace_dir`. It is empty for a Kubernetes workspace reached through a port-forward.
- `cancelled_interrupts` are the interrupts the suspended run was waiting on, as its `RUN_FINISHED`
  listed them. The target's worker closes the matching tool calls as cancelled, so the client tells the
  user and sends the next `run_agent_input` without a `resume`.

### Daemon to daemon

A daemon dials another daemon's binding with `client: "daemon"` and a `workspace` hello field naming
itself. The ack carries `workspace`, `version` and `storage_id`, so the dialer checks it reached the
workspace it meant and whether the two share a storage backend. The checkpoint streams as
`teleport_chunk` frames of at most 4 MiB and is closed by `teleport_import`:

```json
{"type": "teleport_chunk", "teleport_id": "<uuid>", "seq": 0, "data": "<base64>"}
{"type": "teleport_import", "teleport_id": "<uuid>", "workspace": "k8s-dev", "chunks": 3, "sha256": "<hex>"}
{"type": "teleport_imported", "teleport_id": "<uuid>", "ok": true, "workspace_dir": "/workspace/project/<conversation id>"}
```

The target validates the checkpoint (schema version, digest, the patch applies cleanly) before it
restores the repository, imports the conversation through a worker there and claims the lease. The source
then sends `resume_conversation` on the same connection and reports `ready` only when the
`MESSAGES_SNAPSHOT` renders to the checkpoint's digest. `teleport_abort` with the `teleport_id` undoes an
import whose verification failed. A daemon accepts these frames only from connections of kind `daemon`
and only when `workspace` names itself.

A session comes back the other way over a connection the daemon it left opens to its owner. That daemon
sends `teleport_return` with the workspace dir its lease names, the owner answers `teleport_returning` at once,
quiesces the worker, then streams the checkpoint back as `teleport_chunk` frames closed by `teleport_import`
naming the requester. The checkpoint always carries the conversation. Once the repository landed, the lease
teleported and the conversation imported, the requester sends `teleport_returned` and the owner releases its row.
An owner packs only a workspace dir under its own projects root and refuses a session another workspace owns.

```json
{
  "type": "teleport_return", "teleport_id": "<uuid>", "id": "<conversation id>",
  "workspace_dir": "/workspace/project/<conversation id>", "workspace": "laptop"
}
{"type": "teleport_returning", "teleport_id": "<uuid>", "id": "<conversation id>"}
{"type": "teleport_returned", "teleport_id": "<uuid>"}
```

### A2A peer endpoint

A workspace whose entry names `protocol: a2a` carries this same daemon-to-daemon frame vocabulary over
A2A 1.0 JSON-RPC instead of the WebSocket. Its binding serves `POST /a2a` on the same listener, behind the
same auth (the bearer token or a client certificate the listener verified), and the daemon at the far
end speaks the frames of [Daemon to daemon](#daemon-to-daemon) unchanged.

- `GET /a2a` is the agent card of the peer endpoint, an A2A 1.0 card naming its version and interface.
- `SendStreamingMessage` binds one exchange: the reply is a server-sent events stream whose first event
  announces the host (workspace, version, storage id, the ack's facts) and whose further events carry
  one frame each as a text part of an A2A message. The stream stays open for the exchange's life.
- `SendMessage` puts one frame on the exchange the message's `contextId` names, and answers with a
  completed task. Frames the frame handling produces ride the stream, never the reply.

A dial into an endpoint that serves nothing over a2a fails before the exchange can carry anything, so a
workspace that cannot serve its chosen protocol fails a teleport at the provisioning stage, before it
creates anything.

### Conversation export and import

Workers answer two panel frames the daemon uses to teleport a conversation between storage backends, since the
worker runs in the project dir whose storage layout the conversation lives in:

```json
{"type": "export_conversation", "project_dir": "/abs/path/to/project", "id": "<conversation id>"}
{"type": "conversation_export", "id": "<conversation id>", "entries": [...], "metadata": {...}, "message_count": 4, "digest": "<hex>"}
{"type": "import_conversation", "project_dir": "/workspace/project/<conversation id>", "id": "<conversation id>", "entries": [...], "metadata": {...}}
{"type": "conversation_imported", "id": "<conversation id>", "message_count": 4, "digest": "<hex>"}
```

- `digest` fingerprints the `MESSAGES_SNAPSHOT` the entries render to, without message ids, so two daemons
  agree a restored conversation matches.
- A worker without conversation storage answers with `error` set.

### Conversation rewind

A client that resends a prompt first asks the session's worker to drop that prompt and everything after it,
the way the chat TUI's message history does. The worker owns the conversation, so this is the only way a
client takes messages out of it:

```json
{"type": "rewind_conversation", "project_dir": "/abs/path/to/project", "id": "<conversation id>", "content": "<the prompt's text>", "occurrence": 1}
{"type": "conversation_rewound", "id": "<conversation id>", "messages": [...]}
{"type": "conversation_rewound", "id": "<conversation id>", "messages": null, "error": "the conversation has no such prompt"}
```

- The prompt is named by its text as a `MESSAGES_SNAPSHOT` renders it, because the ids of a snapshot's
  messages do not outlive the snapshot. `occurrence` picks among the times the user sent that text, counted
  from the newest: `1`, or none, is the last time and `2` the time before.
- `messages` is the conversation that is left, in the shape of a `MESSAGES_SNAPSHOT`. The client sends the
  prompt again as an ordinary `run_agent_input`.
- The frame runs only on the session it names. A session that is not open answers with a `RUN_ERROR`, and
  no other session of the project takes it.
- A worker that is running a turn, or has one queued, leaves the conversation as it was and answers with
  `error` set. So does one whose conversation has no such prompt.
- A rewind does not close the interrupts the last run left open. They stay open until the next run starts,
  so a client that starts following the thread before then still gets the suspended `RUN_FINISHED`.
- The deletion is permanent, as it is in the TUI.

## Extension-side checklist

- WS client in the background service worker. Port + token from the options
  page storage. Reconnect with backoff.
- `tabs` + `scripting` permissions and matching host permissions for the
  controlled tab. `screenshot` additionally needs `activeTab`/host permission
  for `chrome.tabs.captureVisibleTab`.
- `read` must redact secret input values before returning (see the `read`
  action above). `screenshot` must not click-to-reveal masked fields.
- Known ceiling: `chrome.scripting`-synthesized clicks/keys are untrusted
  events some sites ignore, and there is no coordinate-click action for the same
  reason. The upgrade path is `chrome.debugger` (CDP `Input.dispatch*`), which
  changes extension permissions, not this protocol.
