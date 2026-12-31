package e2e

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
)

// md writes plans readably inside Go raw strings: ~~~ becomes a ``` fence.
func md(s string) string { return strings.ReplaceAll(s, "~~~", "```") }

// life is a plan with the usual shape: a Setup that makes a scratch
// directory and starts a background process (and tidies up after itself
// when run again), checked steps, a slow step, a manual step, and Cleanup.
// Its long-running processes are single processes with $W in their arguments
// (tail -f "$W/…"), so noLeftovers can see them: a wrapper like bash -c
// would hide a child that outlives it.
var life = md(`# Life

## Setup

~~~sh
[ -n "${BG-}" ] && { kill "$BG" 2>/dev/null; wait "$BG" 2>/dev/null; }
[ -n "${W-}" ] && rm -rf "$W"
export W=$(mktemp -d "${TMPDIR:-/tmp}/life.XXXXXX")
touch "$W/bg"; tail -f "$W/bg" >/dev/null 2>&1 &
BG=$!
~~~

## 1. One

~~~sh
echo one
~~~

~~~expect
one
~~~

## 2. Two

~~~sh
echo two
echo more
~~~

~~~expect
two
more
~~~

## 3. Slow

~~~sh {excludeFromRunAll=true}
touch "$W/slow"; tail -f "$W/slow"
~~~

~~~assert
exit 0
~~~

## 4. Look

A person checks something here; there are no commands.

## Cleanup

~~~sh
kill "$BG" 2>/dev/null; wait "$BG" 2>/dev/null
rm -rf "$W"
~~~
`)

// The run keys, delivered as real key presses through tmux: lowercase stays
// on the step to show the result, n, shift+enter and R move on.
func TestRunKeys(t *testing.T) {
	x := start(t, plan(t, life))

	x.keys("Enter")
	x.waitUI("1 passed")
	if got := x.selected(); got != "Setup" {
		t.Fatalf("enter moved to %q; it should stay on Setup", got)
	}

	x.keys("S-Enter") // runs Setup again, then moves on
	x.waitSelected("1. One")

	x.keys("n")
	x.waitUI("2 passed")
	x.waitSelected("2. Two")

	// In the command view, n runs the picked command and picks the next one.
	x.keys("l", "n")
	x.waitUI("ran the selected command")
	x.waitUI("▸ echo more")
	if got := x.selected(); got != "2. Two" {
		t.Fatalf("running one command moved to %q", got)
	}

	x.keys("R") // the whole step, then on
	x.waitUI("3 passed")
	x.waitSelected("3. Slow")

	x.quit(true)
	x.noLeftovers()
}

// The shell pane reads as if each command had been pasted at the prompt,
// with a discreet timing line in the prompt that t hides, and the stepper's
// output header carries the same timing.
func TestShellPaneLooksTyped(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("n") // Setup, on to 1. One
	x.waitSelected("1. One")
	x.keys("Enter")
	x.waitUI("2 passed")

	timing := `\d\d:\d\d:\d\d → \d\d:\d\d:\d\d · \d+ms`
	x.waitShellRe(regexp.MustCompile(`(?m)^\$ echo one\none\nrollator .*` + timing + `\n\$ $`))
	x.waitUIRe(regexp.MustCompile(`output \(exit 0\)\s+` + timing))
	if s := x.Shell(); strings.Contains(s, "── ") || strings.Contains(s, "__r") {
		t.Errorf("rollator's own decorations or helpers show in the shell pane:\n%s", s)
	}

	x.keys("t")
	x.waitUI("timestamps off")
	x.keys("Down", "Enter") // 2. Two
	x.waitUI("3 passed")
	x.waitShellRe(regexp.MustCompile(`(?m)^more\nrollator [^\n]*\n\$ $`))
	if regexp.MustCompile(`(?m)^more\nrollator .*` + timing).MatchString(x.Shell()) {
		t.Errorf("prompt still shows timing with timestamps off:\n%s", tail(x.Shell(), 10))
	}
	if regexp.MustCompile(`output \(exit 0\)\s+` + timing).MatchString(x.UI()) {
		t.Errorf("stepper still shows timing with timestamps off:\n%s", x.UI())
	}

	x.quit(true)
	x.noLeftovers()
}

