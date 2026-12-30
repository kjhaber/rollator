# AGENTS.md

Rollator runs Markdown demos step by step in a TUI, or headless with `rollator run`, so a person can review what coding agents build and see that a demo still does what it says. [docs/design.md](docs/design.md) is the source of truth for the demo format, architecture, decisions and roadmap: read the section you're changing before you change behaviour, and update it in the same commit.

## Working on a wn item

Other agents work on other items at the same time, each in its own worktree. Stay inside yours.

1. **Claim and branch.** `wn claim <id>`, then `git worktree add -b <branch> .claude/worktrees/<branch> main` and work only there. Record the branch on the item (`wn:branch` note).
2. **Red first.** Write the test, run it, and see it fail for the reason you expect (a compile error doesn't count). Then make it pass without editing the test. Pick the layer that can see the bug:
   - `internal/plan`, `internal/check`, `internal/runner`: parsing, matching, run semantics.
   - `internal/tui`: teatest with the screen helper. Layout changes update the golden: `go test -count=1 ./internal/tui -run Golden -update`.
   - `e2e/`: anything involving tmux, signals, processes, real keys or leftovers. It runs the built binary in a private tmux server.
3. **Green and documented.** `make all` passes: vet, gofmt, the race-enabled tests and the e2e suite (about a minute). The docs say what changed: README for anything a user sees, design.md for the format and behaviour, and the Help screen (`internal/tui/about.go`) for keys.
4. **Hand back.** Rebase onto the current `main`, rerun `make all`, and commit on your branch. Merging and pushing are the user's call: report the branch, its commits and what you verified, and stop. Mark the wn item done after the user merges, with the merge commit in the message.

Edits to the shared hot spots (`docs/design.md`'s roadmap, README's key paragraph, `internal/tui/tui.go`'s key switch) should stay small and local, so parallel branches merge cleanly.

## Conventions

- **Docs, examples and tests stand alone.** They name no other project, product or employer.
- **Rollator stands in for a person.** No automatic retries. A stuck command is stopped with its block's signal and reported, with what to do next. Rollator never kills one unasked.
- **Secrets never reach the terminal.** `redact` variables are masked everywhere and kept out of demos (`u`, `--update`), reports and shell snapshots. A new output path needs a test that the demo token can't leak through it.
- **Tests leave nothing behind.** Long-running processes in demos are single processes with the scratch dir in their arguments (`tail -f "$W/x"`, never a `bash -c` wrapper), so leak checks can see them. Scratch dirs come from `mktemp -d "${TMPDIR:-/tmp}/name.XXXXXX"`, because macOS's plain `mktemp -d` ignores TMPDIR. Stop only processes you started, by PID.
- **tmux in tests is private.** e2e uses its own `-L` socket per test. Shell tests make sessions on the default server, so their names include the PID. Keep new ones that way: never touch the user's own sessions.
- **The shell pane's setup is bash inside a Go string** (`rc` in `internal/shell/tmux.go`). Test changes to it in tmux, not just the pipe shell.

Toolchain: `mise.toml` pins Go, Python and jq. tmux, bash and curl come from the system.
