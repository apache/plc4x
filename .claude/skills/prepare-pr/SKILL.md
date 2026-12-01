---
name: prepare-pr
description: Use before opening a pull request against apache/plc4x or pushing more commits to one — the self-check list (cross-language table, regenerated code, license headers, tests, release notes), the local review, the PR title and body, and how to handle review.
---
<!-- GENERATED from .agents/skills/prepare-pr/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Prepare a pull request

A handful of maintainers review every PR, often with hardware they have to set up first. A PR that is small,
complete in every language it touches and honest about what was tested is the one that gets merged.

## Before writing code

- First contribution: the contributor introduces themselves on `dev@plc4x.apache.org`
  ([contributing guide](https://plc4x.apache.org/plc4x/latest/developers/contributing.html#_ai_assisted_and_ai_generated_pull_requests)).
  That is the human's step; an agent asks, it does not post.
- A larger change (new driver, API change, new mspec feature) is discussed on the dev list or in a GitHub issue
  first.

## Self-check (the diff against `develop`)

1. **One change.** No unrelated reformatting, renames or dependency bumps; those go into their own PR.
2. **Every language** that implements the touched protocol or feature is covered or explained (AGENTS.md;
   `change-protocol` skill, inventory table).
3. **Generated code** regenerated and committed with its source; no hand edits in generated directories.
4. **Tests** that fail without the change; the commands from `build-and-test` run for every touched language.
5. **License header** on every new file; nothing copied from incompatible sources; a new dependency's license
   named (`dependencies` rule).
6. **Docs:** website page or matrix, generated configuration tables, `RELEASE_NOTES` for user-visible or
   incompatible changes; never `CHANGELOG.md`.
7. **Local review:** run the `adversarial-review` skill on the whole diff and fix what it finds before the first
   push, and again before a push that changes behaviour.

## Title and body

- Title: Conventional Commits (AGENTS.md), e.g. `fix(plc4go/s7): read the string length as unsigned`. It becomes
  the squash commit on `develop`.
- Body: `.github/pull_request_template.md`. "What does this change, and why?" in a few sentences; "How was it
  tested?" with the exact commands and their result, and what was not run. For a protocol or driver change, the
  language table. `Fixes #N` for an issue it closes. The checklist boxes are the human contributor's statements:
  leave them for the human.
- Generative-AI disclosure (AGENTS.md): when a generative AI tool helped, put `Generated-by: <tool> <version>` as
  a trailer in the commit message and say so in the PR body
  ([ASF guidance](https://www.apache.org/legal/generative-tooling.html)).

## During review

- Every push runs the workflows of the touched languages on shared ASF runners: push complete, locally reviewed
  fixes together, not one commit per comment.
- Answer each review comment in its thread with what changed (or why not); the reviewer resolves it.
- Rebase on `develop` only for a conflict; the PR is squash-merged, so fix-up commits are fine.
