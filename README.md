# rollator

A tool to assist human review of what coding agents build. Rollator runs Markdown demos one step at a time in a TUI, so a person can watch a system do what the demo says. `rollator run` checks the same demo headless, when nobody is stepping through it.

A demo is ordinary Markdown. Its `#` heading is the title, and the prose under it is the introduction: the stepper opens on it, and `enter` begins with the first step. Each `##` heading is a step: its `sh` fences are the commands, and optional `expect` / `assert` fences check them. All steps share one bash session, so variables set in Setup are there in step 9. A fence can name another terminal with `{session=server}` when a command should keep its own shell (a server, a log tail). `{background=true}` leaves that command running and moves on; the session starts with rollator's environment, not with variables the other session set later.

## Install

```sh
brew install kjhaber/tap/rollator
```

Or build from source (Go 1.26 or later): `make build` writes `bin/rollator`. A release is a git tag `v*`; GitHub Actions then runs `make all` on that commit and, only if it passes, builds the binaries and updates the Homebrew formula.

```sh
make all                                    # vet, test (end-to-end tests need tmux), build bin/rollator
bin/rollator list examples/kv-demo.md       # show the steps it found
bin/rollator step DEMO.md                   # interactive; inside tmux, the shell gets a pane below
bin/rollator step DEMOS/                    # choose a demo in that directory, then step through it
bin/rollator list DEMOS/                    # list the *.md demos there (not in subdirectories)
bin/rollator run --report-json r.json DEMO.md   # headless; exit 1 when a check fails
bin/rollator run --report-md r.md DEMO.md       # the same run as a short Markdown summary for a coding agent
bin/rollator run --update DEMO.md            # rewrite the expect blocks that failed with the actual output
bin/rollator cleanup DEMO.md                # run the cleanup of an earlier run that was killed first
bin/rollator exec --step setup DEMO.md      # print that step's commands; eval them in this shell
bin/rollator browser userscript > rollator.user.js   # the userscript for browser demos (see below)
bin/rollator --version                      # print the version
```

`rollator exec` runs nothing. It prints the step's command blocks so the current shell can eval them, and `cd` and variables stick:

```sh
eval "$(rollator exec DEMO.md --step setup)"
```

`--step` repeats, in order. It takes a step id, name, or name prefix, the same as `--include`. The blocks are bash. Bash and zsh can both eval the output; a block that uses bash-only syntax is yours to judge under zsh.

Shell completion covers subcommands, flags, demo files, and step ids and names after `--step` and `--include`:

```sh
# bash, in ~/.bashrc
eval "$(rollator completion bash)"

# zsh, in ~/.zshrc, after compinit
eval "$(rollator completion zsh)"
```

Fish: `rollator completion fish > ~/.config/fish/completions/rollator.fish`.

`examples/kv-demo.md` walks through a toy key-value CLI (`examples/kv.sh`) and a small HTTP server, and shows every kind of step the format has. Run it from the repo root: `bin/rollator step examples/kv-demo.md` (it needs `jq`, `curl` and `python3`). `make all` also runs it headless, as one of the project's tests.

`rollator step` on a directory lists the markdown files there, one level deep, with each demo's title and step count. Enter opens one in its own shell. `q` offers that demo's cleanup and returns to the list, which shows how the demo came out this time; `q` on the list exits. `rollator run` and `rollator cleanup` still take one demo file. `rollator list` on a directory prints the catalog.

See [docs/design.md](docs/design.md) for the format, architecture and what the prototype taught us, and [docs/research/prior-art.md](docs/research/prior-art.md) for the tools considered.

Status: prototype.

In the stepper: `enter` runs a step and stays on it so you can read the result, while `n` (or `shift+enter`, in terminals that report it) runs it and moves on to the next step once it passes. `a` keeps going until something needs you. `→` picks single commands (`enter` runs just that one, `n` runs it and picks the next), `r`/`R` run the whole step (staying, or moving on), `c` copies, `o` opens the last URL or file the step printed, `v` shows or hides the demo's diagram, and `t` shows or hides timestamps. `p`/`f` record your verdict with notes, `u` accepts the output as the expected snapshot, `tab` jumps to the shell pane for the selected block's session, `K` kills a command that Ctrl-C didn't stop, and `?` opens a Help screen with every key, and `a` there shows About. The mouse works too: click a step or a command to select it, double-click a command to run it, and scroll the detail with the wheel (shift+drag selects text).