func TestQuitRunsCleanup(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("Enter")
	x.waitUI("1 passed")
	x.quit(true)
	x.noLeftovers()
}

// Quitting without cleanup leaves what the plan made, by design, and a
// record of the unfinished run: `rollator cleanup` finishes it later, in
// a fresh shell restored from the run's variables.
func TestQuitWithoutCleanup(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("Enter")
	x.waitUI("1 passed")
	x.quit(false)
	if names := leftNames(x); len(names) != 1 || !strings.HasPrefix(names[0], "life.") {
		t.Errorf("TMPDIR holds %v; want just the plan's scratch directory", names)
	}
	x.waitUI("rollator cleanup")

	x.launch("cleanup", x.planPath)
	x.waitUIRe(regexp.MustCompile(`✓\s+Cleanup`))
	if st := x.exited(); st != 0 {
		t.Errorf("rollator cleanup exited %d", st)
	}
	x.noLeftovers()
}

// ctrl+c stops a slow command promptly, and the shell carries on.
func TestInterrupt(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("Down", "Down", "Down")
	x.waitSelected("3. Slow")
	x.keys("Enter")
	x.waitShellRe(regexp.MustCompile(`(?m)^\$ touch "\$W/slow"; tail -f`))
	x.waitUI("running")
	x.keys("C-c")
	x.waitUIRe(regexp.MustCompile(`3\. Slow  ! errored`))

	x.keys("Up", "Up", "Enter") // 1. One still runs
	x.waitUI("✓ 1. One")
	x.quit(true)
	x.noLeftovers()
}

// a runs on until a person is needed: here the manual step, skipping the
// step excluded from run-all.
func TestRunOn(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("a")
	x.waitSelected("4. Look")
	x.waitUI("manual step")
	x.waitUI("3 passed")
	x.waitUI("1 skipped")
	x.quit(true)
	x.noLeftovers()
}

// The example plan, worked through as a reviewer might: Setup run twice by
// accident, then run on. The token is masked everywhere rollator draws it;
// in the shell pane it shows only where a command printed it (kv config),
// as it would by hand.
func TestExampleInTheTUI(t *testing.T) {
	needs(t, "jq", "curl", "python3")
	const token = "s3cr3t-demo-token"
	x := start(t, "examples/kv-demo.md")

	// It opens on the introduction: the prose under the title.
	x.waitSelected("Introduction")
	x.waitUI("stores keys as files")
	x.keys("Enter") // begins: selects Setup
	x.waitSelected("Setup")
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("Enter") // Setup again
	x.waitFor("Setup to run again", func() bool {
		return strings.Count(x.Shell(), "export T=$(mktemp -d") == 2 && !strings.Contains(x.UI(), "running")
	})
	x.keys("a")
	x.waitSelected("8. Browse the store")
	if strings.Contains(x.UI(), token) {
		t.Errorf("token in the stepper:\n%s", x.UI())
	}
	x.keys("Up")
	x.waitSelected("7. Look over the config")
	x.waitUI("[REDACTED:KV_TOKEN]")
	if strings.Contains(x.UI(), token) {
		t.Errorf("token in the stepper:\n%s", x.UI())
	}

	// In the shell pane, the token appears only in kv config's output, and in
	// the plan's own commands (Setup writes the demo token to a file).
	src, err := os.ReadFile(filepath.Join(repoRoot, "examples/kv-demo.md"))
	if err != nil {
		t.Fatal(err)
	}
	planLines := map[string]bool{}
	for _, l := range strings.Split(string(src), "\n") {
		planLines[l] = true
	}
	inConfig := false
	for _, line := range strings.Split(x.Shell(), "\n") {
		if strings.HasPrefix(line, "$ ") {
			inConfig = line == "$ kv config"
		}
		if strings.Contains(line, token) && !inConfig && !planLines[line] {
			t.Errorf("token in the shell pane outside kv config's output: %q", line)
		}
	}

	x.quit(true)
	x.noLeftovers()
}

