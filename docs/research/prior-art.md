# Rollator: prior-art research

Rollator now calls these Markdown documents demos; the record below keeps the wording it was written with.

Researched 2026-12-27. Repo metadata (stars, license, last push, last release) is from the GitHub REST API via `gh api repos/<owner>/<repo>` and `.../releases/latest` on that date. "Pushed" is the last push to any branch, which can include bots, so commit or release dates are given where they say more.

## 1. Summary

**Recommendation: build rollator in Go + Bubble Tea, take its format and assertion syntax from existing tools, and shell out to existing tools for the HTTP and browser steps instead of reimplementing them.**

No existing tool covers the core combination: a Markdown testplan, a human stepping through it in a TUI, assertions on output, variables captured between steps, manual pass/fail steps with notes, and CI reports (JUnit/TAP/JSON). The closest tools each miss something essential:

- **Markmason** (`mm`) is the closest match on paper. It runs Markdown tests with `expected` / `expected-contains` / `expected-regex` blocks, has a `--step` TUI walkthrough, `pty` match/send blocks, persistent Bash sessions, frontmatter `inputs`, and ships an agent skill for writing tests. But it is about 2 months old with 3 stars, written in Rust, and has no visible JUnit/JSON reports, variable capture from output, manual steps, or browser steps. It is worth borrowing from, not depending on.
- **Runme** is mature, Go, Apache-2.0, has a TUI and runs Markdown cells with env sharing between them. It has **no expected-output assertions and no test reports**. It is a runbook runner, not a test runner. Its `document` package is public Go code built on goldmark and could be reused.
- **Atuin Desktop** is the closest in spirit (it calls itself "runbooks that run", and has a headless `atuin-run`). But it is **archived and effectively orphaned**: a maintainer said in Sept 2026 that it won't be maintained. Its format is a block-editor YAML (`.atrb`), not Markdown.
- **Hurl, httpyac, Step CI, Venom and Tavern** are good at HTTP assertions and captures, and Hurl and Venom have CI reports. None has an interactive human-review mode, and all use their own non-Markdown formats.
- **cram/prysk, tesh, trycmd, testscript and specdown** are good snapshot/"literate test" formats with no human-in-the-loop UX.

Suggested first step, at most a day: write 2–3 real testplans for services under development in a Markmason-like format, run them with `mm --step` and `runme`, and note what is missing. Then build rollator's MVP.

## 2. Requirements checklist

| ID | Requirement |
|----|-------------|
| R1 | Markdown testplan: human description + command + "what it does" + expected output per step |
| R2 | Interactive stepping: run / skip / rerun / edit-before-run / drop to shell (tmux OK) |
| R3 | Assertions: exit code, contains, regex, JSON path/jq, snapshots with redaction |
| R4 | Variable capture between steps (e.g. ID from create response) |
| R5 | Manual human-judged steps (pass/fail + notes) |
| R6 | Browser/web-UI steps (automated or human-verified) |
| R7 | Non-interactive CI mode with JUnit/TAP/JSON reports |
| R8 | Agent-friendly authoring (plain text, low ceremony, documented, LLM-writable) |
| R9 | Single binary, Go preferred, permissive license, actively maintained |

## 3. Comparison table

Legend: Y = yes, P = partial, N = no. Stars and dates as of 2026-12-27.

