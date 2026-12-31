# Rollator design

Status: draft, informed by a working prototype (December 2026). Prior art is in [research/prior-art.md](research/prior-art.md).

Rollator runs Markdown demos: a person steps through them in a TUI to see a system do what the demo says, and `rollator run` checks the same demo without stopping. It exists so the person reviewing work that coding agents built can follow each subsystem from the outside without retyping curl commands. The checks are how that person sees the system really is doing what the demo says.

## Goals

- **A demo reads as a document first.** A demo is ordinary Markdown that renders on GitHub, and the checks are visible blocks, not hidden metadata. A walkthrough written for people (heading, prose, commands, an **Expect:** line) becomes a rollator demo by *adding* blocks, never by rewriting prose.
- **Shell only.** Commands are bash. Anything that needs a real programming language belongs in the project's own test suite. Fences in other languages are documentation.
- **One shell per session.** By default a demo has one bash: variables, functions and `cd` carry from step to step, exactly as when a person pastes the steps into a terminal. A fence can name another session when the demo needs a second terminal; see "Named terminal sessions".
- **People read the same demo a machine runs.** A step's verdict comes from its checks, or from a person when it has none. Reports include the person's notes, so a later headless run shows what was demonstrated.
- **Runme's syntax breaks ties.** When a format choice is otherwise even, pick what Runme uses, as with fence attributes (`{name=… excludeFromRunAll=true}`). Working in Runme is a nice-to-have, not a requirement.

Non-goals for now: an HTTP DSL (use curl, or shell out to `hurl`), an embedded browser, and running languages other than bash.

## Demo format

An excerpt of [examples/kv-demo.md](../examples/kv-demo.md), annotated:

````markdown
---
rollator:
  timeout: 30s       # per command block (default 15s; never unlimited)
  redact: [KV_TOKEN] # shell variables whose values are masked everywhere
---
# Demo: kv, a toy key-value store     <- demo title

Intro prose.                      <- the introduction: the stepper opens on it; no status

## Setup                           <- runs first; failure skips everything but cleanup

```sh
export T=$(mktemp -d) KV_STORE="$T/www/store"
export KV_TOKEN=$(cat "$T/token")
python3 -u -m http.server 0 --bind 127.0.0.1 --directory "$T/www" > "$T/http.log" 2>&1 &
HTTP_PID=$!
```

## 5. The store is served over HTTP    <- a step: heading, prose, commands, checks

Prose describing what the step does. **Expect:** prose stays.

```sh {name=http}
curl -s "$B/store/greeting"; echo
curl -s -o /dev/null -w "missing: %{http_code}\n" "$B/store/nope"
echo "browse: $B/store/"
```

```expect                          <- snapshot of the block's stdout
hello, world
missing: 404
browse: http://127.0.0.1:[..]/store/      <- [..] matches any text in a line; a bare ... line matches any lines
```

```assert                          <- one-line checks, any number
exit 0
line 2 == "missing: 404"
stdout matches /^browse: http:/
```

## 7. Browse the store              <- no commands: a manual step; a person gives the verdict

Open the browse URL from step 5 and check that the listing shows both keys.

## Cleanup                         <- always runs: after failures, on quit, on Ctrl-C

```sh
kill "$HTTP_PID"; rm -rf "$T"
```
````

Rules:

