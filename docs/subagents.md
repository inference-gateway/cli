# Markdown Subagents

[← Back to README](../README.md)

Subagents can be defined as Markdown files with YAML frontmatter, the same
format Claude Code (`.claude/agents/*.md`) and Gemini CLI
(`.gemini/agents/*.md`) use. An existing agent file from either tool can be
copied into `.infer/agents/` unchanged. The frontmatter sets the agent's name,
when to use it, its model and which tools it may use. The Markdown body is its
system prompt.

Markdown agents are reusable presets for the `Agent` tool's arguments: the
main agent delegates work to them by name instead of spelling out a system
prompt each time. They are separate from `.infer/agents.yaml`, the A2A agent
registry - see [A2A Agents](agents-configuration.md) for that. Both listing
surfaces show the two kinds grouped: `infer agents list` renders the A2A
agents first, then the Markdown presets, and the `/agents` view in the TUI
does the same in one view.

## Table of Contents

- [Format](#format)
- [Locations and Precedence](#locations-and-precedence)
- [Built-in Agents](#built-in-agents)
- [Switching the Main Agent](#switching-the-main-agent)
- [Tools Allowlist](#tools-allowlist)
- [MCP Servers](#mcp-servers)
- [Model](#model)
- [Headless Subagents](#headless-subagents)
- [Teams](#teams)
- [Interactive Subagents](#interactive-subagents)
- [Run Stats](#run-stats)
- [Compatibility Notes](#compatibility-notes)
- [Limitations](#limitations)

---

## Format

```markdown
---
name: code-reviewer
description: Reviews a diff for correctness bugs. Use after making code changes.
model: deepseek/deepseek-v4-pro
tools: Read, Grep, Tree
---

You are a senior reviewer. Read the changed files and report findings as a
numbered list ordered by severity.
```

- `name` (required): identifier the main agent passes as the `Agent` tool's `agent` argument. Lowercase letters, digits,
  `-` and `_`, at most 64 characters. It does not have to match the file name.
- `description` (required): shown to the main agent so it knows when to delegate.
- `role` (optional): the agent's job title in a few words, `tester` or `code reviewer`, at most 40 characters.
  Wherever agents are listed, the room header, the `@` menu, `/agents`, the agent picker, the Agent tool's
  catalog, it follows the name as `jeff (tester)`, so a person name says what the agent does. Many agents
  may share a role. `infer agents create <name> --role <role>` writes an agent from the role's template,
  see [Creating an agent](#creating-an-agent).
- `model` (optional): `provider/model`, or `inherit` to use the parent's model. See [Model](#model).
- `tools` (optional): tools the subagent may use. See [Tools Allowlist](#tools-allowlist).
- `disallowedTools` (optional): tools removed from the resolved list. Same format as `tools`.
- `mcpServers` (optional): names of the MCP servers the subagent brings up. See [MCP Servers](#mcp-servers).
- `workspace` (optional): the computer the agent runs on, a workspace from `daemon.yaml`. See
  [Teammates on Other Computers](#teammates-on-other-computers).

Any other frontmatter key (`color`, `temperature`, `max_turns`, `maxTurns`,
`permissionMode`, ...) is accepted and ignored, so agent files written for
other orchestrators load unchanged.

The file is loaded once per session. Files with broken frontmatter, a missing
or invalid `name`/`description`, or a `tools` list that resolves to no known
tool are skipped with a warning naming the file and the reason. An invalid
file never fails startup.

## Creating an agent

```bash
infer agents create jeff --role tester --emoji 🧪 --workspace ubuntu-desktop
```

writes `~/.infer/agents/jeff.md` (`--project` writes `.infer/agents/jeff.md`) from the template of its
role. `tester`, `reviewer`, `writer` and `researcher` have one of their own, picked by the role or its last
word, so `code reviewer` starts from the reviewer's, and every other role starts from the default. Each
template carries a description and a body in one shape: who the agent is, its rules, how it works and how it
reports. `--description`, `--model` and `--tools` fill the other frontmatter keys, and an existing file is
kept unless `--force`. The desktop reads the same file, so an agent created here shows up there.

The name may be left out: `infer agents create --role accountant` draws a short, common first name that no
agent file has yet, and asks for one only when the whole list is taken. `--suggest` asks the model
(`--model`, else `agent.model`, else the first model the gateway serves) for a one-line description and
markdown instructions written for that name and role, in the template's own shape (who the agent is, its
rules, how it works, how it reports), and writes them in place of the template's, while an explicit
`--description` still wins. `infer agents suggest [--role <role>] [--name <name>]` proposes the
same values without writing a file - alone it only draws a name and asks no model - and `--format json`
answers `{name, description, instructions}` for a script or the desktop's agent editor. With
`--instructions <text>` the model revises the agent's current instructions instead of writing new ones: every
rule you wrote stays, in your words.

Every write that replaces an agent's file - `create --force`, a revert, the desktop's editor - keeps the
version it replaced under `<agents dir>/.revisions/<name>/`, the last 20. `infer agents revisions <name>`
lists them, newest first, and `infer agents revert <name> [revision]` writes one back, keeping the file it
replaces as a revision of its own.

In the chat, `/agent-creator <context>` does the same as a conversation: the built-in
[skill](skills.md#built-in-skills) asks where the agent lives, what it does and when to delegate to it, its
role and name, drafts the description and instructions from your answers and runs `infer agents create`
once you approve.

## Locations and Precedence

Agent definitions are looked up in this order - first match wins on a name
collision:

1. **Project**: `.infer/agents/<name>.md`
2. **Project, open standard**: `.agents/agents/<name>.md`
3. **User-global**: `~/.infer/agents/<name>.md`
4. **User-global, open standard**: `~/.agents/agents/<name>.md`

This is the layout skills and custom tools use. A project can therefore
override a personal agent with the same name, the same way project skills
override user skills. Commit `.infer/agents/` or `.agents/agents/` with your
project to share its agents - the home dirs stay personal.

## Built-in Agents

The CLI ships four agents embedded in the binary. They are the last place a
name is looked up, after the four directories above, so a file of the same
name in any of them shadows a built-in. On `infer init` they are also seeded
into `~/.infer/agents/` - only if absent - so you edit them like an agent you
wrote yourself. `infer agents list` and `/agents` show an agent with the
source `built-in` until it is seeded, and `user` after that.

- **`main`** - the default main agent. Every chat runs as it unless you pick
  another, and its body is the default system prompt.
- **`explore`** - a read-only search agent (`Read`, `Grep`, `Tree`,
  `WebFetch`, `WebSearch`). It answers a question by reading and reports
  what it found with file:line references. In plan mode the main agent fans
  out `explore` agents instead of reading serially.
- **`plan`** - a read-only planning agent. It studies the code a change
  touches and returns a step-by-step plan with the files to touch, the risks
  and how to verify it.
- **`general-purpose`** - a read-write agent for multi-step tasks that carry
  a well-scoped change end to end.

To change the default system prompt, edit `~/.infer/agents/main.md`, or add a
project `.infer/agents/main.md` for one repository. A non-empty
`prompts.agent.system_prompt` in `prompts.yaml` (or
`INFER_PROMPTS_AGENT_SYSTEM_PROMPT`) still overrides the main agent. A
`prompts.yaml` that `infer init` seeded before built-in agents existed holds
the previous default text there - delete that key, or run
`infer init --overwrite`, to use `main.md`. `infer init --overwrite` also
resets every built-in agent to the shipped version.

## Switching the Main Agent

Every chat runs as a main agent - the orchestrator that answers you and
delegates to subagents. A chat starts as `main`, and the first status
indicator under the input shows the one it runs as (`Agent: main`). Press
**↓** to select the indicators and **enter** on `Agent:` to open the agent
dropdown, then pick any agent above and press **enter**. It works in a local
chat and in a daemon chat (`infer chat --daemon`) alike.

The conversation stays as it is. From your next message on:

- The agent's instructions apply - they are added to the conversation once,
  as a reminder after your message, and it follows them instead of the ones
  it started with.
- It may call only the tools its `tools`, `disallowedTools` and `mcpServers`
  allow. A call to any other tool is refused with the list of the ones it may
  call, and never asks for an approval first.
- A frontmatter `model` replaces the chat's model, and an agent without one
  keeps it.

A switch never rewrites the system prompt or the tool definitions, so the
prompt cache survives it - only a switch to an agent with a different model
starts a new cache. Picking the agent a chat already runs as adds nothing,
and a resumed conversation runs as the agent it last switched to. A switch
waits for the running turn to end.

## Tools Allowlist

`tools` accepts a YAML list (Gemini CLI style) or a comma-separated string
(Claude Code style). When omitted, the subagent gets the parent's tools.

- Unknown tool names (for example Claude's `Glob`) log a warning and are
  dropped.
- `disallowedTools` entries are removed from the resolved list. Silently
  ignoring a deny list would give the subagent more tools than its author
  intended, so it is honored.
- A restriction that resolves to no known tool skips the file with a warning;
  an empty allowlist never falls back to all tools.

The resolved allowlist is passed to the spawned subagent through the
`INFER_SUBAGENT_TOOLS` environment variable (works in both headless and
tmux-interactive mode) and is enforced there in one place: a disallowed tool
is neither offered to the model nor executable by naming it. The `Agent` tool
is always added to an allowlist, so the subagent can message its team (see
[Teams](#teams)). It spawns subagents of its own only under the usual
`tools.agent.max_depth` recursion guard. Listing `Agent` in `disallowedTools`
takes it away.

The subagent's capability (`type`) is derived from the resolved allowlist:
ReadOnly when every allowed tool is read-only, otherwise ReadWrite (mutations
still go through approval). With no allowlist the subagent keeps the parent's
tools and runs as ReadWrite.

While the parent run is in plan mode a subagent is always read-only, whatever
its `type` or its derived allowlist says: planning is a read-only mode, so a
delegated subagent may explore but never mutate the repo (see
[Plan Mode](plan-mode.md)).

## MCP Servers

`mcpServers` lists the MCP servers the agent brings up, by the names they have
in the `mcp.yaml` of the computer the agent runs on:

```markdown
---
name: timekeeper
description: Tells the current time in any timezone.
mcpServers:
  - demo-server
---

You answer questions about the current time with the get_time tool.
```

- Without `mcpServers` the agent gets every enabled server, like any chat. An
  empty list (`mcpServers: []`) gives it none.
- Only the named servers are connected, and only those of them with
  `run: true` are started, so an agent never starts a container it does not use.
- A named server comes up even when `mcp.yaml` sets `enabled: false` for it, so
  a server can stay off for every chat and serve one agent. A top-level
  `enabled: false` in `mcp.yaml` still turns MCP off for every agent.
- A name the computer's `mcp.yaml` does not have is skipped with a warning, and
  the agent still runs.
- An inline server definition, which Claude Code also accepts, is ignored with a
  warning. Agent files are shared and travel with a session, so they never carry
  a URL, a header or a secret. Define the server in `mcp.yaml` and name it here.

The list applies to a subagent the `Agent` tool starts and to a session opened
as the agent on `infer daemon`. It reaches the agent's process through the
`INFER_AGENT_MCP_SERVERS` environment variable. A session that moves to another
workspace keeps the list and brings those servers up from that workspace's
`mcp.yaml`.

A `tools` list hides every MCP tool it does not name, so leave `tools` out to
give the agent all the tools of its servers (see [Limitations](#limitations)).
The [MCP example](../examples/mcp/) has an agent with one server and one with
none.

## Model

`model` takes a `provider/model` reference (for example
`deepseek/deepseek-v4-pro`) or `inherit`, which uses the parent turn's model.

A value without a provider prefix - Claude aliases like `sonnet`, or bare
model IDs - logs a warning and falls back to `inherit`, so Claude Code files
still load. The file's model wins over a per-task `model` argument, and the
tool result says so when it replaces one. When the file sets none, the normal
resolution order applies (per-task model, `tools.agent.model`, then the parent
turn's model).

A task whose model the gateway does not serve fails the `Agent` call before
anything is dispatched. When the model is the one an agent file pins, the error
names that file, because a per-task `model` cannot override it - change or
remove the file's `model` to run the agent again.

## Headless Subagents

With `tools.agent.mode: headless` (the default) a delegated subagent runs as a
thread on `infer daemon`: the parent opens the session
`subagent-<parent id>-<child id>` over the daemon's AG-UI binding, the daemon
runs it in its own `infer headless --serve` worker, and the parent sends each
message as a turn. Because the daemon owns the worker, any client of the daemon
can follow the subagent live - the desktop app opens it from the Agents list
and sees every turn as it streams. This needs the binding configured
(`daemon.binding` in `daemon.yaml`, or the `browser_use` extension backend).
Without it the parent falls back to spawning `infer headless --keep-alive`
itself, with the same behaviour but no live transcript elsewhere.

The task is the subagent's first turn, and the subagent stays alive idle after
it so the parent can talk to it without respawning and losing its context:

- The parent receives one `[Subagent Completed: <label>]` note per finished turn,
  carrying that turn's final message and the run stats. A turn that ended in an
  error arrives as `[Subagent Failed: <label>]` with the error.
- `Agent` with `to` and `message` sends the subagent a follow-up message - new
  information, a correction, a question about its result - which it runs as its
  next turn in the same session, and the parent is notified again when that turn
  ends. A message sent while the subagent is mid-turn reaches it right after
  its current tool call, so asking a running subagent to wrap up and report now
  works. Nothing is lost and no note is duplicated. `keys` and `submit=false` drive an
  interactive pane's TUI and fail for a headless subagent.
- A subagent that sits idle for `tools.agent.idle_timeout` seconds after a
  completed turn is closed with one `[Subagent Closed: <label>]` note carrying
  its last message. The default is `300` seconds, `0` disables the auto-close and
  `INFER_TOOLS_AGENT_IDLE_TIMEOUT` overrides it. There is no `[Subagent Idle]`
  warning for a headless subagent: every turn reports done, so the completion
  note is the cue that it awaits a follow-up.
- A tool call that needs approval is declined: a headless subagent has no
  approver, so the parent cancels the interrupt and the subagent carries on
  without that call.
- `CloseSubagent` stops an idle or running headless subagent at once. On the
  daemon the parent leaves the thread, and the daemon stops the idle worker
  after its own idle timeout.
- An idle subagent does not keep a headless parent alive: a one-shot
  `infer headless` run that delegated work exits once its own turn is done.
- `tools.agent.wait: true` (blocking fan-in) is unchanged: a blocking subagent
  returns its first turn and is not kept alive.

## Teams

The agent that calls `Agent` and the subagents it spawns form a team: the caller is the lead and each
subagent is a teammate. Teammates talk to each other and to the lead while they work, to share what they
found, ask a question or split the work, the way a group of agents compares notes before answering.

```json
{ "to": "reviewer", "message": "The bug is in parseConfig - check its callers." }
```

- `to` names the recipient: a teammate's label, `lead` for the agent that spawned it, or, for a lead, any
  subagent it spawned or [another agent](#messaging-another-agent). `message` is the text. A call with `to`
  to a teammate sends a message and spawns nothing.
- Each teammate is named after its `label`, else its agent, else `agent`, and the names are unique on the
  team: a second `explore` becomes `explore-2`. The Agent result lists them.
- A headless teammate's task ends with a `[Team]` note naming it, its lead and its teammates. A subagent
  spawned alone gets no note, and reaches its lead with `to: "lead"`.
- A message arrives as `[Message from <name>]` followed by the text. A running agent reads it right after its
  current tool call, and an idle one runs it as its next turn. The lead gets the message as a note in its own
  chat, which starts a turn when it is idle.
- Every message travels through the lead, which knows each teammate's stream. It stamps the sender from the
  stream the message came in on, so a teammate cannot speak for another. A message to a name nobody has, or
  to a teammate that already finished, comes back to the sender as
  `[Message to <name> not delivered: <why>. Your team: ...]`.
- A message never needs approval, since it changes nothing. A teammate's own tool calls are approved as
  before.
- A lead relays at most 100 messages between its teammates, so two of them cannot keep each other talking
  forever. Past that, every message bounces and the lead is told once.

A blocking subagent (`tools.agent.wait: true`) can still message the lead, but teammates cannot message it,
since it is not kept alive. An interactive teammate in a tmux pane receives messages, typed into its pane, but
cannot send them.

### Teammates on Other Computers

A Markdown agent with a `workspace` in its frontmatter runs on that computer, a workspace registered in
`daemon.yaml` (see [Workspaces and teleports](daemon.md#workspaces-and-teleports)):

```markdown
---
name: researcher
description: Researches on the GPU box.
workspace: gpu-box
---

You research the question you are given.
```

`Agent` with `agent: researcher` opens the teammate's thread on the lead's daemon, then teleports it to
`gpu-box` before its first turn, the same move the desktop makes when a chat changes computer. The teammate
works on a copy of the lead's project there. Its turns and messages come back through the lead's daemon, so
it is a teammate like any other. A workspace the daemon cannot reach fails that teammate, not the lead.

Placing a teammate needs the daemon. Without the binding, or with `tools.agent.mode: interactive`, a spawn of
an agent with a `workspace` is refused.

The agent runs on its computer in a [room](rooms.md#members-answering) too: the room moves the member's new
session there before its first turn, the same way.

### Messaging Another Agent

An agent with no lead, such as a chat opened as `researcher`, can message another Markdown agent by its name:

```json
{ "to": "tester", "message": "Test example.org and tell me whether it renders." }
```

When no teammate has that name, the daemon starts `tester` in a session of its own, the way a chat opened as
`tester` runs, on its `workspace` if it has one. Its first turn is `[Message from researcher]` with the text.
It is not a subagent: it has no parent, its own tools and no depth limit, and a human can open its chat.

- It answers like a teammate, with `Agent(to: "researcher", ...)`, and its turns come back to the sender too.
- The sender's next message to `tester` continues the same session instead of starting another.
- Its approvals wait for whoever opens its chat instead of being cancelled.
- Starting another agent needs the daemon binding. Without it the message is refused.

Every session records how it started, which `infer conversations list --format json` shows: `agent` is the
Markdown agent it runs as, `label` is the name its orchestrator gave it, and `sent_by` is the session whose
message started it. A subagent also keeps its `parent_session_id`.

## Asking a Job to Wrap Up

A sub-agent or A2A task that runs long can be told to finish and report without losing its work. Select the
job list under the composer (`↓` from the input, then `↓` again from the status indicators), move to the row
and press `c`. The hint under the rows shows `c wrap up` whenever the selected row can take it, and the same
line then confirms `wrap-up requested` or says why the job could not take it.

- A headless subagent receives the message as its next turn, right after its current tool call. The parent
  still gets the normal `[Subagent Completed: <label>]` note when that turn ends. An idle subagent has
  nothing to wrap up, so it is left alone.
- An interactive subagent has the message typed into its tmux pane and submitted. The pane is not closed.
- An A2A task takes the message only while it is paused on `input-required`. In any other state the task
  cannot receive input and nothing is cancelled.
- Shells and recordings ignore the key. To stop a job outright, use `cancel` in the Task view.

The message is `tools.agent.wrap_up_message`, by default `Time's up: wrap up and get to your final message.`
`INFER_TOOLS_AGENT_WRAP_UP_MESSAGE` overrides it and an empty value disables the key.

## Interactive Subagents

With `tools.agent.mode: interactive` a delegated subagent runs as a live
`infer chat` inside a tmux pane you can watch, opened as a vertical split.
Outside tmux the subagent falls back to headless. The pane is not a forever
REPL when the `Agent` tool drives it: the delegated task is one turn, and
when that turn completes, the subagent's chat writes the final assistant
message to its result file with `done: true`. A turn that ends with a
question is a completed turn too, so write self-contained task descriptions.

- The parent monitor delivers exactly one `[Subagent Completed: <label>]`
  note carrying that message, then closes the pane and records the subagent
  completed. A failed terminal turn (a result file with `success: false`)
  counts as done too and is closed the same way, with the error in the note.
- A pane that never reports done - its turn ended without any text, its
  TUI hung, or it runs an older binary without the done field - is closed
  after `tools.agent.idle_timeout` seconds of inactivity: no new
  result, no pane change and no pending approval. The close arrives as one
  `[Subagent Closed: <label>]` note carrying anything already harvested.
  The default is `300` seconds. `0` disables the auto-close and
  `INFER_TOOLS_AGENT_IDLE_TIMEOUT` overrides it.
- `[Subagent Idle: <label>]` warns early in the idle window - instead of the
  old `[Subagent Completed]` masquerade it names the pending auto-close, so
  the parent can re-prompt it with an `Agent` message (which resets the clock)
  or answer the prompt via `ApproveSubagent`.
- `CloseSubagent` is only for stopping a subagent early. In the normal case
  the parent never needs to close anything: one completion note per task,
  and no pile-up of idle panes.

## Run Stats

Every subagent reports what its run cost alongside its answer. The parent reads one line in the subagent's
result, in the blocking tool result and in the `[Subagent Completed: <label>]` note alike:

```text
Tools: 12 succeeded, 1 failed | Tokens: 60448 in, 745 out
```

- **Tools** counts the tool calls the subagent executed. A rejected call counts as failed.
- **Tokens** are the input and output tokens of the whole subagent session, every turn of a headless
  subagent included. `C.` is the slice of them the provider served from its prompt cache, in the same
  notation the status bar uses for the conversation itself, and is dropped while the run reported no cache hits.
  A run that reported no usage, such as an A2A agent that sends none, shows no token figures at all.

A failed tool call does not fail the subagent. A subagent fails only when its run ends with an error, so the
counts are how the parent tells a clean run from one that struggled. A subagent that crashes before it writes
its result file reports no stats.

The chat shows the same numbers. A subagent's row in the list under the composer carries a child line with the
tool counts and the total tokens. For a headless subagent the line is live: it counts up as the subagent works,
then settles on the reported totals for as long as the row lingers. An interactive subagent shows its line once
it finishes. An A2A task shows the usage its agent attaches to the task, which ADK agents do when the task ends:

```text
┌ npm run build shell       2s
│ reviewer      subagent ✓ 40s
│ └ 12 ✓ 1 ✗ · 61.2k tokens C.58.1k
└ tester        subagent ✗ 48s
  └ 3 ✓ 4 ✗ · 890 tokens
```

## Compatibility Notes

Claude Code agent files load as-is:

- comma-separated `tools` string: yes
- `disallowedTools`: honored
- `mcpServers` naming configured servers: honored. Inline server definitions:
  warning, ignored
- `model: sonnet` (alias, no provider prefix): warning, falls back to inherit
- `color` and unknown keys: accepted and ignored

Gemini CLI agent files load as-is:

- `tools` as a YAML list: yes
- `temperature`, `max_turns`: accepted and ignored

## Limitations

- Reading `.claude/agents/` or `.gemini/agents/` directly is not supported
  yet - copy or symlink the files into `.infer/agents/` or `.agents/agents/`.
- No hot reload: files are scanned once per session.
- Per-agent `temperature`, `max_turns`, `permissionMode` and tool wildcards
  such as `mcp_*` are not honored in v1.
- For a subagent the `Agent` tool starts, MCP tool names in a `tools` list are
  treated as unknown and dropped with a warning, because MCP tools register
  after the session starts. A session opened as the agent on `infer daemon`
  keeps them.

---

[← Back to README](../README.md)