| Tool | R1 MD plan | R2 interactive | R3 asserts | R4 capture | R5 manual | R6 browser | R7 CI reports | R8 agent | Lang | License | Stars | Latest activity |
|---|---|---|---|---|---|---|---|---|---|---|---|---|
| Runme | Y | Y (TUI, VS Code notebook) | N | Y (`$__`, named cells, env) | N | N | N (exit code only) | P | Go | Apache-2.0 | 2.2k | v3.17.8, 2026-11-09 |
| Atuin Desktop | N (`.atrb` YAML) | Y (GUI) | N | Y (`outputVariable`, templating) | N | N | N | P | Rust/TS | Apache-2.0 | 2.4k | **archived**; v0.2.20, 2026-02-09 |
| Markmason (`mm`) | Y | Y (`--step`) | Y (exact/contains/substring/regex) | P (inputs, persistent shell) | N | N | N (text summary, exit code) | Y (ships skill) | Rust | MIT | 3 | v0.6.0, 2026-10-23 |
| markdown-runner (arkmq-org) | Y | Y (`-i`, breakpoints) | N (`--update-files`) | Y (env via `printenv`) | N | N | N | P | Go | Apache-2.0 | 0 | pushed 2026-11-25 |
| markdown-clitest | Y | Y (`-i`, asks "output OK?") | P | N | P | N | N | P | TS | Apache-2.0 | 3 | pushed 2024-08-09 |
| mdrip | Y | Y (browser app → tmux) | N (exit code) | N | N | N | N | P | Go | MIT | 35 | pushed 2026-07-02 |
| tesh | Y | P (drops to shell on failure) | Y (`...` wildcards) | P (shared session) | N | N | N | Y | Python | MIT | 145 | last commit 2025-02-15 |
| specdown | Y | N | Y (`verify` blocks) | P | N | N | N | Y | Rust | Apache-2.0 | 32 | pushed 2026-12-25 |
| gfmrun | Y | N | Y (output) | N | N | N | N | P | Go | MIT | 43 | pushed 2026-10-16 |
| clitest | Y (also .txt) | N | Y | N | N | N | N | Y | sh | MIT | 176 | pushed 2026-07-28 |
| cram | N (`.t`) | P (`-i` merge output) | Y (`(re)`,`(glob)`) | N | N | N | P (xUnit) | Y | Python | GPL-2.0 | 239 | last commit 2021-12-25 |
| prysk | N (`.t`) | P (`-i` merge) | Y | N | N | N | P (xUnit) | Y | Python | GPL-2.0 | 40 | 0.20.0, 2024-05-07 |
| trycmd (snapbox) | Y (`.md`/`.trycmd`) | N | Y (`[..]`, `...`, redactions) | N | N | N | via cargo test | Y | Rust | Apache-2.0/MIT | 193 | pushed 2026-12-27 |
| testscript | N (txtar) | N | Y (`stdout` regex, `cmp`) | P (env) | N | N | via go test | Y | Go | BSD-3 | 1.0k | v1.15.0, 2026-05-28 |
| Hurl | N (`.hurl`) | N | Y (JSONPath, XPath, regex, …) | Y (`[Captures]`) | N | N | Y (JUnit/TAP/JSON/HTML) | Y | Rust | Apache-2.0 | 19.5k | 8.1.0, 2026-10-28 |
| httpyac | N (`.http`) | P (VS Code) | Y (`??`) | Y | N | N | Y (JUnit) | Y | TS | MIT | 903 | 6.16.7, 2025-03-30 |
| Venom | N (YAML) | N | Y (`ShouldEqual`…) | Y (`vars: from:`) | N | P (`web` executor) | Y (xUnit/JSON/TAP/HTML) | P | Go | Apache-2.0 | 1.2k | v1.3.0, 2026-01-06 |
| Tavern | N (YAML) | N | Y | Y (`save`) | N | N | via pytest | P | Python | MIT | 1.2k | 4.1.0, 2026-12-27 |
| Step CI | N (YAML) | N | Y (`check`) | Y (`captures`) | N | N | P | P | TS | MPL-2.0 | 1.9k | 2.8.2, 2024-06-10 (dormant) |
| Bats | N (`.bats`) | N | Y (via bats-assert) | P | N | N | Y (TAP/JUnit) | Y | Bash | MIT | 6.4k | v1.14.0, 2026-07-21 |
| Gauge | Y (spec `.md`) | N | Y (in step code) | P | N | P (via plugins) | Y (HTML/XML reports) | P | Go | Apache-2.0 | 3.2k | v1.6.44, 2026-11-25 |
| xc | Y (task runner) | N | N | N | N | N | N | Y | Go | MIT | 1.4k | v0.9.0, 2026-01-05 |
| mdsh | Y (regenerate output) | N | P (`--frozen` diff) | N | N | N | N | Y | Rust | MIT | 178 | pushed 2026-10-13 |
| Jupyter + bash_kernel | N (`.ipynb`) | Y | P (nbval) | Y | N | N | P (via pytest) | P | Python | BSD-3 | 731 (kernel) | pushed 2026-09-09 |
| marimo | N (`.py`) | Y | P (pytest) | Y | N | N | via pytest | P | Python | Apache-2.0 | 24k | pushed 2026-12-24 |
| Warp workflows | N (YAML/Drive) | Y (inside Warp) | N | P (args) | N | N | N | P | Rust | AGPL-3.0 + MIT | 66k | pushed 2026-12-28 |

## 4. Per-tool notes

