# Tools Reference

[← Back to README](../README.md)

**What** - every built-in tool an LLM can call through the Inference Gateway CLI, with its parameters and approval default.
**Why** - a tool's scope, side effects, and gating differ. Picking the wrong one either fails the task or runs something you did not sanction.
**How** - find the tool by category in the overview below, then read its section for the exact contract.

This document provides comprehensive documentation for all tools available to LLMs when tool execution
is enabled in the Inference Gateway CLI.

## Table of Contents

- [Tool Overview](#tool-overview)
- [File System Tools](#file-system-tools)
  - [Tree Tool](#tree-tool)
  - [Read Tool](#read-tool)
  - [Skill Tool](#skill-tool)
  - [Write Tool](#write-tool)
  - [Edit Tool](#edit-tool)
  - [MultiEdit Tool](#multiedit-tool)
  - [Delete Tool](#delete-tool)
  - [Grep Tool](#grep-tool)
- [Command Execution](#command-execution)
  - [Bash Tool](#bash-tool)
- [Web Tools](#web-tools)
  - [WebSearch Tool](#websearch-tool)
  - [WebFetch Tool](#webfetch-tool)
- [Browser Tools](#browser-tools)
- [Workflow Tools](#workflow-tools)
  - [TodoWrite Tool](#todowrite-tool)
  - [RequestPlanApproval Tool](#requestplanapproval-tool)
  - [RequestApproval Tool](#requestapproval-tool)
  - [Schedule Tool](#schedule-tool)
  - [SendEmail Tool](#sendemail-tool)
- [Agent-to-Agent Communication](#agent-to-agent-communication)
  - [A2A_SubmitTask Tool](#a2a_submittask-tool)
  - [A2A_QueryAgent Tool](#a2a_queryagent-tool)
  - [A2A_QueryTask Tool](#a2a_querytask-tool)
- [Custom Tools](#custom-tools)

---

## Tool Overview

Tools are grouped by category. Many are gated behind a config flag (noted per group). The
always-available set is registered for every session. There is **no built-in GitHub tool** - use the
`gh` CLI through Bash (or the built-in `/scm` shortcuts) for GitHub operations.

In plan mode, `Write`, `Edit`, `MultiEdit`, `Delete` and `Bash` execute only inside the plan-mode
scratchpad (`~/.infer/projects/<project-slug>/tmp/scratchpad`) - every other path stays read-only.
`WebFetch` and `WebSearch` are available for online research, and `WebFetch` saves downloads (and
binary responses) into the scratchpad instead of the session artifacts dir.
See the [Plan Mode Guide](plan-mode.md) for the scratchpad's behavior.

**Core file & search** (always available):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **Read** | Read file contents with line ranges | No |
| **Write** | Write content to files | Yes |
| **Edit** | Exact string replacements in files | Yes |
| **MultiEdit** | Multiple atomic edits to a single file | Yes |
| **Delete** | Delete files and directories | Yes |
| **Grep** | Search files with regex (ripgrep/Go) | No |
| **Tree** | Display directory structure | No |
| **Skill** | Load a skill's SKILL.md into the conversation by name | No |

**Shell** (Bash is always available. The background-shell trio needs `tools.bash.background_shells.enabled`):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **Bash** | Execute shell commands (per-mode allow-list) | Optional |
| **BashOutput** | Read new output from a running background shell | No |
| **KillShell** | Terminate a background shell | No |
| **ListShells** | List background shells and their state | No |
| **Wait** | Block until a condition is met (shells exit, file event, or check command succeeds) - no LLM round-trips wasted | No |

**Task & planning** (`AskUserQuestion` needs `tools.ask_user_question.enabled`):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **TodoWrite** | Create and manage task lists | No |
| **RequestPlanApproval** | Submit a plan for approval and persist it (plan mode) | No |
| **AskUserQuestion** | Ask the user multiple-choice questions | No |
| **RequestApproval** | Ask the user to override a judge rejection once (judge mode) | No |

**Web** (`WebSearch`/`WebFetch` need their respective config flag):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **WebSearch** | Search the web (DuckDuckGo/Google) | Yes |
| **WebFetch** | Fetch content from a URL | No |

`WebFetch` does not require approval by default. Set `tools.web_fetch.require_approval: true` to require it.

**Subagents** (the `Agent` tool and its companions, enabled by default):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **Agent** | Spawn `infer headless` subagents to run work in parallel, or message its team (`to`, `message`) | To spawn |
| **ListSubagents** | List spawned subagents and their status | No |
| **GetSubagentResult** | Re-read a finished subagent's last message | No |
| **ReadSubagentScreen** | Capture an interactive subagent's terminal screen | No |
| **CloseSubagent** | Stop a subagent, idle or running | Yes |
| **ApproveSubagent** | Relay an approval decision to a waiting subagent | Yes |

`Agent` is also offered in plan mode, where every subagent runs read-only
whatever `type` the call asks for (see [Markdown Subagents](subagents.md)).
The companion tools above follow `Agent` into plan mode and are offered in
exactly the same modes.

**Computer Use** (approval follows `computer_use.approval`, default `never`, and RecordStart also follows
`computer_use.recording.require_approval`, default on):

| Tool | Purpose | Approval | Enabled by |
| ------ | --------- | ---------- | ------------ |
| **Computer** | Read the accessibility tree, press labelled controls, capture screenshots, and control mouse/keyboard | No | `computer_use.enabled` |
| **GetLatestFrame** | Read the latest frame from a named source (screen, camera directory) | No | any frame source, e.g. `vision.sources` |
| **RecordStart** | Record the screen, a window, or a region to MP4 | Yes | `computer_use.recording.enabled` |
| **RecordStop** | Stop the recording and return the file path, duration, and size | No | `computer_use.recording.enabled` |

**Browser** (require `browser_use.enabled`. See [Browser Tools](#browser-tools)):

| Tool | Purpose | Approval |
| ------ | --------- | ---------- |
| **BrowserNavigate** | Open a URL over http(s) | Yes |
| **BrowserClick** | Click an element by selector | Yes |
| **BrowserType** | Fill an input element | Yes |
| **BrowserRead** | Read the page's visible text and browser events | No |
| **BrowserScreenshot** | Capture the current page as an image | No |
| **BrowserTabs** | List the open tabs (extension bridge: fails until the user opts in on the extension) | No |

**Media** (each gated by its own flag. All output is written to disk, never played aloud):

| Tool | Purpose | Approval | Enabled by |
| ------ | --------- | ---------- | ------------ |
| **ImageGeneration** | Generate an image from a prompt into `~/.infer/projects/<project-slug>/artifacts/` | No | `tools.image_generation.enabled` |
| **ImageEdit** | Edit an existing image and save the result | No | `tools.image_edit.enabled` |
| **ImageVariation** | Produce a variation of an existing image | No | `tools.image_variation.enabled` |
| **ImageDecode** | Look at a local image or URL, annotated for text-only models | No | always available |
| **TextToSpeech** | Synthesize speech to a WAV through the gateway's Audio API, optionally cloning a voice | No | `text_to_speech.enabled` |
| **TextToMusic** | Generate music through the gateway | No | `text_to_music.enabled` |
| **TextToSFX** | Generate a sound effect through the gateway | No | `text_to_sfx.enabled` |
| **TextToVideo** | Generate a video, optionally from an avatar | No | `text_to_video.enabled` |
| **VideoToSFX** | Score a video for its own sound through the gateway | No | `video_to_sfx.enabled` |
| **Transcribe** | Transcribe an audio file through the gateway, timed per segment and word | No | `transcribe.enabled` |
| **CreateAvatar** | Build an avatar portrait folder for TextToVideo | Yes | `text_to_video.enabled` and `text_to_video.create_avatar` |
| **DubVideo** | Dub a video clip with its generated soundtrack | No | `video_to_sfx.enabled` and `video_to_sfx.dub` |

**Memory, scheduling & A2A** (each gated by its own flag):

| Tool | Purpose | Approval | Enabled by |
| ------ | --------- | ---------- | ------------ |
| **Memory** | Persistent, cross-session fact storage | No | `memory.enabled` (default on) |
| **Schedule** | Cron-driven recurring/one-off tasks via the originating channel | Yes | `tools.schedule.enabled` |
| **SendEmail** | Email a report or file to an allow-listed recipient | Yes | `tools.send_email.enabled` |
| **A2A_SubmitTask** | Submit a task to an A2A agent | Yes | A2A enabled |
| **A2A_QueryAgent** | Query an A2A agent's capabilities | No | A2A enabled |
| **A2A_QueryTask** | Check an A2A task's status | No | A2A enabled |

> **Approval** reflects the default policy. Each tool call takes the first rule that applies:
>
> 1. The computer-use tools decide per call from `computer_use.approval`.
> 2. Bash follows the per-mode bash allow-list. `tools.bash.require_approval` has no effect.
> 3. A `require_approval` set in the tool's config section wins. Config defaults already exempt
>    `tools.read`, `tools.grep`, `tools.tree` and `tools.web_fetch`.
> 4. Otherwise the tool's manifest default applies where it sets one. For example, ApproveSubagent always asks.
> 5. Otherwise the global `tools.safety.require_approval` applies, default `true`.
>
> See [Tool Approval](tool-approval.md) for how gated calls are resolved.
>
> **MCP tools and custom tools** are not listed here. MCP tools are discovered at runtime from your
> configured MCP servers and surface as `MCP_<server>_<tool>` (see [MCP Integration](mcp-integration.md)).
> Custom tools are loaded from their manifests (see [Custom Tools](custom-tools.md)).

<img src="../assets/tui-tools.png" alt="A Grep tool call executed by the agent, with its result and the assistant's summary" />

---

## File System Tools

### Tree Tool

Display directory structure in a tree format, similar to the Unix `tree` command. Provides a polyfill
implementation when the native `tree` command is unavailable.

**Parameters:**

- `path` (optional): Directory path to display tree structure for (default: current directory)
- `max_depth` (optional): Maximum depth to traverse (default: 3, min: 1, max: 10)
- `max_files` (optional): Maximum number of files to display (default: 100, max: 1000)
- `show_hidden` (optional): Whether to show hidden files and directories (default: false)
- `respect_gitignore` (optional): Whether to exclude patterns from .gitignore (default: true)
- `format` (optional): Output format - "text", "json" or "compact" (default: "text")

**Examples:**

- Basic tree: Uses current directory with default settings
- Tree with depth limit: `max_depth: 2` - Shows only 2 levels deep
- Tree with hidden files: `show_hidden: true`
- Tree ignoring gitignore: `respect_gitignore: false` - Shows all files including those in .gitignore
- JSON output: `format: "json"` - Returns structured data
- Compact output: `format: "compact"` - One directory per line, root-first, git-tracked files only

**Features:**

- **Native Integration**: Uses system `tree` command when available for optimal performance
- **Polyfill Implementation**: Falls back to custom implementation when `tree` is not installed
- **Pattern Exclusion**: Supports glob patterns to exclude specific files and directories
- **Depth Control**: Limit traversal depth to prevent overwhelming output
- **Hidden File Control**: Toggle visibility of hidden files and directories
- **Multiple Formats**: Text output for readability, JSON for structured data, compact for a token-efficient listing

**Security:**

- Respects configured path exclusions for security
- Validates directory access permissions
- Limited by the same security restrictions as other file tools

---

### Read Tool

Read file content from the filesystem with optional line range specification.

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  read:
    enabled: true
    require_approval: false  # Read operations don't require approval by default
```

---

### Skill Tool

Loads a skill's full instructions (its `SKILL.md`) into the conversation by name, so the model never has to
guess a path. A `SKILL.md` is only ever loaded through this tool - a `Read` of it is refused and redirected here,
while the skill's other resource files stay readable. Available in every agent mode and never asks for approval. A skill that is already loaded in
the conversation is answered with a short already-loaded note instead of the body, and a skill loaded before
a compaction is re-emitted as a `Skill` call after the checkpoint. A catalog skill that is not installed yet
is downloaded on the spot in headless runs and refused in chat, where the user installs it with `/<name>`.

**Parameters:**

- `name` (required): The skill name as listed in `AVAILABLE SKILLS` (for a plugin skill, `plugin:skill` or the bare name)

**Examples:**

```json
{
  "name": "go"
}
```

### Write Tool

Write content to files on the filesystem with security controls and directory creation support.
Existing files are always overwritten - there is no `overwrite` option. Use the Edit tool to modify an existing file's content in place.

**Parameters:**

- `file_path` (required): The path to the file to write
- `content` (required): The content to write to the file

**Features:**

- **Directory Creation**: Automatically creates parent directories when needed
- **Always Overwrites**: Existing files are always overwritten. Use the Edit tool to modify an existing file's content in place
- **Security Validation**: Respects path exclusions and security restrictions
- **Performance Optimized**: Efficient file writing with proper error handling

**Security:**

- **Approval Required**: Write operations require approval by default (secure by default)
- **Path Exclusions**: Respects configured excluded paths (e.g., `.infer/` directory)
- **Pattern Matching**: Supports glob patterns for path exclusions
- **Validation**: Validates file paths and content before writing

**Examples:**

- Create new file: `file_path: "output.txt"`, `content: "Hello, World!"`
- Write to subdirectory: `file_path: "logs/app.log"`, `content: "log entry"` (parent directories are created automatically)

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  write:
    enabled: true
    require_approval: true  # Write operations require approval for security
```

---

### Edit Tool

Perform exact string replacements in files with security validation and preview support.

**Parameters:**

- `file_path` (required): The path to the file to modify
- `old_string` (required): The text to replace (must match exactly)
- `new_string` (required): The text to replace it with
- `replace_all` (optional): Replace all occurrences of old_string (default: false)

**Features:**

- **Indentation-Tolerant Matching**: Exact first. On a miss, a unique leading-whitespace match is re-indented (`strict_whitespace: true` disables)
- **Preview Support**: Shows diff preview before applying changes
- **Atomic Operations**: Either all changes succeed or none are applied
- **Security Validation**: Respects path exclusions and file permissions

**Security:**

- **Read Tool Requirement**: Requires Read tool to be used first on the file
- **Stale-Read Detection**: Rejects the edit if the file changed on disk since the agent last read it, and asks the model to re-read first
- **Approval Required**: Edit operations require approval by default
- **Path Exclusions**: Respects configured excluded paths
- **Validation**: Validates file paths and prevents editing protected files

**Examples:**

- Single replacement: `file_path: "config.txt", old_string: "port: 3000", new_string: "port: 8080"`
- Replace all occurrences: `file_path: "script.py", old_string: "print", new_string: "logging.info", replace_all: true`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  edit:
    enabled: true
    require_approval: true  # Edit operations require approval for security
    strict_whitespace: false  # When true, disable the indentation-tolerant fallback (byte-exact only)
```

---

### MultiEdit Tool

Make multiple edits to a single file in atomic operations. All edits succeed or none are applied.

**Parameters:**

- `file_path` (required): The path to the file to modify
- `edits` (required): Array of edit operations to perform sequentially
  - `old_string`: The text to replace (must match exactly)
  - `new_string`: The text to replace it with
  - `replace_all` (optional): Replace all occurrences (default: false)

**Features:**

- **Atomic Operations**: All edits succeed or none are applied
- **Sequential Processing**: Edits are applied in the order provided
- **Indentation-Tolerant Matching**: Each edit matches exactly first, then a unique leading-whitespace fallback (`tools.edit.strict_whitespace`)
- **Preview Support**: Shows comprehensive diff preview
- **Security Validation**: Respects all security restrictions

**Security:**

- **Read Tool Requirement**: Requires Read tool to be used first on the file
- **Stale-Read Detection**: Rejects the edit if the file changed on disk since the agent last read it, and asks the model to re-read first
- **Approval Required**: MultiEdit operations require approval by default
- **Path Exclusions**: Respects configured excluded paths
- **Validation**: Validates all edits before execution

**Example:**

```json
{
  "file_path": "config.yaml",
  "edits": [
    {
      "old_string": "port: 3000",
      "new_string": "port: 8080"
    },
    {
      "old_string": "debug: true",
      "new_string": "debug: false"
    }
  ]
}
```

---

### Delete Tool

Delete files or directories from the filesystem with security controls. Supports wildcard patterns for batch operations.

**Parameters:**

- `path` (required): The path to the file or directory to delete
- `recursive` (optional): Whether to delete directories recursively (default: false)
- `force` (optional): Whether to force deletion (ignore non-existent files, default: false)
- `format` (optional): Output format - "text" or "json" (default: "text")

**Features:**

- **Wildcard Support**: Delete multiple files using patterns like `*.txt` or `temp/*`
- **Recursive Deletion**: Remove directories and their contents
- **Safety Controls**: Respects configured path exclusions and security restrictions
- **Validation**: Validates file paths and permissions before deletion

**Security:**

- **Approval Required**: Delete operations require approval by default
- **Path Exclusions**: Respects configured excluded paths for security
- **Pattern Matching**: Supports glob patterns for path exclusions
- **Validation**: Validates file paths and prevents deletion of protected directories

**Examples:**

- Delete single file: `path: "temp.txt"`
- Delete directory recursively: `path: "temp/", recursive: true`
- Delete with wildcard: `path: "*.log"`
- Force delete: `path: "missing.txt", force: true`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  delete:
    enabled: true
    require_approval: true  # Delete operations require approval for security
```

---

### Grep Tool

A powerful search tool with configurable backend (ripgrep or Go implementation).

**Parameters:**

- `pattern` (required): The regular expression pattern to search for
- `path` (optional): File or directory to search in (default: current directory)
- `output_mode` (optional): Output mode - "content", "files_with_matches", or "count" (default: "files_with_matches")
- `-i` (optional): Case insensitive search
- `-n` (optional): Show line numbers in output
- `-A` (optional): Number of lines to show after each match
- `-B` (optional): Number of lines to show before each match
- `-C` (optional): Number of lines to show before and after each match
- `glob` (optional): Glob pattern to filter files (e.g., "*.js", "*.{ts,tsx}")
- `type` (optional): File type to search (e.g., "js", "py", "rust")
- `multiline` (optional): Enable multiline mode where patterns can span lines
- `head_limit` (optional): Limit output to first N results

**Features:**

- **Dual Backend**: Uses ripgrep when available for optimal performance, falls back to Go implementation
- **Full Regex Support**: Supports complete regex syntax
- **Multiple Output Modes**: Content matching, file lists, or count results
- **Context Lines**: Show lines before and after matches
- **File Filtering**: Filter by glob patterns or file types
- **Multiline Matching**: Patterns can span multiple lines
- **Automatic Exclusions**: Automatically excludes common directories and files (.git, node_modules, .infer, etc.)
- **Gitignore Support**: Respects .gitignore patterns in your repository
- **User-Configurable Exclusions**: Additional exclusion patterns can be configured by users (not by the LLM)

**Security & Exclusions:**

- **Path Exclusions**: Respects configured excluded paths and patterns
- **Automatic Exclusions**: The tool automatically excludes:
  - Version control directories (.git, .svn, etc.)
  - Dependency directories (node_modules, vendor, etc.)
  - Build artifacts (dist, build, target, etc.)
  - Cache and temp files (.cache, \*.tmp, \*.log, etc.)
  - Security-sensitive files (.env, secrets, etc.)
- **Gitignore Integration**: Automatically reads and respects .gitignore patterns
- **Validation**: Validates search patterns and file access
- **Performance Limits**: Configurable result limits to prevent overwhelming output

**Examples:**

- Basic search: `pattern: "error", output_mode: "content"`
- Case insensitive: `pattern: "TODO", -i: true, output_mode: "content"`
- With context: `pattern: "function", -C: 3, output_mode: "content"`
- File filtering: `pattern: "interface", glob: "*.go", output_mode: "files_with_matches"`
- Count results: `pattern: "log.*Error", output_mode: "count"`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  grep:
    enabled: true
    backend: auto  # "auto", "ripgrep", or "go"
    require_approval: false
```

---

## Command Execution

### Bash Tool

Execute bash commands that match a per-mode allow-list. The model is **default-deny**: anything not
matched is denied - it prompts for approval in chat, or is rejected with an actionable reason in
headless agent mode.

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  bash:
    enabled: true
    mode:
      all:        # baseline applied in EVERY mode (read-only / non-mutating)
        allow:
          - echo( .*)?
          - ls( .*)?
          - pwd( .*)?
          - tree( .*)?
          - wc( .*)?
          - sort( .*)?
          - uniq( .*)?
          - head( .*)?
          - tail( .*)?
          - find( .*)?
          - sleep( .*)?
          - mkdir( .*)?
          - ln -s( [^ -][^ ]*)+
          - git status( .*)?
          - git branch( --show-current)?( -[alrvd])?
          - git log( .*)?
          - git diff( .*)?
          - git remote( -v)?
          - git show( .*)?
          - git rev-parse( .*)?
          - git merge-base( .*)?
          - git ls-remote( --(heads|branches|tags|refs|symref|quiet|exit-code|get-url)| -[htq]+| [^ -][^ ]*)*
          - which( .*)?
          - gh (issue|pr|repo|release|run|workflow) (list|view|status|diff|checks)( .*)?
          - gh auth status( .*)?
          - gh search (issues|code|prs|repos|commits)( .*)?
          - gh project (list|view|item-list|field-list)( .*)?
          - 'gh api repos/[^ ]+/contents/[^ ]+( -H [''"]?Accept: application/vnd\.github\.raw[''"]?)?'
          - gh api '?user/repos[^ ]*'?( --paginate)?( --jq [^ ]+)?
          - infer binaries status( .*)?
      plan:       # plan mode adds nothing - its commands run in the project dir, writes only in the scratchpad
        allow: []
      standard:   # interactive default: baseline only (same as plan)
        allow: []
      auto:       # headless `infer headless`: full autonomy (commit, push, etc.)
        allow:
          - .*
```

The effective allow-list for a mode is `mode.all.allow` unioned with that mode's own list. Each entry
is a regex matched against the **whole** command (`\A(?:entry)\z`), so a bare token matches only
itself (`gh` allows `gh`, never `gh issue list`) - use `( .*)?` to accept arguments. The single
sentinel `.*` means **unrestricted** (any single command, guard skipped). It is the default for `auto`
mode, which is how an autonomous `infer headless` commits and pushes. Tighten `mode.auto.allow` to a
curated list for CI with secrets so the guard re-applies.

**Clean-command guard (every non-`.*` mode):**

A command is rejected before matching, regardless of the allow-list, when it:

- **Pipes or chains** (`|`, `|&`, `&&`, `||`, `;`, `&`, newline) - only a **single** command is
  auto-approved, so `ls | head` is rejected even if both `ls` and `head` are allowed. Operators inside
  quotes (a jq `'… | …'` or `--title "a && b"`) do not count.
- **Writes to a file** (`>`, `>>`, `&>file`, `>&file`) - `echo secret > /etc/passwd` is rejected. This
  cannot be unlocked by an allow entry. The same goes for options that write a file: `sort -o`,
  `tree -o`, `git --output`, and `uniq`'s output operand.
- Uses **command substitution** (`$(...)`, backticks, `<(...)`, `>(...)`).
- Runs a **dangerous find action** (`find ... -exec`/`-delete`/…).
- **Leaks a variable**: a printing/publishing command (`echo`, `printf`, `gh issue/pr
  create|comment|edit`) may not expand `$VAR` - `echo $AWS_SECRET_ACCESS_KEY` is rejected, while
  `ls $DIR` (a non-printing use) is allowed when `$DIR` is inside the sandbox. A single-quoted or
  backslash-escaped `$` is literal.

**Paths stay inside the sandbox:** an allowed command runs without approval only when every path it
names passes the same sandbox check as the file tools (`sandbox.yaml` `filesystem` allowed and denied paths,
symlinks resolved). Arguments, `--flag=value` and `-Xvalue` values, input redirections (`< file`),
`~`, `$VAR` (from the CLI's environment) and globs are all checked, so `head ~/.aws/credentials` or
`ls links/*` through a link that leaves the project asks first. A path that cannot be known in advance
(`${VAR:-x}`, `$1`, `{a,b}`, `~user`) asks too, and so does a glob that can reach the parent directory
(`.*`, `.?`) or that bash reads differently from the check (`[!a]`, `[[:alpha:]]`). A word that names no
existing file is text to the command, not a path, so a jq filter such as `.files[].path`, a commit
message or a title passes without quoting. `echo` and `printf` never open their arguments, so they are
not checked. The default baseline does not include
`make` or `task`, since they run whatever the repository's Makefile or Taskfile says. Add them to a
mode's list, or append them with `INFER_TOOLS_BASH_ALLOW_APPEND`, where the repository is trusted.

**Writes are confined by the kernel:** with `sandbox.yaml` `filesystem.enforce` (default `true`) every
Bash command the allow-list runs unattended - in `auto` mode that is every command - runs under an OS
sandbox, Landlock on Linux and Seatbelt on macOS, that lets it execute anything but write only under
the writable allowed paths, the grants, the carve-outs, the temp dir, and the Go, cargo and npm caches
a build needs. On macOS it also refuses to read, rename or delete the files the blocking `denied`
entries name (`auth.yaml`, `*.key`, ...), under any spelling, symlink or copy, so a tool that needs one
of them unattended fails and the agent asks for approval. Directory entries such as `.git/` stay with
the path check, since git must keep reading its own tree. A refused write or read fails with
`Operation not permitted` or `Permission denied` and the result carries a hint naming the policy. A
command the user approved runs as approved, unconfined, so approving a path outside the sandbox keeps
its meaning. Windows has no equivalent, so there the path check above is the only guard.

**Read-only library carve-outs:** dependency sources are readable without configuration, same as the file
tools - Go (`$GOMODCACHE` or `$GOPATH/pkg/mod`, and `$GOROOT/src`) and Rust (`$CARGO_HOME/registry/src`
and `$CARGO_HOME/git/checkouts`, default `~/.cargo`, plus `$RUSTUP_HOME/toolchains/*/lib/rustlib/src`,
default `~/.rustup`). Writes there stay denied.

**Benign redirections** that only discard or merge streams (`2>&1`, `>/dev/null`, `2>/dev/null`) are
stripped before matching and remain allowed. A rejected command returns explanatory feedback naming
the reason, and (in chat) still goes through the normal approval prompt.

**Plan mode:** Bash stays available while planning and keeps the project as its working directory,
like every other mode, so `git`, `gh` and the read-only baseline inspect the repository. Builds, tests
and writes go to the scratchpad (`~/.infer/projects/<project-slug>/tmp/scratchpad`) through absolute
paths or a `cd` in the same command - the sandbox rejects a write anywhere else. The `plan` allow-list stays empty by default, so only the
baseline approves commands there - add entries like `go build.*` or `go test.*` to opt into
unattended verification. An allow-listed command can still read paths outside the scratchpad through
absolute arguments, while a write outside it fails in the kernel where `filesystem.enforce` applies.

---

## Web Tools

### WebSearch Tool

Search the web using DuckDuckGo or Google search engines to find information.

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  web_search:
    enabled: true
    default_engine: duckduckgo
    max_results: 10
    engines:
      - duckduckgo
      - google
    timeout: 10
```

---

### WebFetch Tool

Fetch content from allowed URLs or GitHub references using the format `example.com`.

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  web_fetch:
    enabled: true
    allowed_domains:
      - golang.org
      - github.com
    safety:
      max_size: 10485760  # 10MB
      timeout: 30
    cache:
      enabled: true
      ttl: 3600  # 1 hour
```

Hosts of configured A2A agents (each agent's `url` and `artifacts_url`, on any port) are always
fetchable when A2A is enabled, regardless of `allowed_domains` - registering an agent is the trust
decision, and the A2A tools instruct the model to download artifact URLs with WebFetch.

---

## Browser Tools

Raw browser automation driven through Playwright (CDP under the hood). All
six tools share one browser session that launches lazily on first use and
persists across calls, so navigation state carries over. The session drives
the user's installed browser (the configured `browser.channel`, default
`chrome`), attaches to an already-running browser when `browser.cdp_endpoint`
is set, or falls back to Playwright's bundled Chromium.

Configured in `browser_use.yaml` (global `enabled` flag, per-tool enable
flags, and shared rate limiting - same shape as `computer_use.yaml`).
Disabled by default. Enable with `INFER_BROWSER_USE_ENABLED=true` or by
editing the file.

- **BrowserNavigate** - open a URL over http(s) - other schemes (`file:`,
  `chrome:`, data, javascript, custom ones) are rejected. Returns the final URL
  and page title.
- **BrowserClick** - click an element by CSS or Playwright selector
  (e.g. `text=Sign in`).
- **BrowserType** - fill an input element. Optional `press_enter` to submit.
- **BrowserRead** - read the page (or one element's) visible text plus
  URL/title. Also returns browser-initiated events: console messages,
  auto-dismissed dialogs, and calls page scripts make to
  `window.inferNotify(...)` - the browser-to-CLI channel.
- **BrowserScreenshot** - capture the current page as an image. The
  screenshot is attached to the conversation and saved to disk.
- **BrowserTabs** - list the open tabs (title and URL). On the opentask
  extension bridge the action fails until the user opts in by enabling
  "Let the agent list open tabs" under Options -> Orchestrator -> CLI
  Bridge; a failure means the user has not.

## Media Tools

### ImageGeneration Tool

Generate an image from a text prompt and save it as a PNG under `~/.infer/projects/<project-slug>/artifacts/`. The
chat model calls the tool when the user asks for an image. The tool sends the prompt as a plain
one-off request to `/v1/images/generations` using the configured image model - no system prompt,
no tools, independent of the model selected for the chat session. Image models never appear in
the `/model` selector. They are only reachable through this tool.

**Parameters:**

- `prompt` (required): Text description of the desired image
- `quality` (optional): `low` (default), `medium`, or `high`
- `size` (optional): `1024x1024` (default), `1536x1024`, or `1024x1536`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  image_generation:
    enabled: true
    model: openai/gpt-image-2
    require_approval: false
```

### ImageEdit Tool

Edit an existing image and save the result as a PNG under `~/.infer/projects/<project-slug>/artifacts/`. The chat model calls the tool
when the user asks to edit an image. The tool reads the input image from a local file path and sends a plain
one-off request to `/v1/images/edits` using the configured image model - no system prompt, no tools,
independent of the model selected for the chat session.

**Parameters:**

- `image` (required): Local file path of the image to edit
- `mask` (optional): Local file path to a PNG mask whose fully transparent areas (alpha = 0) mark the
  editable region. All other pixels are preserved exactly, and the mask must have the same dimensions as the
  input image.
- `prompt` (required): Text description of the desired edit
- `quality` (optional): `auto` (default), `low`, `medium`, `high`, or `standard`
- `size` (optional): `1024x1024` (default), `1536x1024`, or `1024x1536`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  image_edit:
    enabled: true
    model: openai/gpt-image-2
    require_approval: false
```

### ImageVariation Tool

Create a variation of an existing image and save the result as a PNG under `~/.infer/projects/<project-slug>/artifacts/`. The chat model
calls the tool when the user asks for a variation. The tool reads the input image from a local file path and
sends a plain one-off request to `/v1/images/edits` using the configured image model - no system
prompt, no tools, independent of the model selected for the chat session.

**Parameters:**

- `image` (required): Local file path of the image to base the variation on
- `size` (optional): `1024x1024` (default), `1536x1024`, or `1024x1536`

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  image_variation:
    enabled: true
    model: openai/gpt-image-2
    require_approval: false
```

### TextToSpeech Tool

Synthesize speech from text and save it as a WAV file. The chat model calls the
tool when the user asks to say something aloud or to clone a voice. The request goes through the
gateway's Audio API (`/v1/audio/speech`). The default model, `local/qwen3-tts`, is the gateway's
built-in engine and works with the auto-started local gateway, and provider-hosted models work
too. Disabled by default: while
`text_to_speech.enabled` is false the tool definition is not sent to the LLM at all. See
[text-to-speech](text-to-speech.md) for setup and voice cloning.

**Parameters:**

- `text` (required): The text to speak
- `voice_sample` (optional): Bare file name of a WAV of the target speaker (~10-30s of clean speech) to clone. Looked up
  in the working directory, then in the voice samples library (`~/.infer/voice/samples`)
- `output_path` (optional): Bare file name for the generated WAV, placed inside `text_to_speech.output_dir`. Defaults to a timestamped file

**Configuration:**

```yaml
text_to_speech:
  enabled: true
  model: local/qwen3-tts # provider/model, e.g. openai/gpt-4o-mini-tts
  # voice: alloy
  require_approval: true # optional. Unset = no approval, like the image tools
```

### TextToMusic Tool

Compose a music clip from a text prompt and save it as an MP3 file. The chat model calls the tool when the user asks for background
music, a loop or a jingle. The clip is generated behind the gateway's Music API (`/v1/audio/music`) with the configured
`provider/model` (default `elevenlabs/music_v2_5`). The CLI holds no provider key, the gateway does. Disabled by default: while
`text_to_music.enabled` is false the tool definition is not sent to the LLM at all. See
[text-to-music](text-to-music.md) for setup and gateway requirements.

**Parameters:**

- `prompt` (required): Description of the music - genre, mood, instruments, tempo
- `seconds` (optional): Clip length in seconds. Omitted lets the provider pick a length that fits the prompt
- `instrumental` (optional): `true` to guarantee the generated clip has no vocals
- `output_path` (optional): Bare file name (no directories or absolute paths) for the generated MP3, placed inside
  `text_to_music.output_dir`. Defaults to a timestamped file

**Configuration:**

```yaml
text_to_music:
  enabled: true
  # model: elevenlabs/music_v2_5 # gateway provider/model id
  # output_dir: <media root>/music
  require_approval: false # optional. Unset = no approval, like the image tools
```

---

### TextToSFX Tool

Generate a short sound effect or ambience clip from a text prompt and save it as an MP3 file. The chat model calls the tool when the user asks for a
whoosh, a click, a riser or room tone - non-speech audio that `TextToSpeech` (it would read the word aloud) and `TextToMusic` (composes songs)
cannot cover. The clip is generated behind the gateway's SFX API (`/v1/audio/sfx`) with the configured `provider/model` (default
`elevenlabs/eleven_text_to_sound_v2`. Alternatives `mirelo/sfx-2.0` and `mirelo/sfx-1.6`). Mirelo generates the sound effect as an
asynchronous job, so the request can take longer than an ElevenLabs one. The CLI holds no provider key, the gateway does. Disabled by default:
while `text_to_sfx.enabled` is false the tool definition is not sent to the LLM at all.

**Parameters:**

- `prompt` (required): Description of the sound - the event or atmosphere and its character (e.g. a whoosh, a click, a riser, room tone)
- `seconds` (optional): Clip length in seconds, 0.5-30. Omitted lets the provider pick a length that fits the prompt - Mirelo requires a length, so its
  models default to 5 seconds when `seconds` is omitted
- `loop` (optional): `true` to generate a clip that loops seamlessly. Needs an ElevenLabs model or `mirelo/sfx-1.6` -
  `mirelo/sfx-2.0` answers `capability_unsupported`
- `output_path` (optional): Bare file name (no directories or absolute paths) for the generated MP3, placed inside
  `text_to_sfx.output_dir`. Defaults to a timestamped file

**Configuration:**

```yaml
text_to_sfx:
  enabled: true
  # model: elevenlabs/eleven_text_to_sound_v2 # gateway provider/model id, alternatives mirelo/sfx-2.0 and mirelo/sfx-1.6
  # output_dir: <media root>/sfx
  require_approval: false # optional. Unset = no approval, like the image tools
```

---

### Transcribe Tool

Transcribe what is said in an audio file and return the text. The audio goes to the gateway's transcription API
(`/v1/audio/transcriptions`) with `transcribe.model` (default `local/whisper-tiny`, the gateway's built-in whisper.cpp engine - no provider
key and nothing leaves the machine). The gateway must run with `TRANSCRIPTIONS_ENABLED=true`, which the CLI sets when it starts the gateway.
Disabled by default: while `transcribe.enabled` is false the tool definition is not sent to the LLM at all.

**Parameters:**

- `audio` (required): Path of a `.flac`, `.mp3`, `.ogg` or `.wav` file inside the working directory
- `words` (optional): `true` to time each word as well as each segment
- `output_path` (optional): Path of a `.json` file inside the working directory to save the transcript to - `language`, `duration`,
  `text`, `segments[]` (`id`, `start`, `end`, `text`) and `words[]` (`word`, `start`, `end`), all times in seconds

**Configuration:**

```yaml
transcribe:
  enabled: true
  # model: local/whisper-tiny # gateway model id
  require_approval: false # optional. Unset = no approval
```

---

### TextToVideo Tool

Render a video clip from a text prompt and save it as an MP4 file. With a portrait and an audio clip the render is a lip-synced talking clip - the face
half of the desktop's Content workflow, with `TextToSpeech` as the voice half. The clip is generated behind the gateway's Videos API (`/v1/videos`) with
`text_to_video.model` for prompt renders (default `elevenlabs/veo-3.1-fast-generate-001`) or `text_to_video.avatar_model` for lip-synced renders
(default `elevenlabs/creatify-aurora`). The CLI holds no provider key, the gateway does. Avatar renders upload the user's
face and voice to a third-party provider, so the tool is disabled by default: while `text_to_video.enabled` is false the tool definition is not sent to
the LLM at all. See [text-to-video](text-to-video.md) for setup, the size rules and the upload limit.

**Parameters:**

- `prompt` (required unless `audio` is given): Description of the shot. For avatar renders it describes framing only - the dialogue
  comes from the audio clip
- `seconds` (optional): Clip length in seconds as a string. Providers accept a limited set of values. Ignored when `audio` is present
- `size` (optional): Output resolution as `widthxheight` (e.g. `720x1280` portrait or `1280x720` landscape), passed through verbatim. Omitted means the
  provider default. `creatify-aurora` renders 480p or 720p only and keeps the portrait's aspect ratio
- `avatar` (optional): The name of an avatar in the library (`~/.infer/avatars/<name>/`. See `infer avatars list`), or a bare
  file name of a .png, .jpg, .jpeg or .webp portrait in the working directory. Required with `audio`. With `audio` the avatar's
  first image is lip-synced. Without it a library avatar's images all go as `reference_images` (Veo takes at most 3), while a bare
  file becomes the first frame
- `audio` (optional): Bare file name of a `.wav` or `.mp3` clip that drives the render, looked up in the working directory then in the
  `TextToSpeech` output directory. Requires `avatar`
- `output_path` (optional): Bare file name (no directories or absolute paths) for the generated MP4, placed inside
  `text_to_video.output_dir`. Defaults to a timestamped file

**Configuration:**

```yaml
text_to_video:
  enabled: true
  # model: elevenlabs/veo-3.1-fast-generate-001 # prompt renders
  # avatar_model: elevenlabs/creatify-aurora     # lip-synced avatar renders
  # size: 720x1280                    # optional widthxheight passthrough
  # output_dir: <media root>/video
  # timeout: 900                      # whole-render timeout (seconds)
  # poll_interval: 5                  # job status poll cadence (seconds)
  require_approval: false # optional. Unset = no approval, like the image tools
```

---

### VideoToSFX Tool

Score a video clip through the gateway's SFX API (`POST /v1/audio/sfx`, a `multipart/form-data` form with the clip as its `video` part) and save the
wanted track as an audio file - the sound that fits the picture, from the video-to-sfx provider (default `mirelo/sfx-2.0`) behind the same endpoint
`TextToSFX` uses for text prompts. The clip itself drives the result, so `prompt` only guides the sound. The user's footage is uploaded to a third
party, so the tool is disabled by default: while `video_to_sfx.enabled` is false the tool definition is not sent to the LLM at all. The request
deadline covers the upload plus the gateway's 150 s scoring budget, and a clip over the gateway's `SERVER_MAX_REQUEST_BODY_SIZE` comes back as a
`413` whose message names that limit.

**Parameters:**

- `video` (required): Bare file name of a `.mov`, `.mp4`, `.m4v` or `.webm` clip, looked up in the working directory, then in the
  `TextToVideo` output directory
- `prompt` (optional): Guidance on the sound - the video itself drives the result
- `seconds` (optional): Length of the scored window in seconds (at least 1), counted from `start_seconds` - both omitted score the whole clip
- `start_seconds` (optional): Offset in seconds where the scored window starts - omitted scores from the beginning
- `track` (optional): What comes back - `mix` (default, the generated sound with any kept speech), `sfx` (the generated sound alone) or
  `speech` (the clip's own dialogue). A clip without dialogue has no `speech` track
- `preserve_speech` (optional): `true` to keep the clip's dialogue under the generated sound
- `output_path` (optional): Bare file name (no directories or absolute paths) for the saved audio, placed inside `video_to_sfx.output_dir` and
  carrying the returned audio's extension. Defaults to a timestamped file

**Configuration:**

```yaml
video_to_sfx:
  enabled: true
  # model: mirelo/sfx-2.0
  # output_dir: <media root>/sfx
  require_approval: false # optional - unset = no approval, like the other media tools
```

---

### CreateAvatar Tool

Create an avatar in the TextToVideo library (`~/.infer/avatars/<name>/`) from a photo: the agent-side twin of `infer avatars create`.
The photo is stored as `01-front` (a JPEG upright and without metadata) and each requested angle is generated from it with
`tools.image_edit.model`, so the photo goes to that provider. Registered only when both `text_to_video.enabled` and
`text_to_video.create_avatar` are true, and it requires approval by default (`text_to_video.require_approval` overrides).
See [text-to-video](text-to-video.md#createavatar-tool).

**Parameters:**

- `name` (required): Bare name of the new avatar. An existing name fails, nothing is overwritten
- `photo` (required): Bare file name of a `.png`, `.jpg`, `.jpeg` or `.webp` photo, looked up in the working directory, then in the
  session's artifacts directory. Absolute paths, directories and `..` are rejected
- `angles` (optional): Views to generate - `three-quarter-left`, `three-quarter-right`, `left-profile`, `right-profile`. Defaults to
  both three-quarter views, `[]` stores the photo only
- `quality` (optional): `auto`, `low`, `medium`, `high` (default) or `standard`
- `size` (optional): Generated image size as `WIDTHxHEIGHT` or `auto` (default `1024x1536`)

**Configuration:**

```yaml
# ~/.infer/config.yaml
text_to_video:
  enabled: true
  create_avatar: true
```

```yaml
# ~/.infer/tools.yaml
tools:
  image_edit:
    enabled: true              # needed to generate angles
    model: openai/gpt-image-2
```

---

### DubVideo Tool

Dub a video clip: the provider generates the sound that fits the clip and re-renders the clip with
that sound as its new soundtrack, and the finished MP4 is saved - the sound half of the desktop's
Content workflow, with `TextToVideo` as the face half and `TextToSpeech` as the voice half. The dub
runs behind the gateway's Videos API (`/v1/videos`) with `video_to_sfx.model` (default
`mirelo/sfx-2.0`). The CLI holds no provider key, the gateway does. The clip is uploaded to a
third-party provider, so the tool is disabled by default: while `video_to_sfx.enabled` and
`video_to_sfx.dub` are not both true the tool definition is not sent to the LLM at all. Mirelo lays
only the generated mix onto the clip - the separated speech and sfx tracks are not available on a
dubbed clip, so the tool offers no `track` parameter. See
[text-to-video](text-to-video.md#dubbing) for setup.

**Parameters:**

- `video` (required): Bare file name (no directories or absolute paths) of a `.mov`, `.mp4`, `.m4v`
  or `.webm` clip, looked up in the working directory, then in the TextToVideo output directory, so
  a clip TextToVideo previously rendered can be passed directly by its file name
- `prompt` (optional): Description of the sound (e.g. a busy cafe hubbub, a tense orchestral
  underscore) - the clip itself drives the result, the prompt is only guidance
- `preserve_speech` (optional): `true` to keep the clip's own dialogue under the generated sound
- `start_seconds` (optional): Offset in seconds where the dubbed window starts - omitted dubs from the beginning
- `output_path` (optional): Bare file name (no directories or absolute paths) for the dubbed MP4,
  placed inside `text_to_video.output_dir`. Defaults to a timestamped file

**Configuration:**

```yaml
video_to_sfx:
  enabled: true
  dub: true
  # model: mirelo/sfx-2.0 # gateway provider/model id
  # require_approval: true # optional - unset = no approval, shared with VideoToSFX
```

---

## Vision Tools

### Computer Tool

`Computer` is the action-based desktop tool, enabled by `computer_use.enabled`.

- `accessibility` - preferred first observation. Returns compact `{role,label,state,bbox}` elements
  for the frontmost application or another target. Bounding boxes use the same frame coordinate space
  as screenshots and pointer actions. Read-only. No screenshot or vision annotator is invoked.
- `press` - performs the accessibility `press` action on the first element with an exact `label`,
  without moving the cursor or taking a screenshot.
- `screenshot` - captures a fresh screen image or a native-resolution `region`. Use this when the
  accessibility result says the tree is empty, unavailable, unsupported, or insufficient.
- `cursor`, `move`, `click`, `double_click`, `triple_click`, `scroll`, `type`, and `key` - inspect or
  operate the pointer and keyboard.

The `accessibility` and `press` actions accept an optional `target`: `frontmost` (default), `dock` and
`menubar` (macOS only), `pid:<number>`, `app:<name>`, or a bare application name. `press` also requires the exact
`label` returned by `accessibility`.

Under `computer_use.approval: destructive`, `accessibility`, `screenshot`, and `cursor` bypass
approval. `press` and the input actions require approval.

### RecordStart and RecordStop Tools

Record the screen to an MP4 file (H.264, `yuv420p`, plays in browsers and QuickTime). Enabled by
`computer_use.recording.enabled` (off by default. See
[Configuration Reference](configuration-reference.md#screen-recording-computer_useyaml)).

**RecordStart parameters:**

- `mode` (optional): `screen` (default, the entire primary display), `window`, or `region`
- `window` (`mode=window` only): `frontmost` (default), `app:<name>`, `pid:<number>`, or a bare
  application name - the same syntax as the `Computer` tool's `target`
- `region` (`mode=region` only): `{x, y, width, height}` in the frame coordinate space, the same space
  as `Computer` screenshots and accessibility bounding boxes

```json
{"mode": "screen"}
{"mode": "window", "window": "app:Safari"}
{"mode": "region", "region": {"x": 0, "y": 80, "width": 1280, "height": 720}}
```

`RecordStart` returns the file path and the captured rectangle, then keeps recording in the background.
`RecordStop` takes no arguments and returns the path, duration, and size. Behaviour:

- One recording at a time, machine wide: a second `RecordStart` (from this or any other `infer`
  process, which holds `~/.infer/run/screen-recording.lock` while its ffmpeg runs), or `RecordStop`
  with nothing recording, returns an error and leaves the active recording alone.
- A running recording is a background job (kind `recording`): it is listed in `/tasks`, and a
  headless run waits for it, up to `a2a.task.agent_mode_max_wait_seconds`, instead of exiting, so
  a follow-up `run_agent_input` frame on stdin can ask for `RecordStop` in the same process. A recording that
  stops on its own (the max duration, an ffmpeg exit, or a stop from `/tasks`) queues a note asking
  the agent to collect it with `RecordStop`.
- A recording stops and finalizes itself at `computer_use.recording.max_duration` (default 120s);
  `RecordStop` still returns that file. Before one starts, the oldest recordings are deleted until
  the directory fits `computer_use.recording.max_storage_mb` (default 1024).
- When the CLI exits (normal exit, Ctrl+C, SIGTERM) an active recording is finalized, and no ffmpeg
  process is left behind. Call `RecordStop` in the same session: channel and scheduled runs each
  start a fresh process. `infer tools execute` refuses both tools.
- `window` mode records the window's bounds at the moment the recording starts. Anything drawn over
  that area is recorded too, and moving the window does not move the capture.
- Files go to `recordings/<timestamp>.mp4` under the [media root](directory-structure.md#media-directories) unless `output_dir` is set.
- The chat status bar shows `● REC` while a recording runs.

**Requirements:** ffmpeg with libx264 and the platform's screen grabber. The recorder uses `ffmpeg`
from `PATH`, otherwise installs the prebuilt binary into `~/.infer/bin/tools` (upgraded when its sha256 no longer matches the release).

- macOS: your terminal app needs the Screen Recording permission, plus Accessibility for `window` mode
  (System Settings > Privacy & Security).
- Linux: an X11 session (`x11grab`). Wayland is not supported yet.
- Windows: `gdigrab`, no extra permission.

`RecordStart` requires approval, except in auto-accept mode or with
`computer_use.recording.require_approval: false`: chat prompts, and headless follows
`approval_behaviour` (IPC with `--require-approval`, otherwise blocked). Unattended runs with no
approver (CI on a virtual display) set `INFER_COMPUTER_USE_RECORDING_REQUIRE_APPROVAL=false`, after
which `RecordStart` follows `computer_use.approval` like `RecordStop`. `RecordStop` follows
`computer_use.approval`: under `destructive` it counts as an observation and bypasses approval;
under `always` it requires it.

### GetLatestFrame Tool

Fetch the most recent frame from a named frame source: the built-in `screen` source (computer-use
screenshot streaming) or any directory source configured under `vision.sources` (e.g. camera frames
written to disk). Enabled whenever at least one frame source is registered.

**Parameters:**

- `source` (optional): Frame source name. Defaults to the only registered source, or `screen` when
  several exist.
- `format` (optional): `regular` (raw image attached) or `annotated` (scene summary + numbered
  elements with bounding boxes, produced by the configured `vision.annotator`, replacing the image).
  When omitted: `annotated` if an annotator is configured, otherwise `regular`.
- `region` (optional): Zoom into a sub-region (screen source only), as `{x, y, width, height}` with all four
  required. The region is re-captured at native resolution, so small UI (Dock icons, dense toolbars) becomes
  readable. Coordinates are in the same frame space as `Computer` pointer actions and prior annotations, and
  returned element coordinates are translated back into that space.

For the `screen` source, annotated output includes element centers usable with the `Computer` tool's `click` action.
Annotated frames carry no base64 - the text replaces the image, so text-only models can use the tool
directly. Vision models can always request `format: regular`.

### ImageDecode Tool

Load an arbitrary local image file or http(s) URL, optionally answering a specific question about it.
Read-only, no approval required, and always available. With a `vision.annotator` configured it also
returns a text description for text-only models (see [Configuration Reference](configuration-reference.md#vision-settings)).

**Parameters:**

- `image` (required): Local file path or http(s) URL of the image
- `prompt` (optional): A question to answer about the image

---

## Accessibility Provider

Native calls run in a short-lived helper process using JSON over standard I/O. A helper crash, timeout,
missing permission, or unavailable tree returns screenshot fallback guidance to the agent instead of
terminating the CLI.

- **macOS** - PureGo calls CoreFoundation, CoreGraphics, and AXUIElement directly, with no cgo, Swift, or
  Objective-C source. Grant the `infer` process permission in System Settings > Privacy & Security >
  Accessibility.
- **Linux (X11)** - the provider speaks AT-SPI2 over D-Bus in pure Go, with no cgo or libatspi. It needs a
  session D-Bus and `at-spi2-core`, whose bus launcher and registry are D-Bus activated, so
  `xvfb-run dbus-run-session` is enough on a virtual display. GTK 3 and WebKitGTK apps load the AT-SPI
  bridge on their own, and web content in a Tauri app appears with screen bounding boxes. `NO_AT_BRIDGE=1`
  in an app's environment turns its bridge off and hides it from the tree. `frontmost`, `app:<name>` and
  bare names resolve through the window manager, or through the X root window when none runs. `dock` and
  `menubar` are macOS-only. Wayland sessions report `unsupported` for now, like recording. `at-spi2-core`
  2.52 (Ubuntu 24.04) is the known-good minimum - the walker uses `GetChildren`, `GetInterfaces` and
  `NActions`, and older stacks report `unavailable`.
- **Windows** - no provider yet. Accessibility actions report `unsupported` while the other `Computer`
  actions keep working.

`press` performs the element's `press`, `click` or `activate` action, or its only named action (a web
link's `jump`). The `accessibility` result lists that action as `press` on every platform.

---

## Workflow Tools

### TodoWrite Tool

Create and manage structured task lists for LLM-assisted development workflows.

**Parameters:**

- `todos` (required): Array of todo items with status tracking
  - `id` (optional): Unique identifier for the task (auto-generated when omitted)
  - `content` (required): Task description
  - `status` (required): Task status - "pending", "in_progress", or "completed"

**Features:**

- **Structured Task Management**: Organized task tracking with status
- **Real-time Updates**: Mark tasks as in_progress/completed during execution
- **Time per task**: the CLI stamps each task when it starts and when it completes, so a run shows where its
  time went. The model cannot set or change these times
- **Progress Tracking**: Visual representation of task completion
- **LLM Integration**: Designed for LLM-assisted development workflows

**Security:**

- **No File System Access**: Pure memory-based operation
- **Validation**: Validates todo structure and status values
- **Size Limits**: Configurable limits on todo list size

**Example:**

```json
{
  "todos": [
    {
      "id": "1",
      "content": "Update README with new tool documentation",
      "status": "in_progress"
    },
    {
      "id": "2",
      "content": "Add test cases for new features",
      "status": "pending"
    }
  ]
}
```

**Time per task:**

The session keeps three times on every task, matched by its `id` from one call to the next. A task without an
`id` gets a new one on every call, so its time starts over.

- `started_at` - when the stretch the task is in progress for began. Absent while it is not in progress, and
  while the agent waits on the user - a question, an approval - since that is not time worked. The stretch
  that ended goes into `elapsed_ms`, and a new one starts once the user answered
- `completed_at` - when it was completed. Absent until then, and again when it is reopened
- `elapsed_ms` - the time it spent in progress over every stretch that has ended. A task put back to pending
  and started again adds to it

The chat shows the time beside a completed task and counts it up beside the one in progress. A headless run
carries the three fields on each item of its `todos` state, so a client adds the time since `started_at` to
`elapsed_ms` for the task in progress. When a run ends, the `result` of its `RUN_FINISHED` event reports
`todoTimes`: `runMs`, the run's wall time, `todos` with the `ms` each task was in progress for during the
run, and `outsideMs`, the time no task was in progress. The parts add up to `runMs`. Time waiting for an
approval counts for the task in progress. A run that never called `TodoWrite` reports no `todoTimes`.

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  todo_write:
    enabled: true
    require_approval: false
```

### RequestPlanApproval Tool

Submits a finalized plan for user approval and persists it as a
Markdown file under `<configDir>/plans/`. Available only when the agent
is in **Plan Mode** (toggle via Shift+Tab in the chat TUI).

> **📖 For the full plan-mode workflow, see [Plan Mode Guide](plan-mode.md).**

**How it works:**

- The plan is written atomically to `<configDir>/plans/<YYYY-MM-DD-HHMMSS>-<slug>.md` (e.g. `~/.infer/plans/2026-04-27-103015-add-login-flow.md`).
- The chat TUI shows the rendered plan with **Accept** (auto-accept mode), **Reject**, and **Approve Each Step** (standard mode) options.
- On accept, the agent switches out of plan mode and executes the plan.
- On reject, the file remains on disk as an audit trail. The user can reply with feedback and the agent re-iterates.
- The LLM is instructed to ask clarifying questions in normal assistant turns first, and only call this tool when the plan is complete.

**Parameters:**

- `title` (required): A short human-readable phrase (≤ 60 chars, no
  slashes or `..`). Becomes the H1 heading of the saved file and the
  basis of the filename slug.
- `plan` (required): The full plan as Markdown. Use H2 sections in this
  order - `## Context`, `## Files to Modify`, `## Current Code`,
  `## Changes`, `## Performance Impact`, `## Critical Files`,
  `## Edge Cases`, `## Verification`. Omit any section that is not
  applicable.

**Example:**

```json
{
  "title": "Add login flow",
  "plan": "## Context\n\nUsers can't sign in...\n\n## Files to Modify\n\n- internal/auth/login.go - add handler\n\n## Verification\n\nRun `task test`."
}
```

**Configuration:**

The tool is auto-registered and always enabled in plan mode. No config knobs.

### RequestApproval Tool

Asks the user to override a tool call the LLM judge rejected (Auto+Judge mode or
`tools.safety.approval_behaviour: judge`). Every judge rejection result hints at
this tool. See [Judge Mode](judge-mode.md#overriding-a-rejection-requestapproval).

**How it works:**

- Only calls the judge actually rejected can be escalated, and each one only once.
- The chat TUI shows the regular approval box for the rejected call, with the
  judge's reason and the model's justification above it.
- Approve arms a one-shot bypass: the model re-issues the identical call and it runs
  without a judge call. Reject returns the decision to the model as a tool result;
  the turn continues.
- Headless runs have no approver, so the tool returns `status: no_approver` and the
  model is told not to retry.

**Parameters:**

- `tool` (required): Name of the rejected tool.
- `arguments` (required): The exact arguments of the rejected call (`{}` if none).
- `what` (required): What permission is needed, one sentence.
- `why` (required): Why the action serves the user's request.

**Example:**

```json
{
  "tool": "Bash",
  "arguments": { "command": "git push origin feature" },
  "what": "push the feature branch",
  "why": "the user asked me to ship the change"
}
```

**Configuration:**

Auto-registered and always advertised. The description is overridable in
`prompts.yaml` under `tools.RequestApproval`.

### Schedule Tool

Create recurring or one-off tasks that the agent runs on a cron schedule and
delivers back through the messaging channel that triggered the current session
(e.g. Telegram). Useful for "send me X every morning" or "remind me at 6pm
today to call mum" - initiated from a chat with the bot.

> **📖 For an end-to-end walkthrough, see [Scheduling Guide](scheduling.md).**

**How it works:**

- Each scheduled job is persisted through the configured storage backend. The default jsonl backend stores it as a YAML file under `~/.infer/schedules/`.
- The `infer daemon` process hosts the scheduler and polls storage every 2s, so newly created jobs fire without a restart.
- Each fire spawns a brand-new `infer headless` session - no context carries between runs. Make prompts specific and
  self-contained. A run record (`session_id`, `status`, `error`, timestamps) is persisted per fire, so job output is
  readable from storage.
- Channel + recipient are derived automatically from the current session ID -
  the LLM never passes them. From a channel-driven session the job delivers its
  output back to that channel. From any other session the job is record-only.
- One-off jobs (`run_once: true`) are deleted automatically after their first fire.

**Disabled by default.** Enable in config under `tools.schedule.enabled: true`.

**Parameters:**

- `operation` (required): One of `create`, `list`, `get`, `update`, `delete`.
- `job_id`: Required for `get`, `update`, `delete`.
- `cron_expression`: Required for `create`. Standard 5-field crontab or `@every <duration>`.
- `prompt`: Required for `create`. The task to give the agent on each fire.
- `run_once` (optional, default `false`): When true, the job is deleted after its first fire.
- `name`, `description`, `model`: Optional metadata. `model` overrides `agent.model` for that job.

The LLM is instructed to **always confirm with the user whether they want a
one-off or recurring job** before creating one - there is no safe default
for that decision.

**Example - recurring:**

```json
{
  "operation": "create",
  "cron_expression": "0 8 * * *",
  "prompt": "Find an inspiring quote for today and respond with the quote and its author. Keep it under 3 sentences.",
  "name": "Daily morning quote"
}
```

**Example - one-off reminder:**

```json
{
  "operation": "create",
  "cron_expression": "0 18 26 4 *",
  "prompt": "Remind me to call mum.",
  "run_once": true,
  "name": "Call mum reminder"
}
```

**Example - list:**

```json
{ "operation": "list" }
```

**Example - delete:**

```json
{ "operation": "delete", "job_id": "0a1b2c3d-..." }
```

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  schedule:
    enabled: false              # disabled by default
    require_approval: true      # require approval by default
    max_jobs: 100
```

**Security:**

- **Approval required by default** - the LLM cannot create/modify schedules without user confirmation.
- **Channel must be configured for delivery** - a channel-driven session that references a channel not enabled in
  `channels.<name>.enabled` errors out instead of silently skipping delivery.
- **Daemon-bound execution** - jobs only fire while `infer daemon` is running.

---

### SendEmail Tool

Send an email to the user through a configured mail provider. It closes the loop for headless, scheduled and
channel-driven runs that end with "deliver this report to me": the agent writes the report, then mails it.

**Disabled by default.** Enable in config under `tools.send_email.enabled: true` and configure a provider.

**Parameters:**

- `to` (optional): Recipient address. Omitted, the configured `default_recipient` is used.
- `subject` (required), `body` (required): Subject line and body. Set `html: true` when the body is HTML.
- `attachments` (optional): Paths of files inside the current session's artifacts directory
  (`~/.infer/projects/<slug>/artifacts/<session>`), where WebFetch downloads and Write-saved reports land.

**Example - shopping report:**

> Compare the three laptops in my shortlist, save the comparison as `laptops.html` in the artifacts directory,
> and email it to me with a two-line summary.

The agent writes the file, then calls:

```json
{
  "subject": "Laptop shortlist comparison",
  "body": "<p>The X1 wins on battery, the Zephyrus on GPU. Full table attached.</p>",
  "html": true,
  "attachments": ["/Users/me/.infer/projects/my-project/artifacts/session-123/laptops.html"]
}
```

**Configuration:**

```yaml
# ~/.infer/tools.yaml
tools:
  send_email:
    enabled: false              # disabled by default
    require_approval: true      # require approval by default
    provider: smtp              # smtp or http
    from: agent@example.com
    default_recipient: me@example.com
    allowed_recipients:         # full addresses or bare domains
      - team@example.com
      - example.org
    smtp:
      host: smtp.example.com
      port: 587
      tls: starttls             # starttls, tls or none
      username: agent@example.com
      password: ${SMTP_PASSWORD}
```

The `http` provider posts `{to, subject, text, html, attachments: [{filename, content_type, content}]}` with
base64 content to a JSON mail API. The shape matches AgentMail's send endpoint, so an agent inbox works by config
alone. `bearer_token` becomes the `Authorization: Bearer` header, and `headers` carries any other credential and
wins over it:

```yaml
tools:
  send_email:
    enabled: true
    provider: http
    default_recipient: me@example.com
    http:
      url: https://api.agentmail.to/v0/inboxes/${AGENTMAIL_INBOX_ID}/messages/send
      bearer_token: ${AGENTMAIL_API_KEY}
```

The same inbox by environment alone, which is how a workspace pod without a `tools.yaml` gets it:

```bash
INFER_TOOLS_SEND_EMAIL_ENABLED=true
INFER_TOOLS_SEND_EMAIL_PROVIDER=http
INFER_TOOLS_SEND_EMAIL_HTTP_URL=https://api.agentmail.to/v0/inboxes/agent@agentmail.to/messages/send
INFER_TOOLS_SEND_EMAIL_HTTP_BEARER_TOKEN=am_...
INFER_TOOLS_SEND_EMAIL_DEFAULT_RECIPIENT=me@example.com
```

**Security:**

- **Approval required by default** - sending is an external publish action, like Write and Schedule.
- **Recipient allow-list** - `default_recipient` is always allowed. Any other address must match an entry of
  `allowed_recipients` exactly or by domain. An unlisted address fails the call without prompting, and the list can
  only be widened by editing the userspace `tools.yaml`.
- **Attachments stay in the session artifacts directory** - a path that resolves outside it, symlinks included,
  is rejected.
- **Credentials never reach the model** - keep them in env vars or `${VAR}` references. Tool results carry only
  the recipient, subject, attachment count and provider, and `infer config get` masks `password`, `api_key` and
  header values.

---

## Agent-to-Agent Communication

The A2A (Agent-to-Agent) tools enable communication between the CLI client and specialized A2A server
agents, allowing for task delegation, distributed processing, and agent coordination.

> **📖 For detailed configuration instructions, see [A2A Agents Configuration Guide](agents-configuration.md)**

### A2A_SubmitTask Tool

Submit tasks to specialized A2A agents for distributed processing.

**Parameters:**

- `agent_url` (required): URL of the A2A agent server
- `task_description` (required): Description of the task to perform
- `context_id` (optional): Context ID from an earlier task to continue that conversation with the agent. Omitting it starts an independent task
- `tenant` (optional): The agent to address behind a gateway that fronts several agents, taken from the `tenant` of an
  interface on the gateway's agent card

**Features:**

- **Task Delegation**: Submit complex tasks to specialized agents
- **Task Continuity**: Continue an earlier task's conversation by passing its `context_id`
- **Task Tracking**: Automatic tracking of submitted tasks with IDs
- **Error Handling**: Comprehensive error reporting and retry logic

**Examples:**

- Code analysis: `agent_url: "http://security-agent:8080", task_description: "Analyze codebase for security vulnerabilities"`
- Documentation: `agent_url: "http://docs-agent:8080", task_description: "Generate API documentation"`
- Testing: `agent_url: "http://test-agent:8080", task_description: "Create unit tests for UserService class"`

---

### A2A_QueryAgent Tool

Retrieve agent capabilities and metadata for discovery and validation.

**Parameters:**

- `agent_url` (required): URL of the A2A agent to query

**Features:**

- **Agent Discovery**: Query agent capabilities and supported task types
- **Health Checks**: Verify agent availability and status
- **Metadata Retrieval**: Get agent configuration and feature information
- **Connection Validation**: Test connectivity before task submission

**Examples:**

- Capability check: `agent_url: "http://agent:8080"` - Returns agent card with available features
- Health status: Query agent before submitting critical tasks

---

### A2A_QueryTask Tool

Query the status and results of previously submitted tasks.

**Parameters:**

- `agent_url` (required): URL of the A2A agent server
- `context_id` (required): Context ID for the task
- `task_id` (required): ID of the task to query

**Features:**

- **Status Monitoring**: Check task completion status and progress
- **Result Retrieval**: Access task outputs and generated content
- **Error Diagnostics**: Get detailed error information for failed tasks
- **Artifact Discovery**: List available artifacts from completed tasks

**Examples:**

- Status check: `agent_url: "http://agent:8080", context_id: "ctx-123", task_id: "task-456"`
- Result access: Retrieve task outputs and completion details

---

## A2A Workflow Example

```text
1. Query agent capabilities:        A2A_QueryAgent
2. Submit task for processing:      A2A_SubmitTask
3. Wait for the completion notification, which arrives automatically
```

`A2A_QueryTask` is for tasks that are no longer polled in the background - it is refused while the
background poller owns the task.

## A2A Configuration

A2A tools are configured in the `a2a.tools` block of `config.yaml`:

```yaml
a2a:
  enabled: true
  tools:
    submit_task:
      enabled: true
      require_approval: true
    query_agent:
      enabled: true
      require_approval: false
    query_task:
      enabled: true
      require_approval: false
```

**Note:** Artifact downloads from A2A tasks are handled via the WebFetch tool with `download=true`.
Files are automatically saved to the per-session artifacts directory
`~/.infer/projects/<project-slug>/artifacts/<session-id>/` with the filename extracted from the download URL.

## A2A Use Cases

- **Code Analysis**: Submit codebases to security or quality analysis agents
- **Documentation Generation**: Generate API docs, README files, or technical documentation
- **Testing**: Create comprehensive test suites with specialized testing agents
- **Data Processing**: Process large datasets with specialized data analysis agents
- **Content Creation**: Generate content with specialized writing or design agents

For detailed A2A documentation and examples, see [A2A Agents Configuration Guide](agents-configuration.md).

## Custom Tools

Add your own tools in any language by placing one YAML manifest per tool in `~/.infer/tools/`, or in a project's
`.infer/tools/` or `.agents/tools/`. infer runs the manifest's command with the call's arguments as JSON on stdin and
returns its stdout. Custom tools follow the same agent modes and approval flow as the tools above, and project tools
always need approval. See the [Custom Tools guide](custom-tools.md).

---

[← Back to README](../README.md)
