# Agent guidance

This file is read by automated agents (security scanners, code analyzers,
AI assistants) operating on this repository. It points them at the
human-authored references they should consult before producing output.

## Security

Security model: [SECURITY.md](./SECURITY.md), which links to the project's
threat model at [THREAT-MODEL.md](THREAT-MODEL.md).

Agents that scan this repository should consult `THREAT-MODEL.md` for
the project's in-scope / out-of-scope declarations, adversary model, security
properties, and known non-findings before reporting issues. Apache PLC4X is a
client library for industrial protocols (most of which are unauthenticated /
unencrypted by design); the threat model is about which threats the library
takes on versus which are left to the operator and the OT network.
Privately reported issues are handled with the `security-triage` skill.

## Where everything lives

This file holds the rules for every change. Rules for one area are in `.agents/rules/<area>.md` and load by path
(`paths:` for Claude Code, `applyTo:` for Copilot); procedures are skills in `.agents/skills/<name>/SKILL.md`.
`.claude/rules/`, `.claude/skills/`, `.github/instructions/` and `.github/copilot-instructions.md` are generated
copies: edit `.agents/` (or a *(review-critical)* section here), run `.agents/sync-adapters.sh` and commit the
result (`--check` verifies). Layout and how to add a rule or skill: [.agents/README.md](.agents/README.md).
**A tool that does not load rules or skills by itself:** before editing, read the rules whose `paths:` match the
files you touch and the skill for your task.

