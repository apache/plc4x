---
name: agent-knowledge
description: Use when adding or changing agent instructions (AGENTS.md, .agents/rules, .agents/skills) or deciding where a piece of knowledge for agents belongs.
---
<!-- GENERATED from .agents/skills/agent-knowledge/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Agent knowledge

Layout and generation: [.agents/README.md](../../README.md).

## Where it belongs

| Knowledge                                                  | Home                                                          |
|------------------------------------------------------------|---------------------------------------------------------------|
| How the project works, for humans and agents               | the website (`website/asciidoc/modules/developers/pages/`), a module README |
| A rule for every change                                    | `AGENTS.md`, kept short: it is loaded in every session        |
| A rule a reviewer can check in a diff, commit or PR title  | `AGENTS.md`, heading ending in *(review-critical)*            |
| A rule for certain files                                   | `.agents/rules/<area>.md` with `paths:` and `applyTo:`        |
| A procedure                                                | `.agents/skills/<name>/SKILL.md`                              |
| Plans, progress, decisions under discussion                | the GitHub issue, the PR or the dev list; never the repository |
| Personal preferences                                       | the contributor's own agent settings, never the repository    |

## Keep the context small

- Loaded every session: `AGENTS.md`, `CLAUDE.md`, and every skill's `name` + `description`. A path rule loads
  only when a matching file is read; a skill body only when it is used.
- So: one sentence per description saying *when* to use it; never a rule without `paths:`; area detail goes
  into a path rule, how-to into a skill.
- A path rule loads when a matching file is **read**, not when a command changes one: a rule about a command's
  effect also needs a one-line pointer in `AGENTS.md`.
- State facts the code can confirm (profile names, paths, commands) and check each one against the current
  `pom.xml` and sources before writing it; link to the website instead of copying it.
- Moving text between files loses nothing: every line of the old version lands somewhere or is dropped on
  purpose.

## Checklist for a new rule or skill

1. Frontmatter first (`paths:` + `applyTo:` for a rule; `name` = directory name + `description` for a skill),
   then the Apache license header, then the content.
2. A new rule: add it to the area list in `AGENTS.md`. A new skill: add it to "Task → Skill Routing".
3. `.agents/sync-adapters.sh`, then `--check`; commit sources and copies together.
