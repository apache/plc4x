<!--
  Licensed to the Apache Software Foundation (ASF) under one
  or more contributor license agreements.  See the NOTICE file
  distributed with this work for additional information
  regarding copyright ownership.  The ASF licenses this file
  to you under the Apache License, Version 2.0 (the
  "License"); you may not use this file except in compliance
  with the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing,
  software distributed under the License is distributed on an
  "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
  KIND, either express or implied.  See the License for the
  specific language governing permissions and limitations
  under the License.
  -->

# `.agents/`: instructions for AI coding agents

What an AI agent (Claude Code, GitHub Copilot, Codex, …) needs to know about this repository is written once,
here and in [AGENTS.md](../AGENTS.md). Each tool gets generated copies in its own directory; nobody edits those.

## Layout

```
AGENTS.md                  Base rules for every change; read by most tools at session start. Keep it short.
CLAUDE.md                  Claude Code entry point: imports AGENTS.md
.agents/
├── rules/<area>.md        Rules for one area. Frontmatter: paths: (Claude Code) and applyTo: (Copilot), same globs
├── skills/<name>/SKILL.md Procedures, loaded on demand (frontmatter: name, description = when to use it)
└── sync-adapters.sh       Writes the copies below and checks the sources (--check changes nothing)
.claude/rules/, .claude/skills/                 generated copies for Claude Code
.github/instructions/<area>.instructions.md     generated copies for Copilot (code review and agents)
.github/copilot-instructions.md                 generated: index + the AGENTS.md sections marked *(review-critical)*
```

| Tool           | Reads                                                                                          |
|----------------|------------------------------------------------------------------------------------------------|
| Claude Code    | `CLAUDE.md` → `AGENTS.md`; `.claude/rules/` when a file matching `paths:` is read; `.claude/skills/` |
| GitHub Copilot | `AGENTS.md`, `.github/copilot-instructions.md`, `.github/instructions/` by `applyTo:`, `.agents/skills/` |
| Codex and others | `AGENTS.md`; `.agents/skills/` where supported                                              |

The copies are real files, not symlinks: symlinks are lost in some checkouts (Windows) and in the source
release archive. Every copy starts with a `GENERATED` note naming its source.

## Changing the content

1. Edit the source: `AGENTS.md`, `.agents/rules/<area>.md` or `.agents/skills/<name>/SKILL.md`. A new file
   starts with the frontmatter, then the Apache license header (copy one from a neighbour).
2. Run `.agents/sync-adapters.sh` and commit the sources and the copies together.
3. `.agents/sync-adapters.sh --check` must pass.

Where a piece of knowledge belongs, and how to keep the always-loaded part small: the `agent-knowledge` skill.
