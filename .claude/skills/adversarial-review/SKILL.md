---
name: adversarial-review
description: Use before pushing a change for review — run fresh-context reviewers that try to break the whole diff, triage and fix their findings, and repeat while a fix adds new behaviour.
---
<!-- GENERATED from .agents/skills/adversarial-review/SKILL.md by .agents/sync-adapters.sh. Edit the source, then run it. -->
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

# Adversarial review

Review locally, before the maintainers spend their time on it.

1. **Collect the whole diff** against the base, new files included (a plain `git diff` leaves out files never
   added). Without touching the real index:

   ```bash
   base=origin/develop
   mb=$(git merge-base "$base" HEAD) && idx=$(mktemp) &&
     cp "$(git rev-parse --git-path index)" "$idx" &&
     GIT_INDEX_FILE=$idx git add -A && GIT_INDEX_FILE=$idx git diff --cached -M "$mb" > /path/to/review.diff
   rm -f "$idx"
   ```

2. **Start a fresh reviewer** (a new session; ideally a different model than the one that wrote the change),
   read-only, with only the goal of the change, the diff path and the repository path. Never your own reasoning,
   test results or what you already checked: a reviewer given your conclusion agrees with it. Brief:

   > You are an adversarial code reviewer. Find the ways this change is wrong; do not confirm that it works.
   > Goal: <goal>. Diff: <path>. Repository: <path>, read any code you need. Check it against AGENTS.md and the
   > `.agents/rules/*.md` files whose `paths:` match the changed files. In particular: is every language that
   > implements the touched protocol updated or explained; is generated code regenerated rather than edited; can
   > malformed wire data crash, hang or exhaust memory; are resources and threads/goroutines released on every
   > path, errors included; do the tests fail without the change? For each finding give file:line, a concrete
   > failure scenario and a severity (high, medium, low). Do not modify any file.

3. **Triage** each finding against the code: reviewers are wrong too. A real bug gets a test that fails on it,
   then the fix; a rejected finding gets a one-line reason.
4. **Another round** with a new reviewer on the whole updated diff when a fix added behaviour or changed the
   design; mechanical fixes need none. After three rounds with high or medium findings still open, stop and hand
   the decision to the human.
5. In the PR body, one line per round: `Review round N (whole diff): found …; fixed …; rejected … (reason)`.