// ? opens Help, a there opens About with its walking animation, and q
// closes them without quitting rollator.
func TestHelpAndAbout(t *testing.T) {
	x := start(t, plan(t, life))
	x.keys("?")
	x.waitUI("about rollator")
	x.waitUI("https://github.com/kjhaber/rollator")
	x.keys("a")
	x.waitUI("About")
	first := x.UI()
	x.waitFor("the walker to move", func() bool { return x.UI() != first })
	x.keys("q")
	x.waitSelected("Setup")
	x.keys("Enter") // still running, and taking keys
	x.waitUI("1 passed")
	x.quit(true)
	x.noLeftovers()
}

// Headless runs clean up when stopped: Ctrl-C at the terminal, SIGTERM,
// or the terminal closing (SIGHUP). Ctrl-C and SIGTERM also report it.
func TestRunCleansUpWhenStopped(t *testing.T) {
	for _, how := range []string{"ctrl-c", "sigterm", "hangup"} {
		t.Run(how, func(t *testing.T) {
			x := newTerm(t)
			p := plan(t, life)
			x.launch("run", "--include", "slow", p)
			x.waitShellless("3. Slow")
			pid := x.pid()
			switch how {
			case "ctrl-c":
				x.must("send-keys", "-t", x.ui, "C-c")
			case "sigterm":
				x.signal(syscall.SIGTERM)
			case "hangup":
				x.must("kill-pane", "-t", x.ui) // the terminal goes away
			}
			x.gone(pid)
			if how != "hangup" {
				x.waitUI("Cleanup")
				if st, want := x.exited(), map[string]int{"ctrl-c": 130, "sigterm": 143}[how]; st != want {
					t.Errorf("exit %d, want %d", st, want)
				}
			}
			x.noLeftovers()
		})
	}
}

// The stepper cleans up when stopped by SIGTERM (in its shell pane), or
// when its whole window closes and takes the shell pane with it (in a
// fresh shell restored from the run's variables).
func TestStepCleansUpWhenStopped(t *testing.T) {
	for _, how := range []string{"sigterm", "window-closed"} {
		t.Run(how, func(t *testing.T) {
			x := start(t, plan(t, life))
			x.keys("Enter")
			x.waitUI("1 passed")
			pid := x.pid()
			if how == "sigterm" {
				x.signal(syscall.SIGTERM)
				if st := x.exited(); st != 143 {
					t.Errorf("exit %d, want 143", st)
				}
			} else {
				x.must("kill-window", "-t", x.ui)
			}
			x.gone(pid)
			x.noLeftovers()
		})
	}
}

// A run that never got to clean up (rollator was killed outright) is
// found later: `rollator step` offers to run its cleanup first, `rollator
// run` warns, and `rollator cleanup` runs it. Each also closes the dead
// run's shell pane.
func TestOrphanedRun(t *testing.T) {
	kill := func(t *testing.T) (*term, string) {
		x := start(t, plan(t, life))
		x.keys("Enter")
		x.waitUI("1 passed")
		pid := x.pid()
		x.signal(syscall.SIGKILL)
		x.gone(pid)
		return x, x.planPath
	}
	t.Run("cleanup", func(t *testing.T) {
		x, p := kill(t)
		old := x.shell
		x.launch("cleanup", p)
		x.waitUIRe(regexp.MustCompile(`✓\s+Cleanup`))
		if st := x.exited(); st != 0 {
			t.Errorf("exit %d", st)
		}
		x.shell = old
		x.noLeftovers()
	})
	t.Run("step offers it", func(t *testing.T) {
		x, p := kill(t)
		old := x.shell
		x.launch("step", p)
		x.waitUI("Run that cleanup now?")
		x.must("send-keys", "-t", x.ui, "y", "Enter")
		x.findShell()
		x.waitUI("enter: run")
		if out, err := x.tmux("display", "-p", "-t", old, "#{pane_id}"); err == nil && strings.TrimSpace(out) == old {
			t.Errorf("the dead run's shell pane %s is still open", old)
		}
		x.keys("Enter")
		x.waitUI("1 passed")
		x.quit(true)
		x.noLeftovers()
	})
	t.Run("run warns", func(t *testing.T) {
		x, p := kill(t)
		x.launch("run", p)
		x.waitUI("rollator cleanup")
		x.exited()
		x.launch("cleanup", p)
		x.waitUIRe(regexp.MustCompile(`✓\s+Cleanup`))
		x.exited()
		x.noLeftovers()
	})
}
