---
title: Skills
description: Ship instructions for the agents that use your application in a skills/ tree, served through the MCP Skills extension and costing a model nothing until a host activates one.
sidebar:
  order: 7
---

A tool's description tells a model what one operation does. It is a poor place
to say which operations to call in which order, or why: every description sits
in the model's context on every turn, used or not, and a bundled tool's
description is already a list of actions. Knowledge of a workflow, such as
"read the room before bidding, and bids are in dollars, not cents", belongs in a
**skill**. A host reads a skill's name and description, and loads the rest only
when it decides the skill is relevant, so a skill costs the model nothing until
then.

An application ships skills in a `skills/` tree, and the MCP endpoint serves
them through the MCP Skills extension (`io.modelcontextprotocol/skills`):

```toml
# popcornweb.toml
[generate]
resources = ["resources"]
tools = ["tools"]
pages = ["pages"]
skills = ["skills"]
```

```markdown
<!-- skills/todo-triage/SKILL.md -->
---
name: todo-triage
description: Use when the person asks to clean up, review or prioritise their todo list.
---

# Triage a todo list

1. Read `todos.list` first. It returns every item with its `id` and `done` flag.
2. For each finished item, call `todos.write` with `action: "toggle"` only if
   `done` is still false. Toggling twice reopens the item.
3. Ask the person before calling `todos.delete`. It cannot be undone.

Report what changed in one sentence per item.
```

That is a complete skill. Each skill is a directory holding `SKILL.md`, which
begins with YAML frontmatter, and any supporting files beside it, such as a
`references/` directory the instructions point at.

## What generation checks

`pw generate` validates every skill the way a host would, so a skill a host
would refuse never ships. The frontmatter needs a `name` and a `description`.
The name must match the skill's directory, because a host reads the name from
the URI, and must be lowercase letters, digits and single hyphens, at most 64
characters. The description is what a host shows the model to decide whether to
use the skill, so it must say when, in at most 1024 characters. A skill may hold
up to 512 files and 16 MiB, and a `SKILL.md` inside another skill's directory is
refused, since a skill inside a skill has no meaning.

Files whose names start with `.` or `_` are left out, as `go:embed` would leave
them out. Everything else is embedded in the binary, with a SHA-256 digest of
each file computed at startup, so the manifest a host reads always describes
exactly what is served. The package is linked into the application
automatically; there is nothing to import.

## How a host reads them

When the application has at least one skill, `server/discover` declares the
Skills extension, and the endpoint answers `skills/list` and `skills/get`. A
skill's URI is its path below the root: `skills/todo-triage/` is
`skill://todo-triage/SKILL.md`, and a nested `skills/billing/refunds/` is
`skill://billing/refunds/SKILL.md`, whose name must be `refunds`. The listing
carries each skill's frontmatter and every file's URI, digest and size, so a
host can cache them and tell when one changed.

A host reads a file with an ordinary `resources/read` of its `skill://` URI.
Text arrives as text and anything else as base64. Reading `SKILL.md` does not
activate the skill; that remains the host's decision.

Skills are the same for every caller, and their listings are marked publicly
cacheable. On a protected endpoint a caller still has to be signed in to reach
them, but every caller who reaches the endpoint sees every skill.

## Writing a useful skill

Write the tool descriptions short and factual, and put the procedure in the
skill. The bundled tools are where this pays most. `todos.write` lists `add`
and `toggle` with one line each, and the skill is where you say when to use
which, and what to check first. Name operations by their IDs and bundles by
their tool names, exactly as `tools/list` shows them, so the model can match the
instruction to the tool.

Say what to confirm with the person. A host asks before a destructive call
anyway, but a skill can say that a step is irreversible before the model plans
around it.

## When not to use it

A skill is advice, not a gate. A client that does not implement the Skills
extension never sees it, and a model may ignore it. Anything that must hold,
such as "only the host may close a room", belongs in the tool's own code,
where it holds for every caller. Keep every tool usable from its description
alone, and use skills to make it used well.

Skills are public to every caller of the endpoint, so a skill carries no
secret and nothing specific to one person.

This tree is also not the `.claude/skills/` or `.agents/skills/` directory
`pw init` can create. That one teaches a coding agent how to **write** a Popcorn
Web application. A `skills/` tree teaches the agents that **use** this one.

The key itself is documented in
[Build Tool Configuration](/reference/build-configuration/#generate).
