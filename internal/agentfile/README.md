# agentfile

**What** - the Markdown agent file capability: the name rules, the role templates `infer agents create` renders an
agent from, the write that keeps the replaced version under `.revisions/`, and the list and revert of those versions.
**Why** - an agent's file is the only copy of its instructions, so authoring it needs one owner that never writes
over a version without keeping it, and that owner is not the tool registry.
**How** - `templates.go` validates the name and renders and writes the file, `revisions.go` keeps, lists and reverts
versions. `infer agents` drives both and the `tools` loader shares the name rules.

## Related

- [Subagents](../../docs/subagents.md)