- Each `##` heading starts a step. `#` is the title. `###` and below are part of the step's prose.
- The prose between the title and the first `##` is the introduction, the demo's title slide: what it is for and what it will do. It is not a step. It has no status and no verdict, and `run` and the reports leave it out. Fences there are documentation, not commands.
- `sh`, `bash` and `shell` fences are commands, and all run in bash. A step may have several, run in order; the first failing block ends the step.
- `expect` and `assert` fences check the command fence just before them. An orphan is a parse error, with file and line.
- A step's name is its first block's `name` attribute, else a slug of its heading without the heading's number (`## 8. The owner approves…` is `the-owner-approves-…`). Its ID is the shortest whole-word prefix of the name that no other step's name starts with (`the-owner-approves`); a repeated name gets `-2`. Numbers play no part, so inserting a step doesn't renumber anyone. `--include` takes an ID, a whole name, or any start of a name; the first step that matches wins, and one that matches nothing is an error.
- Steps titled `Setup`, `Cleanup` or `Teardown` are special, as described above. Setup and cleanup pass if they exit 0. Other steps need checks to *pass*.
- Setup should be safe to run again: a reviewer often re-runs it, now that `enter` stays on a step. The example's Setup first stops the server and removes the scratch directory a previous run made. Make scratch directories with `mktemp -d "${TMPDIR:-/tmp}/name.XXXXXX"`: macOS's plain `mktemp -d` ignores TMPDIR.
- `excludeFromRunAll=true` (Runme's attribute) keeps slow or costly steps out of `run` unless `--include id` is given.
- A command fence may set `timeout=`, `signal=` and `interrupt=`, and an `if-fails` fence may follow it: see "Timeouts, stopping, and what to do next".
- A command fence may name its terminal with `session=` and leave a command running there with `background=true`: see "Named terminal sessions".
- `mermaid` fences are pictures of the system: in the introduction, the demo's; in a step, that step's own. A command fence's `highlight=` names the nodes its block works on: see "Diagrams".
- `browser: true` under `rollator:` in the frontmatter runs the browser bridge for the demo's run, so its blocks can drive a tab of the person's browser with `rollator browser`: see "Browser steps".
- `pages:` under `rollator:` lists page files that name the browser's apps, pages and elements, for `rollator browser` actions to use: see "Names for pages and elements".

### Assertions

```
exit 0 | exit != 0
<target> [not] contains "text"        # "double" quotes take JSON escapes, 'single' quotes are raw
<target> [not] == "text"
<target> [not] matches /regexp/       # Go RE2, multi-line (^ $ match at lines)
<target> [not] jq '<expr>'            # target must be one JSON value; expr must yield true
<target> := stdout | stderr | line N  # N is 1-based; negative counts from the end
```

Every block gets an implicit `exit 0` unless it asserts an exit code itself.

### Expect snapshots

An `expect` fence is the command's expected stdout, compared line by line. `[..]` inside a line matches any text, and a line that is just `...` matches any number of lines. Trailing whitespace and trailing blank lines don't count.

`expect {order=any}` is for output whose line order varies (parallel workers, unordered maps). The lines match as a multiset: each expected line, wildcards and all, must match a different output line, in any order. Output lines left over fail it, unless the block has a `...` line. A failure lists the expected lines nothing matched, and the output lines left over.

`rollator run --update` rewrites every expect block that failed with what its command printed (redacted, as everywhere), as the stepper's `u` does for one step. Blocks without an expect block are left alone. The run still reports the failures; the next run checks the new expectations.

### Timeouts, stopping, and what to do next

Rollator stands in for a person at a terminal. A person doesn't retry a command on a loop. They notice that it's stuck, press Ctrl-C, and decide what to do. So rollator has no automatic retries. It has a timeout on every command and says what to do when one fails.

- **Every block has a timeout.** It is the block's own `{timeout=2m}`, else `--timeout`, else the demo's `timeout:`, else 15s. Nothing is unlimited, but a long one is fine when it's stated. A bad or zero value is a parse error. A block that times out **fails** its step.
- **Waiting is an ordinary command** that the timeout bounds. Use a tool's own wait (`curl --retry`, `docker compose up --wait`, `kubectl wait`) or a short `until …; do sleep 0.2; done` loop. A fixed `sleep 3` is the demos' main source of slowness and flakiness: demos shouldn't use it to wait for something. A real `sleep` in a demo still just runs.
- **In `rollator run`**, nobody is watching, so the timeout stops the block with its signal: SIGINT (what Ctrl-C sends) unless the block says `{signal=TERM}` (or `KILL`, `HUP`, `QUIT`). If the command is still alive 2s later, rollator doesn't escalate. It reports what's left and how to stop it: `Command 'run-server.sh' timed out after 30s. Sending SIGINT (ctrl-c) failed to stop the process (id 123456). Recommended next step: kill process with 'kill -9 123456'.` The shell is then busy, so later steps are skipped, and Cleanup runs in a fresh shell restored from the run's snapshot. The run ends by naming any such process that is still alive.
- **In the stepper**, a person is watching, so a timeout stops nothing. For timeouts of 10s or more, the footer counts down ("times out in 4s") once the larger of 5s and a quarter of the timeout is left (with the 15s default, from 10s in). Past the timeout, the footer says so, and the step fails when the command ends or is interrupted. Ctrl-C sends the block's signal. If the command outlives it by 2s, the footer names the process, and `K` sends it `kill -9`.
- **`{interrupt=2s}`** sends the block's signal after that long, as a person would, for commands that run until stopped (`tail -f`, `watch`, a server in the foreground). The exit status the signal causes (130 for Ctrl-C) isn't a failure, and the checks run on what it printed.
- **`if-fails` fences** follow a command, like `expect`. Their Markdown is shown when that command fails, errors or times out: rendered in the stepper's detail, and as written in `run`'s output and in the JSON (`if_fails`) and JUnit reports. `if-fails timeout` is shown only for a timeout, in place of the general one. Other Markdown viewers show the fence as an ordinary code block.

````markdown
```sh {timeout=30s}
docker compose up --wait
```

```if-fails timeout
A service is still starting or unhealthy: `docker compose ps` shows which.
```
````

How a block is stopped:

- **The headless shell** sends the signal to the block's processes. For SIGINT, bash gets it too: a trap makes it leave the block once its current command ends, so a wait loop stops as it does at a terminal. Processes the block starts during the 2s grace get the signal once each, so a Ctrl-C that lands just as the block starts still reaches its command.
- **The shell pane** types `C-c` for SIGINT, so the pane shows `^C`, and the interactive shell drops the rest of the line. Other signals go to the pane's foreground job. The `tee`s that copy output ignore Ctrl-C, so the copy of an interrupted block's output is complete.

### Step statuses

| Status | Meaning | `run` exit code |
|---|---|---|
| passed | every check passed, or a person passed it | ok |
| failed | a check failed, it timed out, or a person failed it | fail |
| errored | interrupted, the shell died or was busy, or a bad assert line | fail |
| unchecked | exited 0 but the demo states no checks | ok; fails with `--strict` |
| manual | no commands; needs a person | ok; fails with `--strict` |
| skipped | not run (excluded, setup failed, or skipped by the reviewer) | ok |

The unchecked status lets a prose-only demo run headless: the commands exited 0, and a person still has to look. `--strict` is the bar for a demo whose checks are meant to be complete.

### One step in your shell

`rollator exec DEMO.md --step REF` prints that step's command blocks and runs nothing. A child process cannot change the caller's directory or variables, so the caller evals the text:

```sh
eval "$(rollator exec DEMO.md --step setup)"
```

`--step` repeats, in the order given, before or after the file. REF is the same reference `--include` takes: an id, a whole name, or the start of a name, and the first match wins. An unknown ref is an error on stderr, with a non-zero exit and no code on stdout. A step with no commands is a manual step; that is an error too, and no code is printed for any of the requested steps. `expect`, `assert` and `if-fails` fences stay out of the output, as do timeouts and signals: those belong to rollator, and this shell is the user's. The blocks are bash. Bash and zsh can both eval the output. A block that uses bash-only syntax is the user's call under zsh; rollator does not wrap the blocks or refuse zsh, because a guard would either skip portable commands or leave the caller's shell.

`rollator completion bash`, `zsh` or `fish` prints a completion script for subcommands, flags, `.md` files, and step ids and names after `--step` and `--include`. The script asks `rollator __complete-steps DEMO.md`, which prints one line per id and, when the name differs, per name: the word, a tab, and the step's title. That helper is not listed in `--help`.

### Browser steps

A browser step is an ordinary step whose commands call `rollator browser ACTION`. The stepper shows each action before it runs, as with any command, and checks read what the actions print. That is the point for review: a person sees exactly what will happen in their browser next, instead of letting an agent drive it unseen.

```sh
rollator browser goto "$B/" --timeout 25s   # URL; with no tab connected, opens it in the default browser
rollator browser type '#name' 'Ada'         # SELECTOR TEXT: sets the value, then input and change events
rollator browser click '#greet'
rollator browser wait '#out'                # SELECTOR: until something matches
rollator browser text '#out'                # also: url, title, html SELECTOR, count SELECTOR, eval JS
```

- **It drives the person's own browser**, signed in as they are, through a userscript (Tampermonkey, Violentmonkey) that `rollator browser userscript` prints. The userscript runs only on the pages its `@match` lines allow (by default `http://localhost/*` and `http://127.0.0.1/*`; `--match` replaces them). That scope is the reason for a userscript rather than WebDriver: see Decisions.
- **The bridge.** While a demo with `browser: true` runs (`run`, or `step`, including a demo opened from a directory's menu), rollator serves HTTP on 127.0.0.1, port 47390 unless `ROLLATOR_BROWSER_PORT` says otherwise. The userscript has the port built in. Rollator gives the demo's shell `ROLLATOR_BROWSER` (the bridge's address) and puts its own directory first on `PATH`, so `rollator browser` in a block is the same rollator. A port already in use is an error before anything runs.
- **The token.** Every request carries a token from `browser-token` in rollator's state directory (0600; made on first use and built into the userscript). The bridge sends no CORS headers, so a web page can neither read its answers nor, without the token, send it actions. Removing the file and reinstalling the userscript replaces it.
- **Tabs.** The userscript long-polls the bridge from every matching tab. An action goes to the tab the last one ran in while that tab is connected, else the tab focused last. With none connected, `goto` opens its URL with the desktop's opener and waits for the tab to connect, and other actions wait, then fail with what to do.
- **Navigation.** `goto`, and a `click` that starts a navigation (seen through the Navigation API, or `beforeunload`), finish once the same tab polls again from the new page. A page on another origin comes back as a new tab id, because the userscript keeps the tab's id in `sessionStorage`; it takes over. A page outside `@match` never comes back, and the action says to check `@match`. Any other action that the page leaves before answering fails.
- **Failing and stopping.** An action that fails (no element matches, the page threw) exits 1 with the reason on stderr, so `exit` and `stderr` asserts see it. `--timeout` (default 10s, anywhere among the arguments) bounds each action, below the block's own timeout, so the action's message comes before a timeout does. Ctrl-C stops the `rollator browser` process; an action no tab had taken yet is dropped. The bridge itself never retries.
- **`eval`** runs in the page's own window (`unsafeWindow`), so it sees the page's globals, and prints the result as JSON, awaiting a promise. A page whose Content Security Policy forbids `eval` refuses it.
- **Limits.** The userscript can't take screenshots or act outside `@match`. For screenshots, call a browser tool such as `playwright-cli` from a block, and `o` in the stepper opens the file it prints.

#### Names for pages and elements

Raw selectors are brittle (a page restructures and every demo that said `#addr1` breaks) and opaque to the person reviewing ("type into `#addr1`"). A **page file** names an app, where it runs, its pages and their elements once, and demos use the names. It is JSON or YAML, checked by rollator and described by [pages.schema.json](pages.schema.json) for editors and CI. It is data on purpose, not a programming language: rollator is not a browser test framework, and data can be checked before anything runs.

```json
{
  "id": "GreeterApp",
  "name": "Greeter",
  "location": { "dev": "http://127.0.0.1:$LOCAL_PORT/", "prod": "https://greeter.example.com/" },
  "pages": {
    "GreeterPage": {
      "name": "Greeter page",
      "path": "/",
      "match": { "title": "Greeter", "url": "/$", "selector": "#f" },
      "elements": {
        "Name":   { "type": "input",  "selector": "#name",  "description": "Name box" },
        "Output": { "jsLocator": "document.getElementById('out')", "description": "Greeting" }
      }
    }
  }
}
```

- **Which files.** `pages: [greeter.pages.json]` under `rollator:` (with `browser: true`; without it, a parse error), relative to the demo. They are loaded and checked when the bridge starts, so a bad file stops the run before Setup, naming the file and field (`pages.GreeterPage.elements.Output: needs a selector or a jsLocator`). The shell gets them as absolute paths in `ROLLATOR_PAGES`, joined like `PATH`; a person may also set it themselves. `rollator browser pages [FILE]...` checks files and lists their names, descriptions and locators.
- **The file.** `id`, page names and element names are identifiers (letters, digits, `_`), so a name has no dots of its own. Unknown fields are errors. An element has a CSS `selector` or a `jsLocator`, never both: JavaScript, run in the page like `eval`, that yields the element, or null (for `count`, a list). `type` is for people. A page's `match` is how the tab recognises it: an exact `title`, a `url` regular expression (checked in the browser, validated with Go's RE2 when loaded: keep to the syntax both share), and a `selector` something on the page matches; every field given must hold. An app's id can't also be a page's name, and two files can't share an id.
- **Names in actions.** Where an action takes a selector (`click`, `type`, `wait`, `text`, `html`, `count`), it takes `PAGE.ELEMENT`, or `APP.PAGE.ELEMENT` when two apps have a page of that name (the short form is then an error that lists both). An argument whose first part names no app or page is a selector, as before, so `#greet` and `div.note` still work. `rollator browser` resolves the name before it asks the bridge: an unknown page or element is a usage error (exit 2) that lists what there is, and nothing reaches the browser. The tab gets the selector, the JavaScript, the description and the page's match. It checks the match first (`not on Greeter page (GreeterPage): its title is "Login", want "Greeter"`), and failures use the description (`no element matches Name box (GreeterPage.Name: #name)`). `wait PAGE.ELEMENT` waits until the page matches and the element is there, and `wait PAGE` until the page matches.
- **Locations.** `goto APP` loads the app's location for `$ROLLATOR_ENV`, or its only one, and is an error that lists the environments otherwise. `$VAR` and `${VAR}` expand from the demo's shell (`rollator browser` runs there, so Setup's exports count); an unset one is an error. `goto PAGE` joins the page's `path` to that location. Rollator doesn't prompt for the environment: set `ROLLATOR_ENV` before starting it, or export it in Setup.
- **The userscript's version.** The userscript says its version (2) on every request. A tab whose userscript predates names would ignore the page check and the `jsLocator`, so the bridge refuses a named action to it and says to reinstall from `rollator browser userscript`; plain selectors still go to it.

`o` opens the last `http(s)` URL, or absolute path of a file that exists, in the selected step's output (the single command's output while it's shown), with `$ROLLATOR_OPEN` if set, else `open` or `xdg-open`. It works on the redacted output, so a secret in a URL never reaches the browser.

The tests run the real userscript in headless Firefox and Chrome, whichever are installed (`ROLLATOR_SKIP_BROWSER` skips them). Headless browsers have no userscript manager, so the test pages load the userscript after a small stand-in for `GM_xmlhttpRequest`, and the e2e suite runs `examples/browser-demo.md` that way through the built binary.

## Architecture

```
cmd/rollator        CLI: step | run | list | cleanup | exec | completion | browser (and browser pages) | --version; a directory menu for step and list; flags; signals; text output
internal/plan       line-based parser of a demo (headings + fences, exact line numbers) and AcceptExpect rewriting
internal/check      expect snapshots (wildcards, diff) and assert one-liners (gojq)
internal/shell      Session: one persistent bash per named session; Pipe (headless) and Tmux (visible pane) backends
internal/runner     step order, checks per block, statuses, redaction, verdicts, JSON/JUnit/Markdown reports
internal/state      records of runs in progress, for cleaning up after one that was killed
internal/browser    the browser bridge (HTTP on 127.0.0.1), its client, the userscript it serves actions to, and page files (names for apps, pages and elements)
internal/tui        Bubble Tea stepper (tests: teatest, golden layout in testdata/)
e2e                 the built binary in a private tmux server, driven with real keys
```

### The shell session

Each block is written to `block-NNN/cmd.sh` and run in the session's bash as:

```sh
source "$D/cmd.sh" </dev/null >"$D/stdout" 2>"$D/stderr"; <record $? in $D/exit>
```

- `source` runs at top level, not in a function or subshell, so every assignment, `declare`, function and `cd` persists.
- Redirects keep block output off the control channel, and `</dev/null` stops a stray `cat` from eating rollator's commands.
- Output files exist from the moment the block starts, so the TUI tails them for live output.
- Background servers (`(cmd &)`) don't hold a step open.

There are two backends with one protocol:

- **Pipe** (for `run`, or `step` outside tmux): `bash --norc` reads lines on stdin. Completion is a marker line on bash's own stdout. Stopping a block signals its processes (see "Timeouts, stopping, and what to do next"), so the session and its state survive.
- **Tmux** (for `step` inside tmux): bash runs in a pane split below the TUI, a third of the window high. Rollator types a short line (` __rp N ROWS WIDTH; source …; __rx $?`). A shell helper erases it and prints `$ ` and the block's code, so the pane looks exactly as if the person had pasted the command. Output streams live through `tee`, which also keeps the copies rollator checks. Completion is the exit file appearing (then rollator waits briefly for the `tee` copies to finish). The pane gets rollator's environment, as the pipe backend does, rather than the tmux server's: rollator writes it to a private file that the pane's rc reads and deletes, so values never appear on a command line. Rollator waits for the pane's bash to say it's ready before typing anything. Stopping a block types `C-c`. **The pane is the same shell**, so `tab` puts you in it with every demo variable set. This turned out to be the prototype's best feature.

### Named terminal sessions

Some demos need two terminals: one stays in a server or an `ssh` that is tailing a log, and another runs commands against it. A command fence names the terminal it runs in.

```sh {session=server}
```

Blocks with no `session` share the default session, the one shell the rest of this document describes. `{session=default}` is that same session. A name is one word: a letter, then letters, digits, `_` or `-`. Anything else (`session=`, `session=a/b`, a space) is a parse error, with file and line.

Each name is its own persistent bash, started the first time a block uses it and kept for the rest of the run. It starts with the environment rollator was started with — the same environment the default session started with — and not with variables, functions or the directory the default session has changed to since. Opening a second terminal doesn't show what was typed in the first, and copying that state would make the new session depend on which blocks had already run and would put those values into a second pane. A value both sessions need (a port, a scratch directory) is written to a file in one and read in the other. Assignments made later stay in the session that made them. `redact` variables are masked in every session's output, reports and panes.

Blocks still run one after another, each in its own session. The step waits for a block, and that block's `{timeout=}`, `{signal=}` and `{interrupt=}` apply only to its session. A timeout or Ctrl-C signals that session's running block and no other. If the command is still alive 2s later, that session is busy: a later block in it errors, and `run` skips a later step that would use it, with the same "wouldn't stop" reason as a stuck default shell. Other sessions keep running. Cleanup for a busy or dead session runs in a fresh shell restored from that session's own snapshot. The other sessions are left as they are.

**A command that should keep running.** `{interrupt=2s}` is how a demo stops `tail -f`, or a server it only wanted to watch: the signal is sent in that session, the exit it causes isn't a failure, and the step continues. A command that should stay in the foreground of its session while later blocks run in another (a server, a log tail over `ssh`) says `{background=true}`:

```sh {session=server background=true}
tail -f "$W/server.log"
```

Rollator starts it and moves on without waiting. Nothing is waiting, so the block has no timeout, and `{timeout=}`, `{interrupt=}` or `{signal=}` on the same fence is a parse error. Nothing has finished, so an `expect` or `assert` after it is a parse error too. The session is then busy until the command ends or is stopped. A later block in it errors; blocks in other sessions run. The usual shape is a block that finishes (write a pid or a port to a file), then the `{background=true}` block that only runs the long command, then blocks in the default session that read the file. A background block contributes no checks. In Setup, getting as far as starting it is enough for the step to pass; a normal step that has no other checks is unchecked.

Stopping a background command is not a timeout. In the stepper the person focuses its pane and presses Ctrl-C. Ctrl-C in the stepper itself still interrupts only the block the stepper is waiting on. In `run` there is no person: Cleanup stops it (from a session that isn't busy, using the pid file), or the run ending closes the session. Closing a session stops the command in its foreground. A tmux pane is closed. A headless shell is sent SIGHUP for that command and then exits. A process that survives is reported, with the `kill -9` line, and is not killed unasked. Background jobs a finished block started with `&` are unchanged: they are the demo's to stop in Cleanup, as they are today.

**In the stepper, inside tmux,** the default session is the pane below the stepper, as now. Each named session is another pane in that bottom row, split beside the shell panes already there the first time it is used. The pane's title is the session name, and the window shows pane titles while those panes exist. The prompt is `rollator:name`, so the pane is recognisable even without the title. `tab` focuses the pane for the selected block: the picked command's block, otherwise the step's first command block, otherwise the default pane. **Headless `run`, and `step` outside tmux,** use a pipe shell per session, started on first use, with the same initial environment.

**Records and cleanup.** After every step, the run record snapshots each session that has started and isn't busy (`session.sh` for the default, `sessions/<name>.sh` for the others). `redact` variables are left out of each, as they are today. A busy session keeps its previous snapshot. Rollator takes that snapshot again just before a `{background=true}` block, so variables set earlier in the step are kept; the background block itself should not be the one that sets the variables Cleanup needs. The record lists every shell pane. Quitting closes every session. Orphan cleanup closes every recorded pane that is still that run's, runs Cleanup (a block with `{session=server}` in the restored server session, a block with none in the restored default), and removes the scratch directory.

### Stopping, and runs that never cleaned up

Cleanup must run however a run ends: a demo's servers and scratch files otherwise outlive it, and the next run can quietly talk to a stale server.

- **Signals.** Ctrl-C (SIGINT), `kill` (SIGTERM) and the terminal closing (SIGHUP) interrupt the running block and then run Cleanup, in both `run` and `step`. A second signal exits at once. Rollator exits 128 plus the signal's number (130 for Ctrl-C), like a shell. The headless shell runs in its own process group, so a terminal's Ctrl-C or hangup reaches only rollator, which then interrupts the block itself and keeps the shell for Cleanup. The stepper handles signals itself (not Bubble Tea, which would just quit): it stops the running step and quits, and Cleanup then runs in the shell pane.
- **Run records.** While a demo that has a Cleanup step runs, rollator keeps a record of it in `$XDG_STATE_HOME/rollator/runs/` (by default `~/.local/state/rollator/runs/`; `ROLLATOR_STATE_DIR` overrides it), readable only by the user. The record holds the demo, working directory, rollator's PID, its scratch directory and tmux shell pane (every session's pane, when the demo names more than one). It also holds a snapshot of the shell after every step — one per session that has started; see "Named terminal sessions" — the shell's variables (with their attributes), functions and working directory, as bash code. The snapshot leaves out `redact` variables, and bash's and rollator's own. The record is removed once Cleanup has run. Quitting the stepper without cleanup keeps it.
- **A shell that's busy** with a command that ignored its stop signal is also replaced for Cleanup: rollator never kills the command itself, but says which process it is.
- **A shell that died** (the whole tmux window closed, or a block ran `exit`) is replaced for Cleanup by a fresh hidden bash, restored from the snapshot. Cleanup that kills servers by PID (`kill "$HTTP_PID"`) works there; job specs like `%1` don't.
- **Orphans.** A record whose rollator is gone (`kill -9`, a crash, a reboot) is found on the next start for that demo, on that host. `rollator step` asks whether to run its Cleanup first. `rollator run` prints a warning and never runs it unasked, including when nobody is at a terminal. `rollator cleanup DEMO` runs it, in a restored shell. Each also closes the old run's shell pane, if it's still open and still that run's, and removes its scratch directory.
- **Limits.** A reused PID makes a dead run look alive until that process ends. Values in the snapshot that aren't `redact` variables are on disk until Cleanup runs, in a directory only the user can read. A Cleanup step that needs a secret must read it again itself.

### Secrets

Careful hand-written demos follow a rule: secrets never reach the terminal. The prototype found one way rollator itself broke it: reading `redact` variables printed them in the tmux pane. That is fixed with quiet reads, and a test now guards it. The rules:

- Rollator's own reads of the shell never display anything.
- Values of `redact` variables (4+ characters) are masked as `[REDACTED:NAME]` in the TUI, terminal output, reports, check messages, and expect blocks written by `u`.
- Checks run on the masked output. An expect block can say `token=[REDACTED:KV_TOKEN]`, so a block that `u` wrote still matches on the next run, and a demo can't check a secret's value by accident.
- Raw block output, which a demo *could* make contain a secret, lives only in a private scratch directory (0700) that is deleted when rollator exits. Rollator's own variable reads are deleted as soon as they are read.

### Interactive stepper (TUI)

The step list sits on the left with status icons, as a checklist. On the right is the selected step: its prose, commands, expect/assert blocks, live output, and each check with a diff.

When the demo has an introduction, the list starts with an Introduction row, above the steps and without a status, and the stepper opens on it. The right side shows the title and the introduction's prose. `enter`, `n` and `↓` begin: they select the first step and run nothing. `a` runs on from the first step. `↑` from the first step goes back to it. Keys that run or judge a step do nothing there.

A step's prose, and the `if-fails` guidance under a failed block, are Markdown. The stepper renders the parts a person reads there (paragraphs, emphasis, code, lists, links and headings) with [glamour](https://github.com/charmbracelet/glamour), wrapped to the pane. Parsing stays line-based. `NO_COLOR` keeps the words and drops the styling. `rollator run` and the reports leave the guidance as it was written.

A block often holds several commands. `→` moves focus into the step's commands, split into top-level shell commands by a bash parser (`mvdan.cc/sh`), so continuation lines, heredocs and loops stay whole, and comment lines aren't picked. `enter` runs only the picked command, in the shared shell. Its output is shown under its block, and the step's checks and status are left alone, because the checks describe the whole block. `c` copies, using the system clipboard, or else tmux's buffer, or else OSC 52.

| Key | Action |
|---|---|
| `enter` | run the step and stay on it to show the result (or, with a command picked, just that command) |
| `n` / `shift+enter` | run the step, then select the next step needing attention if it passed; with a command picked, run it and pick the next command. `shift+enter` needs a terminal that reports it (the kitty keyboard protocol; in tmux, `extended-keys`), so `n` is the one that always works |
| `→` / `←` | pick individual commands in the step (`↑`/`↓` move between them), or go back to the step list |
| `r` / `R` | run the whole step, with its checks: `r` stays, `R` moves on after a pass |
| `c` | copy the picked command, or all the step's commands, to the clipboard |
| `o` | open the last URL or file the step printed (a page, a screenshot) in the browser or viewer |
| `v` | show or hide the diagram above the step, with the nodes it works on marked (see "Diagrams") |
| `t` | show or hide timestamps, in the panel and the shell pane's prompt (`--no-times` starts with them hidden) |
| `a` | run on until something needs a person (a failure or a manual step; unchecked steps don't stop it) |
| `p` / `f` | pass/fail verdict, with optional notes (recorded in reports) |
| `s` | skip |
| `u` | accept the last output as the step's `expect` block (rewrites the demo file; cram/trycmd-style) |
| `e` | edit the commands in `$EDITOR` and run the edited copy; the demo file is unchanged |
| `tab` | focus the shell pane of the selected block's session (tmux) |
| `ctrl+c` | interrupt the running block (with its signal; Ctrl-C unless `{signal=}` says otherwise) |
| `K` | `kill -9` a command that Ctrl-C didn't stop |
| `q` | quit, offering to run cleanup first |
| `?` | the Help screen: every key, grouped by task, with the version and home page. From it, `a` opens About (and a small animation of a man walking with his rollator). `?`, `esc` or `q` closes them; `ctrl+c` still interrupts a running step |

The mouse works too. A click on the Introduction or a step in the list selects it, as `↑`/`↓` would. A click on a command in the detail picks it, as `→` would (on a continuation line, the whole command; on a comment, nothing). A second click on the same command within half a second runs it, as `enter` would. The wheel scrolls the detail, or the Help screen. Clicks do nothing while something runs, or over Help, About, the notes prompt or the cleanup question. The stepper asks for cell-motion mouse reporting, so selecting text takes shift+drag (option+drag in some macOS terminals).

### Diagrams

Commands and prose say what a step does. A picture shows where in the system it happens. A demo draws one with an ordinary `mermaid` fence, which GitHub renders, so the demo still reads as a document:

````markdown
# Demo: kv

```mermaid
graph TD
shell[demo shell] -->|kv| kv[kv.sh]
shell -->|curl| http[HTTP server]
kv --> store[(store dir)]
http --> store
```

## 5. The store is served over HTTP

```sh {name=http highlight=http,store}
curl -s "$B/store/greeting"
```
````

- **Which diagram.** Mermaid fences in the introduction are the demo's diagram. A step with mermaid fences of its own shows those instead: a sequence diagram of one exchange, say. Several fences show one under another. They leave the prose, as command fences do, so the stepper doesn't show their source. `run`, `exec` and the reports ignore them.
- **`highlight=`** on a command fence names, separated by commas, the flowchart nodes that block works on: the node ids (`http`), not their labels. A step marks every node its blocks name. With a command picked (`→`), the step marks only that command's block, if the block names any. Each name must appear, as a whole word, in the diagram the step shows, so a typo or a renamed node is a parse error with the file and line. Mermaid isn't parsed beyond that. A highlight in a demo with no diagram is an error too. A manual step has no command fence, so it can't highlight. Give it a diagram of its own if it needs one.
- **In the stepper**, `v` draws the diagram at the top of the right pane, above the step's prose. It stays on as the selection moves, so the marks follow the steps: a "you are here" through the demo. On the introduction it shows the demo's diagram unmarked. Marked nodes have a bold, coloured label and box, and a caption under the diagram names them (`▸ here: http, store`), which is all `NO_COLOR` keeps. A diagram that doesn't draw (a kind the renderer lacks, a syntax error) shows the renderer's message and the fence's line in its place. `v` in a demo without one says how to add one.
- **Drawing** is [mermaid-ascii](https://github.com/AlexanderGrooff/mermaid-ascii)'s: flowcharts (`graph`, `flowchart`), sequence diagrams and ER diagrams, in box-drawing characters. Rollator draws boxes without blank rows inside, because a pane is short. Marks work only for flowchart nodes, which the renderer can colour by class: rollator adds a class of its own to the named nodes and reads the drawing back cell by cell, dropping any colours the demo's own `classDef`s give, then marks the box around each marked label. Sequence and ER diagrams draw unmarked. A drawing wider than the pane is drawn again with less room between nodes, and cut at the pane's edge if it still doesn't fit. The renderer's own fitting isn't used: it counts the colour markup as width, and squeezes nodes until edges run over labels.
- **Not done.** Blinking or animated marks: a terminal offers little more than blinking colours, which would distract more than they help. A browser view (`V`) is planned: see the roadmap.

### A directory of demos

`rollator step DIR` (and `rollator DIR` on a terminal) lists the `*.md` files directly in that directory. It does not open subdirectories. Each file that parses is a row: its name, title, and step count. A file that does not parse is listed with the error and cannot be opened; a file with no steps cannot be opened either. Enter opens the selected demo in the stepper, in a new shell. `q` there offers that demo's cleanup, exactly as quitting a single demo does, and then returns to the menu. The menu shows each demo's last outcome from this process (OK or FAIL, and how many steps passed, failed, and so on) when something actually ran. `q` on the menu exits. Nothing in the shell carries from one demo to the next.

Run records stay per demo file, so `rollator cleanup FILE` still finishes one that was left, including after the menu process has exited. `rollator list DIR` prints the same catalog. `rollator run DIR` and `rollator cleanup DIR` are rejected: both act on one demo. Running every file in a directory would need its own rules for failures, reports and `--update`, which the menu does not pretend to be. On a terminal that is not interactive (CI, or stdout not a terminal), a bare directory is rejected the same way, with the list command named in the message. `--include`, `--report-json`, `--report-junit` and `--report-md` also require one demo file.

### Timestamps

Each block's output header in the panel ends with its timing, dim: `14:02:31 → 14:02:32 · 1.2s`. The shell pane's prompt shows the same for the last command, whether rollator ran it or the person typed it, plus ` · exit N` when it failed. The prompt's timing comes from bash itself (`PS0` and `EPOCHREALTIME`, so bash 5 or later), and the tmux backend reports those numbers to rollator, so the panel and the pane always agree. `t` hides both when the timing would distract. The JSON report records each block's start time and duration.

### Reports

- **JSON** (`--report-json`) is for coding agents. Per step it records status, duration, verdict, notes and errors, and per block the code, start time, duration, exit code, stdout, stderr and each check with its message, all redacted.
- **JUnit** (`--report-junit`) records the same run in a form other tools already read. Unchecked and manual steps count as skipped.
- **Markdown** (`--report-md`) is the run short enough to paste into a coding agent's prompt. It opens with the title, the demo's path, OK or FAIL and the counts by status. Each step that counts against the run (failed, errored or left pending, and under `--strict` unchecked and manual too) gets a section with only what it takes to act on it: its id, title and line; the reviewer's `f` notes; and for each block that failed, its line, exit code and code, the failed checks with their messages and diffs, the block's error, any process left running, stderr, stdout when no expect diff already shows it, and its `if-fails` guidance as written. Every other step is one line: id, title and status, and why it was skipped. Long text is cut in the middle, keeping its first and last lines, with a line saying how many were cut (code 10 lines, output 12, check messages 24, and any line past 200 characters). Code fences are longer than any run of backticks in what they hold.

All three are written by `run` and by `step` when the person quits, and hold only redacted text: block code, output, check messages, errors, guidance and the reviewer's notes.

## What the prototype showed

The prototype was tried on an existing hand-written demo for an HTTP job-queue service: about ten steps of curl and jq against a local server, all sharing state from Setup.

1. **The persistent shell is the right core.** The demo ran unchanged: exported and unexported variables, `ID=$(jq …)` captures, `cd` in subshells, heredocs, `$SECONDS` polling loops and a background server. Converting it meant only adding frontmatter, about ten expect/assert blocks and one attribute.
2. **Prose expectations drift from reality, so `u` is essential.** One step's prose showed a JSON response and a status code on one line, but the server ends its JSON with a newline. An expect block written from the prose was wrong. Expected workflow: agents write demos with prose and loose checks, a person runs them and freezes good output with `u`, and a later `rollator run --strict` checks they still match.
3. **Unordered output needs a better tool than a list of `contains`.** Two steps fan out work in parallel, so line order varies, and each needed 5–9 assert lines. Proposed: `expect {order=any}`, which matches lines as a multiset. (Since done: `expect {order=any}`.)
4. **Sleeps are the demos' main flakiness and slowness.** Steps that wait on async work used `sleep 3`. Proposed: `{retry=10s}` on a block, which reruns it until its checks pass or the time runs out. This needs blocks to be idempotent, which demos should state. (Later decision: no automatic retries. Waiting is an ordinary command with a timeout, plus guidance on what to do next: see "Timeouts, stopping, and what to do next".)
5. **Killing rollator without cleanup leaves servers running.** A killed tmux session left the demo's server listening on its fixed port. The next run quietly talked to the stale server, and its first step failed with confusing output. Needed: run cleanup on SIGHUP, SIGTERM and SIGINT, and record the run's state in a file so the next start can say "a previous run didn't clean up; run its cleanup?" Demos can help themselves by using a free port, as the kv example does. (Since done: see "Stopping, and runs that never cleaned up".)
6. **Slug IDs from long headings are unwieldy** (`8-the-owner-approves-through-the-ui-and-the-loop-commits`). Cap them at about 4 words, or use the heading's number (`8`). (Since done, as shortest unique name prefixes.)
7. **Rollator's own shell plumbing must be invisible.** The first tmux transcript was unreadable: long `source '/var/folders/…'` lines. That led to the short self-erasing line and the helpers above.
8. **Line-based parsing was enough,** and it gives exact line numbers for errors and for `u` rewrites. (Since done for display only: the stepper renders prose with glamour. See "Interactive stepper".)

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Language/stack | Go, Bubble Tea v2, lipgloss, gojq, yaml.v3 | single binary; same stack as Runme |
| Releases | git tag `v*` runs `make all`, then, if it passes, builds binaries and updates the Homebrew formula | `brew install` of a tagged binary; `--version` is the formula test |
| Command language | bash only | simplicity; real test suites cover the rest |
| State between steps | one persistent bash per session, one session unless a fence names another | matches how demos are written and run by hand; a second terminal does not inherit what the first one typed (see "Named terminal sessions") |
| Checks | `expect` snapshot + `assert` one-liners | snapshot for the common case, one-liners for JSON and unordered output |
| Runme compatibility | a tie-breaker only: attribute syntax plus `name` and `excludeFromRunAll`; no dependency on Runme | Runme's TUI isn't importable; its attributes are cheap to match, but working in Runme isn't a goal |
| Parser | line-based scanner | exact line numbers; the format needs only headings and fences |
| Prose in the stepper | glamour, on lipgloss v2, cached per step and width | display only; `NO_COLOR` and a failed render keep readable text in the pane |
| Manual steps | no syntax: a step without commands is manual; one with commands but no checks is unchecked | existing prose demos work as is |
| Browser steps | `rollator browser` actions in command blocks, done by a userscript in the person's own browser through a bridge rollator runs | WebDriver (Selenium, geckodriver), the Chrome DevTools protocol and Playwright each start or attach to a browser launched for automation: Firefox must be started with `--marionette`, and Chrome 136 and later refuse remote debugging of the default profile. None of them reach the browser the person already has open, and they control the whole browser, where a userscript's `` limits it to the demo's sites. The userscript works in any browser with a userscript manager |
| Diagrams | `mermaid` fences, drawn as text in the stepper by mermaid-ascii; `highlight=` on command fences marks flowchart nodes | GitHub renders mermaid, so the demo stays a document; the person stays in the terminal; the highlight sits on the block that does the work, so a picked command marks its own nodes |
| Names for browser elements | page files in JSON or YAML, with a JSON Schema; names resolved by `rollator browser`, the page checked by the userscript | data can be checked before a run and by editors; a scripting language (page objects as classes) would make rollator a test framework, which it isn't. Bare `Page.Element` names read better in a demo than a prefix would; a name's first part must be a known app or page, so CSS selectors keep working |

## Open questions

1. **How does Runme render `expect` and `assert` fences?** Dropped: working in Runme is a nice-to-have, so nobody needs to check.
2. **Should `u` rewrite the demo in place, or write a patch for review?** Settled: in place. git shows the diff.
3. **Retry semantics:** settled: no automatic retries (see trial finding 4).
4. **Bubble Tea v1 or v2?** Settled: v2, for `shift+enter` (it reads the kitty keyboard protocol). Its renderer redraws only changed cells, so the TUI tests read the screen through a snapshot message instead of searching the output stream.
5. **Browser steps:** settled: `rollator browser` actions done by a userscript in the person's own browser (see "Browser steps"). Tools that keep their own browser open between calls (`playwright-cli`, `agent-browser`) still work from ordinary blocks, and `o` opens a screenshot or URL a step prints.
6. **A step that points at another demo file.** A walkthrough might want to hand the person to a different file ("now open the auth demo") instead of only listing a directory and letting them pick. That is a separate feature: it would have to say which file, whether that demo gets a fresh shell, and how cleanup of the caller and the callee fit together. Not built. Choosing a file from `rollator step DIR` is the way to open another demo for now.
7. **The userscript under a real userscript manager:** the automated tests run it in headless browsers with a stand-in for `GM_xmlhttpRequest`, not inside Tampermonkey or Violentmonkey. By hand, `examples/browser-demo.md` runs in Firefox with Tampermonkey, `eval` of a page global included. Still to check: Chrome and Violentmonkey, and whether Firefox's matching honours `@match http://localhost/*` for every port, as Chrome's does (the example uses 127.0.0.1).
8. **Sections above steps.** The introduction is the prose under the title, because a fixed heading name such as `## Introduction` or `## Conclusion` would be one more special name, like Setup and Cleanup. A closing section (a conclusion, next steps, references after Cleanup) needs a place too. One shape that would hold both: `#` the title, `##` the parts (`## Introduction`, `## Steps`, `## Conclusion`), and `###` the steps. That breaks every existing demo, so it waits for more demos to show whether it is needed. Not built.

## Roadmap from here

1. **Harden the prototype.**
   - Done: cleanup runs on SIGINT, SIGTERM and SIGHUP in both modes, and run records let a later rollator clean up after one that was killed (see "Stopping, and runs that never cleaned up"). The end-to-end suite covers each way of stopping, and `kill -9` followed by each way of cleaning up.
   - Done: the runner reports progress through hooks and returns results for the TUI to record, so the TUI never reads state another goroutine writes. The data race the prototype had is gone, and `make all` runs the tests with `-race`.
   - Done: teatest tests drive the TUI in-process (keys in, screen text, final state and demo file out), plus a golden file for the layout.
   - Done: an end-to-end suite (`e2e/`, part of `make all`, or `make e2e` alone) runs the built binary in a private tmux server and sends real keys, `shift+enter` included. It reads both the stepper and the shell pane, and after every scenario checks that the shell pane closed, TMPDIR is empty, nothing is still running, and bash printed no errors. It found three bugs the other tests couldn't: re-running the example's Setup leaked its scratch directory and server, the shell pane didn't get rollator's environment, and rollator could type into the pane before bash had started.
   - Seen once and not reproduced: `bash: child setpgid (…): Operation not permitted` in the shell pane, after a block that started a background job. The e2e suite fails if it recurs.
   - Done: `rollator step DIR` opens a menu of that directory's demos (see "A directory of demos").
2. **Format features from the trial:**
   - Done: `expect {order=any}`, short step IDs (name prefixes), and `rollator run --update`.
   - Done: `rollator exec` prints a step's commands for the current shell to eval, and `rollator completion` prints bash, zsh and fish scripts.
   - Done: a timeout on every command (15s by default, `{timeout=…}` per block), a countdown as it nears, `{signal=…}` and `{interrupt=…}`, reports of commands that won't stop, and `if-fails` guidance.
   - Done: named terminal sessions (`{session=…}`, `{background=true}`): see "Named terminal sessions".
   - Dropped: `{retry=…}`: no automatic retries.
3. **Agent loop:**
   - Done: a Markdown report (`--report-md`) that is short enough to paste into a coding agent's prompt (see "Reports").
   - A skill or format reference that teaches agents to write demos.
   - Converting more real hand-written demos, to see the format against real walkthroughs.
4. **Diagrams:** done: `mermaid` fences drawn in the stepper with `v`, and `highlight=` to mark where each step works (see "Diagrams"). Next: `V` to open the diagram in the browser, drawn by Mermaid itself and kept in step with the stepper's selection, as editors' live Markdown previews are. Later, perhaps: marks for sequence diagram participants and messages, highlights for manual steps, and the step's prose in the same browser view.
5. **Browser steps:** done: `browser: true`, `rollator browser` actions through a userscript and a local bridge, and `o` to open what a step printed (see "Browser steps"). Done: page files that name apps, pages and elements (see "Names for pages and elements"). Later, perhaps: asking for the environment in the stepper, and checking a demo's names against its page files before it runs. Next: check the userscript in Chrome and under Violentmonkey (open question 7).
