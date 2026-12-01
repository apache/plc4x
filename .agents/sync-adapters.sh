#!/usr/bin/env bash
#
# Licensed to the Apache Software Foundation (ASF) under one
# or more contributor license agreements.  See the NOTICE file
# distributed with this work for additional information
# regarding copyright ownership.  The ASF licenses this file
# to you under the Apache License, Version 2.0 (the
# "License"); you may not use this file except in compliance
# with the License.  You may obtain a copy of the License at
#
#     https://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#
# Builds the per-tool copies of the agent content in .agents/ and AGENTS.md (see .agents/README.md):
#
#   .agents/rules/<area>.md         -> .claude/rules/<area>.md                       (Claude Code)
#                                   -> .github/instructions/<area>.instructions.md   (GitHub Copilot)
#   .agents/skills/<name>/SKILL.md  -> .claude/skills/<name>/SKILL.md                (Claude Code)
#   AGENTS.md                       -> .github/copilot-instructions.md               (GitHub Copilot: an index
#                                                                                     plus the sections marked
#                                                                                     *(review-critical)*)
#
# Copies, not symlinks: symlinks do not survive every checkout (Windows) or the source release archive.
# Each copy carries a GENERATED note; edit the source, never the copy.
#
# It also checks the sources: frontmatter, matching paths:/applyTo: globs, skill name = directory name,
# and the Apache license header.
#
# Usage: .agents/sync-adapters.sh [--check]
#   (no flag)  write the copies and remove the ones whose source is gone
#   --check    change nothing; list every problem and stale, missing or orphaned copy; exit 1 if any
#
# Plain bash 3.2 and POSIX awk, so it runs on macOS as well.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
cd "$root"

check=false
case "${1:-}" in
  --check) check=true ;;
  "") ;;
  *) echo "usage: $0 [--check]" >&2; exit 2 ;;
esac

problems=0
problem() { echo "problem: $1" >&2; problems=1; }
note() { # note <what>: a copy that differs; in --check mode that is a problem
  if $check; then problem "out of sync: $1"; else echo "$1"; fi
}

frontmatter() { # frontmatter <file>: the lines between the leading --- markers
  awk 'NR == 1 { if ($0 != "---") exit; next } $0 == "---" { exit } { print }' "$1"
}
value() { # value <key> <file>: a frontmatter value without quotes
  frontmatter "$2" | sed -n "s/^$1:[[:space:]]*//p" | head -n 1 | sed 's/^["'\'']//; s/["'\'']$//'
}

# copy_of <src>: the source's frontmatter, a GENERATED note, then the rest of the source.
copy_of() {
  awk -v src="$1" '
    function generated() { print "<!-- GENERATED from " src " by .agents/sync-adapters.sh. Edit the source, then run it. -->" }
    NR == 1 && $0 != "---" { generated(); print ""; body = 1 }
    { print }
    !body && NR > 1 && $0 == "---" { generated(); body = 1 }
  ' "$1"
}

# sync_file <dst> <content>: write <content> to <dst> unless it is already there.
sync_file() {
  local dst=$1 content=$2
  if [[ -f $dst && "$(cat "$dst")" == "$content" ]]; then return; fi
  note "generate $dst"
  $check && return
  mkdir -p "$(dirname "$dst")"
  printf '%s\n' "$content" >"$dst"
}

# remove_orphan <copy> <source>: remove a generated copy whose source is gone.
remove_orphan() {
  [[ -e $2 ]] && return
  grep -q '^<!-- GENERATED from \.agents/' "$1" 2>/dev/null || return 0
  note "remove $1 (no source $2)"
  $check || rm -f "$1"
}

license_ok() { grep -q 'Licensed to the Apache Software Foundation (ASF)' "$1"; }

shopt -s nullglob

# --- rules -----------------------------------------------------------------------------------------
for src in .agents/rules/*.md; do
  area=$(basename "$src" .md)
  [[ -n $(frontmatter "$src") ]] || problem "$src: no frontmatter"
  paths=$(value paths "$src"); apply=$(value applyTo "$src")
  [[ -n $paths ]] || problem "$src: no paths: (a rule without it would load in every session)"
  [[ $paths == "$apply" ]] || problem "$src: paths: \"$paths\" and applyTo: \"$apply\" differ"
  license_ok "$src" || problem "$src: no Apache license header"
  content=$(copy_of "$src")
  sync_file ".claude/rules/$area.md" "$content"
  sync_file ".github/instructions/$area.instructions.md" "$content"
done
for path in .claude/rules/*.md; do remove_orphan "$path" ".agents/rules/$(basename "$path")"; done
for path in .github/instructions/*.instructions.md; do
  remove_orphan "$path" ".agents/rules/$(basename "$path" .instructions.md).md"
done

# --- skills ----------------------------------------------------------------------------------------
for src in .agents/skills/*/SKILL.md; do
  name=$(basename "$(dirname "$src")")
  [[ $(value name "$src") == "$name" ]] || problem "$src: frontmatter name is not \"$name\""
  [[ -n $(value description "$src") ]] || problem "$src: no description"
  license_ok "$src" || problem "$src: no Apache license header"
  sync_file ".claude/skills/$name/SKILL.md" "$(copy_of "$src")"
done
for path in .claude/skills/*/SKILL.md; do
  remove_orphan "$path" ".agents/skills/$(basename "$(dirname "$path")")/SKILL.md"
  $check || rmdir "$(dirname "$path")" 2>/dev/null || true
done

# --- Copilot core ----------------------------------------------------------------------------------
review_critical() { # the AGENTS.md sections whose heading ends in *(review-critical)*
  awk '
    /^```/ { fence = !fence }
    !fence && /^#+ / {
      lvl = index($0, " ") - 1
      if (on && lvl <= cap) { on = 0 }
      if (/\*\(review-critical\)\*$/) {
        if (n++) printf "\n"
        on = 1; cap = lvl; blank = 0
        sub(/^#+ /, "### "); sub(/ \*\(review-critical\)\*$/, ""); print; next
      }
    }
    on {
      if ($0 == "") { blank++; next }
      while (blank > 0) { print ""; blank-- }
      print
    }
  ' AGENTS.md
}
copilot_core() {
  local areas="" f
  for f in .agents/rules/*.md; do areas="$areas\`$(basename "$f" .md)\`, "; done
  sed -n '1,/^  -->$/p' .agents/README.md
  cat <<EOF

# GitHub Copilot instructions

<!-- GENERATED from AGENTS.md by .agents/sync-adapters.sh. Edit AGENTS.md, then run it. -->

Base rules for every agent: [AGENTS.md](../AGENTS.md). Rules for certain files load by path from
\`.github/instructions/\` (generated from \`.agents/rules/\`): ${areas%, }. Procedures are skills in
\`.agents/skills/\` (AGENTS.md, "Task → Skill Routing").

## Review-critical rules

The AGENTS.md sections marked *(review-critical)*: what a review can check in a diff, a commit message or a PR title.

EOF
  review_critical
}
[[ -n $(review_critical) ]] || problem "AGENTS.md: no section marked *(review-critical)*"
sync_file .github/copilot-instructions.md "$(copilot_core)"

if $check; then
  if ((problems)); then echo "Fix the sources in .agents/ or AGENTS.md, then run .agents/sync-adapters.sh." >&2; exit 1; fi
  echo "agent content: sources valid, all copies in sync"
fi
exit "$problems"
