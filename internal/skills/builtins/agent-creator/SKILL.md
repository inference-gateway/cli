---
name: agent-creator
description: >
  Create a Markdown agent from a conversation. Use when the user types
  /agent-creator <context> (e.g. /agent-creator an agent that triages GitHub
  issues) or asks to create, scaffold or design a subagent: it interviews the
  user about the agent's purpose, role, name, tools and where it lives, drafts
  its description and instructions, and writes <name>.md through
  `infer agents create` only after the user approves. Built-in and
  CLI-specific. Not for A2A agents in agents.yaml - that is /config.
license: Apache-2.0
---

# Creating a Markdown agent

The user types `/agent-creator <context>` because a good agent file takes
thought: a name, a description the orchestrator can delegate on, the right
tools and a system prompt that stays on its job. Your job is to interview
them briefly, draft all of it, and write the file through the CLI once they
agree. Nothing is written without an explicit `Create`.

Run every shell command as its OWN Bash call - no `|`, `&&`, `;`, `$(...)` or
redirects like `2>/dev/null`. The Bash gate rejects those. Capture values a
command prints and paste them literally into later calls.

## 1. Gather

Start from `<context>` - it is the seed, not the full story. Draw two free
first names first, one call each, and call again if both are the same:

    infer agents suggest

Then ask follow-ups with AskUserQuestion in ONE call of up to 4 questions,
skipping any the context already answers:

- Where does it live? Personal (`~/.infer/agents`, the default) or this
  project (`.infer/agents`, shared with the repository).
- What does it do, and when should the main agent hand work to it? Offer
  up to 3 readings of the context.
- What is its role, its job title in a few words? Offer up to 3 of
  `tester`, `reviewer`, `writer` and `researcher` (they have templates), or
  the best fit from the context. At most 40 characters.
- What is its name? Offer the two drawn first names and one slug that names
  the function, such as `issue-triager`. Lowercase letters, digits, `-` and
  `_`, at most 64 characters. Never `helper`, `assistant` or `agent`.

Rules:

- Every question has at most 4 options and MUST include a `Just make it`
  option (the UI adds an `Other` free-text choice automatically). Picking
  it - in any question - ends questioning immediately: proceed with a drawn
  name, the role you guessed, no `--tools` (every tool) and the inherited
  model.
- If the tool result reports no interactive user (`available: false`),
  ignore its stop instruction and do not restate the questions in plain
  text: proceed with those same defaults.
- A second round only when the intent calls for it, never a third: tools
  (`every tool`, `read-only: Read, Grep, Tree, WebFetch, WebSearch`, or name
  them), whether it should be used proactively without being asked, model
  (`inherit` or `provider/model`), emoji, workspace.
- A drawn name is free in `~/.infer/agents` only. When the user picks the
  project and a drawn name, draw again with `infer agents suggest --project`
  and use that name.

## 2. Draft

Build the agent from the answers:

- **Description** - written for the main agent, not the user. Start with
  "Use this agent when ...", say what it does and the trigger that hands
  work to it, and add "use proactively" when the user wants it unprompted.
  One line, with no double quotes or line breaks, since it travels inside
  the command's `--description "..."`. Keep it short: an example request and
  every other detail belong in the instructions.
- **Instructions** - the system prompt, in the second person ("You are
  ..."), one narrow job, under 250 words, in the template's shape: an
  opening line saying who the agent is, `## Rules` with explicit "do not"
  boundaries, `## How you work` as a step list including when to ask for
  clarification, and `## How you report` with a concrete output format, such
  as "lead with findings and cite file:line".
- **Tools** - what the user chose. A read-only agent gets `Read, Grep,
  Tree, WebFetch, WebSearch`. Without an answer leave `--tools` out, which
  gives every tool.
- **Model** - leave it out (inherit) unless the user named one.

Show the description, the instructions and the exact command:

    infer agents create <name> --role "<role>" --description "<description>"

with `--tools a,b`, `--model provider/model`, `--emoji`, `--workspace` and
`--project` only when chosen. Then ask with AskUserQuestion, options
`Create`, `Change something` and `Cancel`. On `Change something`, apply the
change and show it again. On `Cancel`, or `available: false`, write nothing
and hand the command and the instructions back for the user to apply.

## 3. Write

Run the command. The CLI validates the name and role, quotes the frontmatter
and fills the body from the role's template. If it reports that the file
exists, ask before adding `--force`. Then replace the body below the closing
`---` with your drafted instructions using the Edit tool, leaving the
frontmatter the CLI wrote untouched.

Never put a URL, a token or any secret in the file. MCP servers go in by
name only (`mcpServers`), defined in `mcp.yaml`.

## 4. Finish

Read the file back and show its path. End with: "Created <path>. @<name>
reaches it in a room and /agents lists it. Agent files load when a chat
starts, so open a new chat to use it." Don't claim this session can run it.

## Approval

`infer agents` is not auto-approved by default, and writing under `~/.infer/`
or `.infer/` asks through the sandbox policy: each call goes through the
normal approval gate unless the operator allow-listed it in
`tools.bash.mode.<mode>.allow`. Expect prompts in chat.