### Runme (runmedev/runme, formerly stateful/runme)
- **What it is.** It "runs Markdown": it discovers and runs fenced code blocks in README/runbook files, from a CLI, a TUI, or the VS Code notebook extension. Env vars persist across cells, and a cell's output can be piped into later cells. [README](https://github.com/runmedev/runme#readme)
- **Cell format.** Attributes go after the language in the fence, either as JSON (`sh {"name":"x","interactive":"false"}`) or HTML style (`sh { name=x interactive=true }`). Attributes include `name`, `interactive`, `background`, `excludeFromRunAll`, `closeTerminalOnSuccess`, `terminalRows`, `promptEnv` (auto/always/never), `skipPrompts`, `cwd`, `interpreter`, `mimeType`, `ignore`, `transform`, and the deprecated `tag`/`category`. [cell-level docs](https://docs.runme.dev/configuration/cell-level)
- **Variables between cells.**
  - `$__` holds the previous cell's output.
  - A cell named in `UPPER_SNAKE` (3+ characters) exports its output as an env var of that name.
  - `export FOO="placeholder"` prompts the user for a value. [pipes & variables](https://docs.runme.dev/usage/pipes-variables), [cell-level docs](https://docs.runme.dev/configuration/cell-level)
- **CLI and TUI.**
  - `runme` / `runme tui` opens the TUI.
  - `runme list` lists cells.
  - `runme run <name>` runs one cell; `runme run --all --skip-prompts [--allow-unnamed]` runs them all.
  - Other commands: `--filename`, `--chdir`, `runme fmt`, `runme open` (browser notebook), and an experimental `runme eval` for "agent task evals". [CLI docs](https://docs.runme.dev/getting-started/cli)
  - There is no documented CI or report mode.
- **Gaps for rollator.**
  - No expected-output or assertion syntax: none of the cell attributes covers it ([cell-level docs](https://docs.runme.dev/configuration/cell-level)), and the CLI docs list no assertion commands ([CLI docs](https://docs.runme.dev/getting-started/cli)).
  - No JUnit/TAP output, no manual verdict steps, no browser steps.
  - The TUI lives under `internal/tui`, so other Go code can't import it. [repo tree](https://github.com/runmedev/runme/tree/main/internal/tui)
- **Extensibility and reuse.**
  - The `document` package is public: `github.com/runmedev/runme/v3/document`. It parses with goldmark and exposes `CodeBlock` with `Name/Language/Attributes/Intro/Lines/Interactive/Background/Cwd`, plus a frontmatter parser and an attribute parser for both brace syntaxes. [document.go](https://github.com/runmedev/runme/blob/main/document/document.go), [block.go](https://github.com/runmedev/runme/blob/main/document/block.go)
  - The v3 module pulls in a large dependency graph: docker, the gh CLI, connectrpc, and more. [go.mod](https://github.com/runmedev/runme/blob/main/go.mod)
  - Its stack matches rollator's planned one: Bubble Tea, bubbles, lipgloss, creack/pty, and expr-lang. [go.mod](https://github.com/runmedev/runme/blob/main/go.mod)
  - A gRPC/connect runner server (`runnerv2service`) powers the notebook UIs. [repo tree](https://github.com/runmedev/runme)
- **License, language, activity.** Apache-2.0, Go, about 2.2k stars. Latest release v3.17.8 (2026-11-09), last commit 2026-12-02. Governed by maintainers under a CNCF Code of Conduct. [GOVERNANCE.md](https://github.com/runmedev/runme/blob/main/GOVERNANCE.md), [releases](https://github.com/runmedev/runme/releases)
- **Fit.** Strong for R1, R2, R4 and R9. Weak for R3, R5, R6 and R7. Runme is a candidate dependency (its parser) or an attribute-syntax model to stay compatible with, not the runner.

### Atuin Desktop (atuinsh/desktop)
- **What it is.** "Runbooks that Run": a local-first, CRDT-backed desktop editor with terminal, script, DB, HTTP and Prometheus blocks, Jinja-style templating, and sync through Atuin Hub. [README](https://github.com/atuinsh/desktop#readme)
- **Format.** `.atrb` YAML that serializes a block-editor tree (`type: heading/paragraph/script`). Script blocks carry `interpreter`, `code`, `outputVariable` and `dependency`. It is not Markdown and not pleasant to hand-write. [example runbook](https://github.com/atuinsh/desktop/blob/main/runbooks/Run%20Rust%20tests.atrb)
- **Headless.** The `atuin-run` crate takes `<file.atrb | @user/name>` and `--non-interactive`, and it auto-detects non-interactive mode from `CI`, `NO_TTY` or a missing TTY. [app.rs](https://github.com/atuinsh/desktop/blob/main/crates/atuin-run/src/app.rs)
- **Status.** The repo is archived (GitHub API, `archived: true`). Last commit and release: v0.2.20, 2026-02-09. In the forum thread "Is Atuin Desktop orphaned?", maintainer ellie said in effect yes: it still works, but it is unlikely to get support or maintenance, because agents now handle much of the human-in-the-loop niche. [forum thread](https://forum.atuin.sh/t/is-atuin-desktop-orphaned/1513), [releases](https://github.com/atuinsh/desktop/releases)
- **License, language.** Apache-2.0 (with a CLA for contributions), Rust (Tauri) + TypeScript. [LICENSE](https://github.com/atuinsh/desktop/blob/main/LICENSE)
- **Fit.** Do not adopt. Ideas worth borrowing: `outputVariable` per block, and auto-detecting headless mode from `CI` and the TTY.

### Markmason (jsturtevant/markmason)
- **What it is.** "Write tests in Markdown. Run them with `mm`." Runnable cases are `markmason` fences, followed by `expected`, `expected-contains` (whole lines, in order), `expected-substring` or `expected-regex` blocks. Matching normalizes whitespace and paths. [README](https://github.com/jsturtevant/markmason#readme), [matching.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/matching.md)
- **Interactive.**
  - `mm --step` keeps the current section on screen: heading, description, code, expected output, and actual output as it arrives.
  - Keys: Enter to continue, `b` to finish the block, `f` to finish the file, `q` to quit. Running ahead still checks assertions and pauses on failure.
  - It pauses after each line, even inside a block.
  - `stdin` blocks keep the application's input separate from the tutorial controls. [walkthrough.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/walkthrough.md)
- **Other features.**
  - Frontmatter `setup:` (can run another Markdown file first) and `inputs:` (prompted env values).
  - `shell: bash` for one persistent session.
  - `pty` blocks with `match:` / `send:` for driving TUIs.
  - An isolated `$E2E_HOME` per file, path variables usable in expected output, `--list`, `--parallel`, `--fail-fast`, and sandboxing.
  - Sources: [state.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/state.md), [inputs.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/inputs.md), [shell.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/shell.md), [variables.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/variables.md)
- **Agent-friendly.** It ships a `markmason-tests` agent skill. [README](https://github.com/jsturtevant/markmason#write-tests-with-an-agent)
- **Gaps.**
  - No JSON-path assertions and no capture of output into variables.
  - No manual verdict steps, no browser steps.
  - No JUnit/TAP/JSON report: the docs show a text summary and an exit code. [running.md](https://github.com/jsturtevant/markmason/blob/main/tests/cli/running.md)
- **License, language, activity.** MIT, Rust. Created 2026-10-16, v0.6.0 on 2026-10-23, 3 stars. It is a single-maintainer project extracted from "Rally". [README](https://github.com/jsturtevant/markmason#license)
- **Fit.** The best UX and format reference found. Too young and too narrow to adopt, and it isn't Go.

### markdown-runner (arkmq-org/markdown-runner)
- **What it is.** A Go tool that runs Markdown chunks as pipelines.
  - Fence attributes are JSON (`bash {"stage":"test","label":"…","runtime":"bash","parallel":true,"rootdir":"…"}`).
  - Flags: `-i` prompts before each chunk; `--start-from` and `--break-at` act as breakpoints; `--update-files` writes output back into a `shell markdown_runner` block; `--view ci`.
  - The bash runtime appends `printenv` to carry env vars across chunks. [README](https://github.com/arkmq-org/markdown-runner#readme)
- **Gaps.** No expected-output assertions or reports. 0 stars.
- **License, language, activity.** Apache-2.0, Go. Created 2025-07, pushed 2026-11-25. [repo](https://github.com/arkmq-org/markdown-runner)
- **Fit.** Worth borrowing: breakpoint and `--start-from` addressing (`file@stage/chunk`) and the write-back output blocks.

### markdown-clitest (unboundedsystems/markdown-clitest)
- **What it is.** Tests CLI commands in Markdown docs. Its `-i` interactive mode "asks for user input at each action". [README](https://github.com/unboundedsystems/markdown-clitest#readme)
- **Status.** Apache-2.0, TypeScript, 3 stars, last push 2024-08-09. Dormant. [repo](https://github.com/unboundedsystems/markdown-clitest)

### mdrip (monopole/mdrip)
- **What it is.** Markdown "literate programming" in Go. Blocks are labeled with HTML comments (`<!-- @label @skip -->`). `mdrip test` exits non-zero on a failing block. `mdrip serve` serves a keyboard-driven browser view of the rendered Markdown, where Enter **sends the current block to tmux**. [README](https://github.com/monopole/mdrip#readme)
- **License, language, activity.** MIT, Go, 35 stars, pushed 2026-07-02.
- **Fit.** Shows rollator's tmux idea working: a reader-side UI sends blocks to a tmux pane. Also a label syntax that renders invisibly on GitHub.

### tesh (OceanSprint/tesh)
- **What it is.** "TEstable SHell sessions in Markdown." Blocks are marked with a `tesh-session="NAME"` fence attribute, and blocks with the same name share one shell. `$` lines are commands, followed by the expected output. `...` matches any text inside a line or across lines, and `> ` continues a command. **On failure it drops you into the shell** ("Enter `!!` to rerun the last command"). [README](https://github.com/OceanSprint/tesh#readme)
- **License, language, activity.** MIT, Python, 145 stars, last commit 2025-02-15.
- **Fit.** Borrow drop-to-shell-on-failure and the `$`/output transcript style.

### specdown (specdown/specdown)
- **What it is.** Executable Markdown specs. A ```` ```shell,script(name="x") ```` block runs, and a later ```` ```,verify(script_name="x", stream=stdout) ```` block asserts its output. `skip()` excludes a block. [README](https://github.com/specdown/specdown#readme)
- **License, language, activity.** Apache-2.0, Rust, 32 stars, pushed 2026-12-25.
- **Fit.** Borrow named-script plus separate `verify` blocks, which let prose sit between a command and its expected output.

### gfmrun (urfave/gfmrun), clitest (aureliojargas/clitest)
- **gfmrun.** A GitHub-Flavored Markdown runner that checks example output. MIT, Go, 43 stars. [README](https://github.com/urfave/gfmrun#readme)
- **clitest.** A portable POSIX-shell tester that finds `$ cmd` + output transcripts in text or Markdown and checks them. MIT, 176 stars. [README](https://github.com/aureliojargas/clitest#readme)
- **Fit.** Both are narrow and non-interactive.

### cram (aiiie/cram) and prysk (prysk/prysk)
- **What they are.**
  - `.t` files look like indented shell sessions (`  $ cmd` followed by output).
  - Output lines can end in `(re)` for regex, `(glob)` for glob, or `(esc)` for escaped bytes.
  - `-i/--interactive` offers to merge the actual output back into the test when it differs.
  - `--xunit-file` writes xUnit XML.
  - Sources: [cram README](https://github.com/aiiie/cram#readme), [prysk README](https://github.com/prysk/prysk#readme)
- **Status.** Both GPL-2.0 and Python. Cram's last commit is 2021-12-25. Prysk is the maintained fork: 0.20.0 (2024-05-07), pushed 2026-01-13, 40 stars.
- **Fit.** Borrow the per-line `(re)`/`(glob)` suffixes and interactive "accept the new output", the snapshot-update UX. The GPL license rules out reusing their code.

### trycmd / snapbox (assert-rs/snapbox)
- **What it is.**
  - Literate CLI tests in `.md`/`.trycmd` fences (`trycmd` or `console`): `$` starts a command, `>` continues it, and `? <status>` gives the expected exit code.
  - `...` matches any number of lines and `[..]` matches part of a line.
  - Redactions `[ROOT]`, `[CWD]`, `[EXE]`, plus custom ones such as `[YOUR_NAME_HERE]`.
  - `TRYCMD=overwrite` updates expected files and `TRYCMD=dump` writes the actual output.
  - `.toml` cases with `*.in/` and `*.out/` directories for filesystem fixtures.
  - Source: [docs.rs/trycmd](https://docs.rs/trycmd/latest/trycmd/)
- **License, language, activity.** Apache-2.0/MIT, Rust, lives in the [snapbox monorepo](https://github.com/assert-rs/snapbox), pushed 2026-12-27.
- **Fit.** The best-designed redaction and snapshot syntax to borrow, especially named redactions.

### testscript (rogpeppe/go-internal)
- **What it is.**
  - Scripts are txtar archives: commands first, then `-- file --` sections holding fixtures.
  - Built-in commands: `exec`, `stdout`/`stderr` (regex), `cmp`/`cmpenv`, `env`, `cd`, `exists`, `stdin`, `wait`, `skip`, `stop`. A leading `!` expects failure, and `[cond]` prefixes gate a line.
  - Custom commands via `Params.Cmds`.
  - `UpdateScripts` rewrites `cmp` sections with the actual output.
  - Source: [pkg.go.dev](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript)
  - A standalone `testscript` CLI is in `cmd/testscript`. [repo tree](https://github.com/rogpeppe/go-internal/tree/master/cmd)
- **License, language, activity.** BSD-3, Go, v1.15.0 (2026-05-28).
- **Fit.** Not a format humans would want to read. It is an excellent harness for **testing rollator itself** (black-box CLI tests), and its terse assertion verbs are a good model.

### Hurl (Orange-OpenSource/hurl)
- **What it is.** Plain-text HTTP request files.
  - `[Captures]` pull values out of a response, for example `order_id: jsonpath "$.order.id"` or an `xpath` query, for use in later requests.
  - `[Asserts]` use queries plus predicates, for example `jsonpath "$.status" == "RUNNING"`, `jsonpath "$.tests" count == 25`, `jsonpath "$.id" matches /\d{4}/`.
  - `--test` mode writes HTML, JSON, JUnit and TAP reports (`--report-junit`, `--report-tap`, `--report-json`, `--report-html`).
  - Source: [README](https://github.com/Orange-OpenSource/hurl#readme)
- **License, language, activity.** Apache-2.0, Rust (libcurl), 19.5k stars, 8.1.0 (2026-10-28).
- **Fit.** Not Markdown and not interactive. Two uses: (a) copy its `query predicate value` assertion and capture grammar; (b) let a rollator step *be* a `hurl` invocation (e.g. a `hurl` fence passed to `hurl --json`) instead of reimplementing HTTP.

### httpyac (AnWeber/httpyac)
- **What it is.** `.http`/`.rest` files (the REST Client format) with `?? field op value` assertions. Fields include `status`, `header`, `duration`, `body`, `js <expr>` and `xpath`. Operators include `==`, `includes`, `exists`, `matches`, `isNumber` and others. [assert guide](https://httpyac.github.io/guide/assert.html)
- **CLI.** `--junit` output. [README](https://github.com/AnWeber/httpyac#readme)
- **License, language, activity.** MIT, TypeScript, 903 stars, 6.16.7 (2025-03-30).
- **Fit.** The `??` one-line assertion is a compact, LLM-friendly syntax to borrow.

### Venom (ovh/venom)
- **What it is.** YAML test suites of ordered steps run by executors: `exec` (the default), `http`, `grpc`, `sql`, `kafka`, `amqp`, `redis`, `ssh`, `smtp`, `imap`, `web`, and others, plus user-defined YAML executors.
  - Assertions look like `result.statuscode ShouldEqual 200`.
  - Variables are extracted with `vars: x: from: result.systemoutjson.hello` and passed in with `--var` / `--var-from-file`.
  - Reports: xml (xUnit), json, tap and yaml, plus `--html-report`.
  - Source: [README](https://github.com/ovh/venom#readme)
- **License, language, activity.** Apache-2.0, Go, 1.2k stars, v1.3.0 (2026-01-06).
- **Fit.** The closest *Go* CI-side runner, with no interactive or Markdown story. Borrow its executor-plugin model and `from:` capture. Its packages could be imported, but the coupling is heavy.

### Tavern (taverntesting/tavern)
- **What it is.** A pytest plugin with `.tavern.yaml` stages for HTTP, MQTT and gRPC, with `save` for values used in later stages. [README](https://github.com/taverntesting/tavern#readme)
- **License, language, activity.** MIT, Python, 4.1.0 (2026-12-27).
- **Fit.** Python/pytest-bound. Low fit.

### Step CI (stepci/stepci)
- **What it is.** YAML workflows. `captures: id: jsonpath: $.id` stores a value, later used as `${{captures.id}}`. `check:` covers `status` (value or regex), `headers`, `jsonpath` matchers (`eq`, `isNumber`), JSON `schema`, CSS `selectors`, and hashes. It supports REST, GraphQL, gRPC, tRPC and SOAP. [HTTP guide](https://docs.stepci.com/guides/testing-http.html), [README](https://github.com/stepci/stepci#readme)
- **License, language, activity.** MPL-2.0, TypeScript. Last release 2.8.2 (2024-06-10), last push 2024-08-03. **Dormant.**
- **Fit.** Borrow `captures:` and `check:` naming. Do not adopt.

### Bats (bats-core/bats-core)
- **What it is.** Bash test functions with formatters `pretty`, `tap`, `tap13`, `junit` or a custom executable, plus `--report-formatter` and `--output` for report files. [usage docs](https://bats-core.readthedocs.io/en/stable/usage.html)
- **License, language, activity.** MIT, Bash, 6.4k stars, v1.14.0 (2026-07-21).
- **Fit.** Fine for CI but not human-readable as a plan and not interactive. Could serve as an export target.

### Gauge (getgauge/gauge)
- **What it is.** Markdown "specifications": steps are bullet lines implemented in code through language-runner plugins. [README](https://github.com/getgauge/gauge#readme), [writing specs](https://docs.gauge.org/writing-specifications.html)
- **License, language, activity.** Apache-2.0, Go, 3.2k stars, v1.6.44 (2026-11-25).
- **Fit.** Shows that a Markdown spec can drive a CI runner with reports. But each step needs glue code, the opposite of "the command is in the plan".

### xc (joerdav/xc), mdsh (zimbatm/mdsh)
- **xc.** A task runner with tasks as Markdown headings and code blocks, and a `Requires:` line for dependencies. MIT, Go, 1.4k stars, v0.9.0 (2026-01-05). [README](https://github.com/joerdav/xc#readme)
- **mdsh.** Regenerates command output into Markdown in place. `--frozen` fails CI when the output would change. MIT, Rust. [README](https://github.com/zimbatm/mdsh#readme)
- **Fit.** Neither is a test tool. Borrow xc's "a heading is a task, prose underneath is the description" convention and mdsh's in-place write-back with `--frozen`.

### Jupyter (+ bash_kernel, nbclient, nbval) and marimo
- **Jupyter.** Can be interactive with shell commands through [bash_kernel](https://github.com/takluyver/bash_kernel) (BSD-3). It runs headless with [nbclient](https://github.com/jupyter/nbclient), and [nbval](https://github.com/computationalmodelling/nbval) compares stored outputs under pytest.
- **marimo.** Notebooks are saved as Python and tested with pytest. [marimo testing](https://docs.marimo.io/guides/testing/)
- **Fit.** JSON `.ipynb` / Python files are poor for agents to author and for humans to diff. Requires a Python stack. Low fit.

### Warp workflows
- **What it is.** Parameterized commands stored in Warp Drive (or as YAML Workflows). Running one pastes the command into the input line to be edited first. Args are text or enums, and dynamic enums come from a shell command. No headless execution or assertions are documented. [workflows docs](https://docs.warp.dev/knowledge-and-collaboration/warp-drive/workflows)
- **License.** The client is now open source (AGPL-3.0, with the UI crates under MIT). [README](https://github.com/warpdotdev/warp#licensing)
- **Fit.** Tied to the Warp app. Borrow "paste into the prompt for editing" for rollator's edit-before-run, and dynamic enum args.

### Browser-step building blocks
- **playwright-cli.** Microsoft's CLI for agents ("CLI + SKILLs"), with `--json` output. Apache-2.0, 16k stars. [README](https://github.com/microsoft/playwright-cli#readme)
- **agent-browser.** Vercel Labs' Rust CLI. A background daemon keeps the browser between commands. `snapshot` returns an accessibility tree with `@e1` refs, followed by `click @e1`, `get url`, and so on. Apache-2.0, 57k stars. [README](https://github.com/vercel-labs/agent-browser#readme)
- **Go-native options.** [playwright-go](https://github.com/mxschmitt/playwright-go) (MIT; it downloads the Node driver at runtime), [rod](https://github.com/go-rod/rod) and [chromedp](https://github.com/chromedp/chromedp) (MIT, pure CDP).
- **Fit.** Because both CLIs are stateful between shell calls, **browser steps can be ordinary shell steps** (`agent-browser open …`, `agent-browser snapshot`, plus a screenshot that a human verifies). Rollator needs no embedded browser engine for its MVP.

## 5. Ideas worth borrowing

**Testplan shape (Markdown):**
- A heading is a step; the prose below it is the description, as in xc, Markmason and Gauge.
- The command goes in a fence with attributes, kept compatible with Runme's `{ name=… key=value }` / JSON syntax ([Runme](https://docs.runme.dev/configuration/cell-level)) so files also open in the Runme VS Code notebook.
- Expected output and assertions go in follow-on fences: `expected`, `expected-contains` and `expected-regex` as in [Markmason](https://github.com/jsturtevant/markmason/blob/main/tests/cli/matching.md), or `verify(script_name=…)` as in [specdown](https://github.com/specdown/specdown).
- Invisible labels such as `<!-- @label -->` ([mdrip](https://github.com/monopole/mdrip)) keep the rendered Markdown clean.
- Frontmatter holds `setup:`, `inputs:` and `shell:` ([Markmason](https://github.com/jsturtevant/markmason/blob/main/tests/cli/state.md)).

**Assertion syntax:**
- One-line `query predicate value`, as in Hurl (`jsonpath "$.id" matches /\d+/`) or httpyac (`?? status == 200`). Easy for LLMs to write and humans to read. [Hurl](https://github.com/Orange-OpenSource/hurl#readme), [httpyac](https://httpyac.github.io/guide/assert.html)
- `exit: 0` or `? 1` for the exit code ([trycmd](https://docs.rs/trycmd/latest/trycmd/)). A `!` prefix expects failure ([testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript)).
- Snapshot wildcards: `...` for lines and `[..]` inside a line ([trycmd](https://docs.rs/trycmd/latest/trycmd/), [tesh](https://github.com/OceanSprint/tesh)). Per-line `(re)` and `(glob)` suffixes ([cram](https://github.com/aiiie/cram)).
- Named redactions such as `[ROOT]`, plus user-defined ones like `[ID]` that can *also* capture the value ([trycmd](https://docs.rs/trycmd/latest/trycmd/)).

**Capture syntax:**
- `captures: { id: jsonpath $.id }` as in [Step CI](https://docs.stepci.com/guides/testing-http.html) and [Hurl](https://github.com/Orange-OpenSource/hurl#readme).
- `vars: id: from: result.systemoutjson.id` as in [Venom](https://github.com/ovh/venom#readme).
- `outputVariable` per block ([Atuin](https://github.com/atuinsh/desktop/blob/main/runbooks/Run%20Rust%20tests.atrb)) and `UPPER_SNAKE` cell names / `$__` ([Runme](https://docs.runme.dev/usage/pipes-variables)).
- Suggested form for rollator: `capture: ID=jq:.id` or `capture: ID=re:"id: (\w+)"`, exported to the env of later steps.

**Interactive UX:**
- Show description, command, expected and actual output side by side; step per line; "run to end of block/file"; pause on failure ([Markmason `--step`](https://github.com/jsturtevant/markmason/blob/main/tests/cli/walkthrough.md)).
- Drop to a shell on failure with `!!` to rerun ([tesh](https://github.com/OceanSprint/tesh)).
- Send the block to a tmux pane ([mdrip](https://github.com/monopole/mdrip)).
- Edit before running by pasting into the prompt ([Warp](https://docs.warp.dev/knowledge-and-collaboration/warp-drive/workflows)).
- Accept actual output as the new expected ([cram/prysk `-i`](https://github.com/prysk/prysk), [testscript UpdateScripts](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript), `TRYCMD=overwrite`, [mdsh `--frozen`](https://github.com/zimbatm/mdsh)).
- Breakpoints and `--start-from file@stage/chunk` ([markdown-runner](https://github.com/arkmq-org/markdown-runner)).
- `pty` blocks with `match:` / `send:` to drive interactive CLIs ([Markmason](https://github.com/jsturtevant/markmason/blob/main/tests/cli/inputs.md)).

**CI and agents:**
- Go headless automatically when `CI` is set, `NO_TTY` is set, or stdout isn't a TTY ([atuin-run](https://github.com/atuinsh/desktop/blob/main/crates/atuin-run/src/app.rs)).
- Report flags as in Hurl (`--report-junit`, `--report-tap`, `--report-json`) or Bats (`--formatter`, `--report-formatter`).
- Ship an agent skill that teaches the format ([Markmason](https://github.com/jsturtevant/markmason#write-tests-with-an-agent), [playwright-cli](https://github.com/microsoft/playwright-cli#readme)).

**Not covered by any tool, so rollator's own contribution:**
- First-class `manual` steps: instructions, then a pass/fail/skip verdict and notes, recorded in the report.
- A JSON report built for coding agents: per step, the command as run, the captured vars, stdout/stderr excerpts, assertion diffs and human notes.

## 6. Recommendation

**Build**, in Go + Bubble Tea as a single binary. Adopting any one tool would leave R3, R5 or R7 unmet, or depend on an archived or immature project. Wrapping Runme (its parser plus our own runner and asserts) is possible but brings in its dependency graph and its cell semantics. Treat Runme compatibility as a format goal, not a dependency, and decide on vendoring its parser after a spike.

Suggested reuse:

| Need | Library/format | Notes |
|---|---|---|
| Markdown parsing | [goldmark](https://github.com/yuin/goldmark) (MIT) + [goldmark-frontmatter](https://github.com/abhinav/goldmark-frontmatter) (BSD-3) | Runme's `document` package is built on goldmark ([document.go](https://github.com/runmedev/runme/blob/main/document/document.go)) |
| Runme-compatible fence attributes | `github.com/runmedev/runme/v3/document` (Apache-2.0) | Public package. Spike with `go mod why` / binary size before committing; otherwise port `attributes.go` with attribution |
| TUI | [Bubble Tea](https://github.com/charmbracelet/bubbletea), bubbles, lipgloss (MIT) | Same stack as Runme's TUI |
| PTY / live output | [creack/pty](https://github.com/creack/pty) (MIT) | Used by Runme |
| tmux pane integration | `tmux` via `os/exec` (send-keys, capture-pane, `wait-for`); optionally [gotmux](https://github.com/GianlucaP106/gotmux) (MIT, small) | mdrip shows the pattern |
| JSON assertions/capture | [gojq](https://github.com/itchyny/gojq) (MIT), [gjson](https://github.com/tidwall/gjson) (MIT) | jq syntax is what agents already know |
| Expression asserts | [expr-lang/expr](https://github.com/expr-lang/expr) (MIT) | Optional, for `assert: status == 201 && len(items) > 0` |
| Reports | Hand-rolled JUnit XML, TAP 13 and JSON; [go-junit-report](https://github.com/jstemmer/go-junit-report) (MIT) has JUnit structs to model on | Match Hurl/Bats flag names |
| HTTP steps (optional) | Shell out to `hurl --json`, or `curl` + jq asserts | Avoids building an HTTP DSL |
| Browser steps | Shell out to [agent-browser](https://github.com/vercel-labs/agent-browser) or [playwright-cli](https://github.com/microsoft/playwright-cli); later [playwright-go](https://github.com/mxschmitt/playwright-go) / [rod](https://github.com/go-rod/rod) if native is needed | Both CLIs keep browser state between calls; screenshots + `manual` verdict cover human verification |
| Testing rollator itself | [testscript](https://pkg.go.dev/github.com/rogpeppe/go-internal/testscript) (BSD-3) for CLI black-box tests; [teatest](https://github.com/charmbracelet/x/tree/main/exp/teatest) (MIT) for the TUI; [go-snaps](https://github.com/gkampitakis/go-snaps)/[goldie](https://github.com/sebdah/goldie) for golden files | Fits the user's red/green TDD preference |

Suggested MVP scope (ordered):
1. Parse the Markdown plan into steps: heading → description, fence → command, then `expected*` / `assert` / `capture` blocks.
2. A headless runner with exit/contains/regex/jq assertions, `capture`, and JUnit + JSON reports.
3. A Bubble Tea stepper: run, skip, rerun, edit (`$EDITOR`), open a shell in a tmux pane, and `manual` verdict plus notes.
4. Snapshot accept/update (`--update`) with redactions.
5. Browser steps as shell steps using agent-browser or playwright-cli, plus a screenshot viewer or opener.
6. An agent skill and a format reference for coding agents.