Every command has a timeout: 15s unless the block (`{timeout=2m}`), `--timeout` or the demo says otherwise. `rollator run` stops a command at its timeout with Ctrl-C (or the block's `{signal=…}`). If that doesn't stop it, rollator says which process is left and how to kill it, and doesn't kill it itself. The stepper counts down to the timeout and leaves stopping to you. `{interrupt=1s}` presses Ctrl-C for the demo, for commands like `tail -f`. An `if-fails` fence after a command says what to do when it fails, and `if-fails timeout` when it times out. In the stepper, a step's prose and that guidance are rendered as Markdown (bold, code, lists, links), wrapped to the pane; `rollator run` shows the guidance as written. There are no automatic retries: to wait for something, use a command that waits, and its timeout bounds it.

A ` ```mermaid ` fence in the introduction is a picture of the system, which GitHub draws as it is. In the stepper, `v` draws it as text above the selected step, and a command fence's `{highlight=server,store}` marks the flowchart nodes that block works on, so the picture shows where each step is. A step with a mermaid fence of its own shows that one instead.

Reports: `--report-json` (every block's code, output and checks), `--report-junit` (for CI tools) and `--report-md` (a short summary to paste into a coding agent's prompt: the counts, then for each failed or errored step its id and line, the failed check and its diff, an excerpt of stderr, the demo's `if-fails` advice and your `f` notes; one line for each other step). `rollator step` writes them when you quit. Values of `redact` variables are masked in all three, and long output is cut to an excerpt that says how much it left out.

Stopping a run never skips its cleanup. Ctrl-C, `kill` and closing the terminal all interrupt the running block and then run the demo's Cleanup (a second signal exits at once). If rollator is killed outright, the next `rollator step` offers to run the old run's cleanup, `rollator run` says so, and `rollator cleanup DEMO.md` runs it.

## Demos in your own browser

A demo whose frontmatter says `browser: true` under `rollator:` can drive a tab of your everyday browser (Firefox, Chrome, any browser with a userscript manager). Its blocks call `rollator browser` actions, so the stepper shows each one before it runs:

```sh
rollator browser goto "$B/" --timeout 25s   # with no tab connected, opens the page in your default browser
rollator browser type '#name' 'Ada'
rollator browser click '#greet'
rollator browser text '#out'                # prints it, for expect and assert blocks
```

The actions are `goto`, `url`, `title`, `click`, `type`, `wait`, `text`, `html`, `count` and `eval` (`rollator browser help` lists them). One fails with exit 1 and says why. While the demo runs, rollator serves a bridge on 127.0.0.1 (port 47390; `ROLLATOR_BROWSER_PORT` changes it). A userscript in the browser talks to the bridge and runs each action in the page. Install it once: `rollator browser userscript > rollator.user.js`, then import that file into Tampermonkey (Utilities → Import from file) or Violentmonkey. It runs only on the pages its `@match` lines allow: localhost and 127.0.0.1 by default, or `--match 'https://staging.example.com/*'` (repeatable). It holds a token from rollator's state directory, so web pages can't use the bridge. Actions go to the tab the demo last used, or else the one you focused last.

`examples/browser-demo.md` shows it end to end. The userscript can't take screenshots: for those, call a browser tool such as `playwright-cli` from a block. `o` opens the file path it prints, as it opens URLs. `ROLLATOR_OPEN` replaces the desktop's `open`/`xdg-open` for both.

### Names for pages and elements

Selectors like `#addr1` break when a page changes, and they don't tell a reviewer much. A page file names them once, in JSON or YAML, and demos use the names:

```json
{
  "id": "GreeterApp",
  "location": { "dev": "http://127.0.0.1:$PORT/", "prod": "https://greeter.example.com/" },
  "pages": {
    "GreeterPage": {
      "name": "Greeter page",
      "match": { "title": "Greeter" },
      "elements": {
        "Name": { "type": "input", "selector": "#name", "description": "Name box" },
        "Output": { "jsLocator": "document.getElementById('out')", "description": "Greeting" }
      }
    }
  }
}
```

List the files under `pages:` next to `browser: true`, relative to the demo. Then `rollator browser type GreeterPage.Name 'Ada'` types into `#name`, once the tab has checked that it is on the Greeter page (its title, URL pattern and/or selector, whichever `match` gives). A failure says what it was looking for: `no element matches Name box (GreeterPage.Name: #name)`. `goto GreeterApp` loads the app's location for `ROLLATOR_ENV` (set it before running, or in Setup; an app with one location needs none), with `$VARS` from the demo's shell. `goto GreeterPage` adds the page's `path`, and `wait GreeterPage` waits until the tab is on that page. `App.Page.Element` says which app when two have a page of the same name. A name the files don't know fails before anything reaches the browser, and `rollator browser pages FILE` checks a file and lists what it names. [docs/pages.schema.json](docs/pages.schema.json) is the schema, for editors and CI. Names need the current userscript: an older one is refused with word to reinstall it.

License: MIT (see [LICENSE](LICENSE)).