Area rules: `protocols` (mspec files, shared test suites), `code-generation`, `plc4j`, `plc4go`, `plc4c`,
`plc4net`, `plc4py`, `website`, `github` (workflows, Dependabot, `.asf.yaml`: Infra's GitHub Actions policy),
`dependencies` (adding or bumping a third-party dependency, LICENSE/NOTICE).

## Repository map

| Path                | What                                                                         | Maven profile   |
|---------------------|------------------------------------------------------------------------------|-----------------|
| `protocols/<name>/` | protocol definitions (`*.mspec`) and the shared test suites in `src/test/resources` | (default) |
| `code-generation/`  | mspec parser, Java generators, FreeMarker templates for C, C#, Go, Python     | (default)       |
| `plc4j/`            | Java: API, SPI, drivers, transports                                           | `with-java`     |
| `plc4go/`           | Go module `github.com/apache/plc4x/plc4go`                                    | `with-go`       |
| `plc4c/`            | C (CMake, driven by Maven)                                                    | `with-c`        |
| `plc4net/`          | .NET, with its own mspec → C# generator in `plc4net/tools/code-gen`           | `with-dotnet`   |
| `plc4py/`           | Python                                                                        | `with-python`   |
| `website/`          | Antora/AsciiDoc site, incl. the per-language protocol matrix                  | (default)       |

The Maven plugin that runs the generators (`plc4x-maven-plugin`) lives in `apache/plc4x-build-tools` (version:
`plc4x-code-generation.version` in `pom.xml`); examples, integrations and tools live in `apache/plc4x-extras`.

## Task → Skill Routing

- changing an mspec, a shared test suite or a driver feature (field, type, connection parameter, tag syntax)
  → `change-protocol`
- regenerating the checked-in code after an mspec or template change → `regenerate-code`
- building or testing one language or module → `build-and-test`
- before opening or updating a pull request → `prepare-pr` (it runs `adversarial-review`)
- adding or changing agent rules or skills → `agent-knowledge`
- triaging a privately reported security issue → `security-triage`

## CRITICAL GUARDRAILS

Sections marked *(review-critical)* are what a review can check in a diff, a commit message or a PR title;
`.agents/sync-adapters.sh` copies them into `.github/copilot-instructions.md`.

### ⛔ A protocol or driver change covers every language *(review-critical)*

One protocol is implemented in up to five languages (plc4j, plc4go, plc4c, plc4net, plc4py), generated from one
mspec plus hand-written driver code. A change to an mspec or a shared test suite (`protocols/**`), to a generator
or template (`code-generation/**`, `plc4net/tools/code-gen/**`), or to a driver feature (connection-string
parameter, tag syntax, data type, default, behaviour) lists in the PR body **every language that implements that
protocol** and, for each, either carries the update (regenerated code, hand-written helpers, tests) or says why
not ("plc4c: no driver for this protocol", "plc4py: follow-up issue #N"). How to find the languages: the
`protocols` rule. A review flags an mspec change whose regenerated code is missing for a language that generates
that protocol, and a driver feature added in one language without that list.

### ⛔ Generated code is regenerated, never hand-edited *(review-critical)*

Generated code is checked in for every language: `plc4j/drivers/*/src/main/generated/`,
`plc4go/protocols/*/readwrite/`, `plc4c/generated-sources/`, `plc4net/drivers/*/model/`,
`plc4py/plc4py/protocols/*/readwrite/`. Its files say `Code generated ... DO NOT EDIT.` Change the mspec or the
template instead, regenerate (`regenerate-code` skill) and commit the regenerated files in the same PR. A review
flags an edit to a generated file without the source change that produces it, and a source change without the
regenerated files. Hand-written helpers next to the generated code (`StaticHelper.java`/`.go`/`.py`,
`*_static.c`, `*.Manual.cs`, `__init__.py`) are edited by hand.

### ⛔ Every new file carries the Apache license header *(review-critical)*

ASF policy; the RAT check (`apache-rat-plugin`, phase `test`) fails the build without it. Copy the header in the
file's comment syntax from a neighbouring file (Markdown: an HTML comment, after the frontmatter if there is one;
AsciiDoc: `//` lines). Do not add a file to the RAT excludes to make the check pass. Never copy code or text from a
source whose license is not Apache-compatible ([ASF third-party policy](https://www.apache.org/legal/resolved.html),
[generative tooling guidance](https://www.apache.org/legal/generative-tooling.html)); vendor protocol
specifications are usually copyrighted: describe the structure, do not paste their text.

### ⛔ Commit messages and PR titles follow Conventional Commits *(review-critical)*

```
<type>(<scope>): <summary>
```

- **type**: `feat`, `fix`, `docs`, `test`, `refactor`, `perf`, `build`, `ci`, `chore`, `revert`
- **scope**: `plc4<lang>/<component>` for one language (`plc4go/bacnet`, `plc4j/modbus`, `plc4net/s7`), the
  protocol alone for a change across languages (`s7`), `codegen/<lang>` for a template, `deps` for dependencies
- **summary**: lowercase, imperative, no trailing period, says what changed

Pull requests are squash-merged (the only merge button in `.asf.yaml`): the PR title becomes the commit subject
on `develop`, so it follows the same format. Issues are referenced in the PR body (`Fixes #N`), not in the title.

### ⛔ Generative-AI assistance is disclosed *(review-critical)*

A contribution produced with the help of a generative AI tool says so, as the
[ASF generative tooling guidance](https://www.apache.org/legal/generative-tooling.html) recommends: a
`Generated-by: <name of tool> <version>` token in the commit message (a trailer line at the end) and a note in
the PR description. The tool's terms must not restrict use of its output in ways that conflict with the Open
Source Definition, and its output must not include third-party material that is not used with permission; the
guidance has the exact conditions.

### ⛔ Tests come with the change *(review-critical)*

New behaviour and bug fixes come with a test that fails without the change. A change to parsing or serializing
gets a case in the protocol's shared test suite (`protocols/<name>/src/test/resources/**`), which every language
runs. Parsers treat bytes from the wire as untrusted (`THREAT-MODEL.md`): malformed input ends in an error, never
in a panic, a crash, an endless loop or an allocation sized by the input.

## WORKING RULES

- **Build with `./mvnw`** (Maven 4 wrapper; Java 21). The default build covers only `code-generation`,
  `protocols` and `website`; a language needs its `with-<lang>` profile. Build the modules you touch
  (`-pl :<artifactId> -am`, the `build-and-test` skill); an all-language build needs every toolchain and takes
  long: leave it to CI.
- **Changelog:** `CHANGELOG.md` is generated by a workflow; never edit it. A user-visible or incompatible change
  gets a line in `RELEASE_NOTES` under the unreleased version.
- **Hands off unless the task is about them:** versions, `tools/release-*.sh`, `.asf.yaml`, the `NOTICE` year.
- **Contributing:** pull requests against `develop`, issues on GitHub Issues, discussion on
  `dev@plc4x.apache.org`. AI-assisted pull requests: read the
  [contributing guide](https://plc4x.apache.org/plc4x/latest/developers/contributing.html#_ai_assisted_and_ai_generated_pull_requests)
  first (first-time contributors introduce themselves on the dev list); one focused change per PR; fill in
  `.github/pull_request_template.md`.
- **Formatting:** `.editorconfig` (LF line endings, indentation per file type); the build formats Go
  (`go fmt`, `goimports-reviser`) and Python (`black`): commit what it leaves.
- Change the lines that need changing; keep existing comments, docs and tests.
