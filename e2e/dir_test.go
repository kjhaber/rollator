package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A directory of demos opens a menu. Enter starts one demo in its own
// shell; leaving it offers cleanup and returns to the menu, which shows
// the outcome. The next demo does not see the first demo's variables.
func TestDirectoryMenu(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(t.TempDir(), "alpha-cleaned")
	writeFile(t, filepath.Join(dir, "alpha.md"), md(fmt.Sprintf(`# Alpha

## Setup

~~~sh
export FROM=alpha
~~~

## 1. Show

~~~sh
echo "$FROM"
~~~

~~~expect
alpha
~~~

## Cleanup

~~~sh
touch %q
~~~
`, marker)))
	writeFile(t, filepath.Join(dir, "beta.md"), md(`# Beta

## 1. Fresh

~~~sh
echo "from=${FROM-empty}"
~~~

~~~expect
from=empty
~~~
`))
	writeFile(t, filepath.Join(dir, "bad.md"), "# Bad\n\n## 1. Nope\n\n```assert\nexit 0\n```\n")
	writeFile(t, filepath.Join(dir, "notes.txt"), "# Notes\n")
	writeFile(t, filepath.Join(dir, ".hidden.md"), md("# Hidden\n\n## 1. H\n\n~~~sh\ntrue\n~~~\n"))
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "nested", "nested.md"), md("# Nested\n\n## 1. N\n\n~~~sh\ntrue\n~~~\n"))

	x := newTerm(t)
	x.launch("step", dir)
	x.waitUI("enter: open")
	s := x.UI()
	for _, text := range []string{"alpha.md", "Alpha", "3 steps", "beta.md", "Beta", "1 step", "bad.md", "assert block has no command block before it"} {
		if !strings.Contains(s, text) {
			t.Errorf("menu missing %q:\n%s", text, s)
		}
	}
	if strings.Contains(s, "Nested") || strings.Contains(s, "Hidden") {
		t.Fatalf("menu listed a file outside the directory:\n%s", s)
	}

	x.keys("Down", "Enter") // bad.md
	x.waitUI("not a demo")

	x.keys("Up", "Enter") // alpha.md
	x.waitUI("back to demos")
	x.findShell()
	x.keys("a")
	x.waitUI("2 passed")
	x.keys("q")
	x.waitUI("leaving this demo")
	x.keys("y")
	x.waitUI("enter: open")
	if _, err := os.Stat(marker); err != nil {
		t.Fatal("cleanup did not run before the menu returned")
	}
	if !strings.Contains(x.UI(), "OK · ") {
		t.Fatalf("menu has no outcome:\n%s", x.UI())
	}
	old := x.shell
	x.waitFor("alpha's shell to close", func() bool {
		out, err := x.tmux("display", "-p", "-t", old, "#{pane_id}")
		return err != nil || strings.TrimSpace(out) != old
	})

	x.keys("Down", "Down", "Enter") // beta.md
	x.waitUI("back to demos")
	x.findShell()
	x.keys("Enter")
	x.waitUI("1 passed") // the step has finished; q during the run would scroll
	if !strings.Contains(x.UI(), "from=empty") || strings.Contains(x.UI(), "from=alpha") {
		t.Fatalf("beta saw alpha's shell:\n%s", x.UI())
	}
	x.keys("q")
	x.waitUI("enter: open")
	x.keys("q")
	if st := x.exited(); st != 0 {
		t.Fatalf("exit %d\n%s", st, x.UI())
	}
	x.noLeftovers()
}

// Leaving a demo from the menu runs its cleanup, including processes it
// started, and then the menu is back. Quitting the menu leaves nothing.
func TestDirectoryLeaveRunsCleanup(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "life.md"), life)
	writeFile(t, filepath.Join(dir, "other.md"), md("# Other\n\n## 1. Hi\n\n~~~sh\ntrue\n~~~\n"))

	x := newTerm(t)
	x.launch("step", dir)
	x.waitUI("enter: open")
	x.waitUI("Life")
	x.keys("Enter")
	x.findShell()
	x.waitUI("back to demos")
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("q")
	x.waitUI("leaving this demo")
	x.keys("y")
	x.waitUI("enter: open")
	x.waitUI("Other")
	x.keys("q")
	if st := x.exited(); st != 0 {
		t.Fatalf("exit %d\n%s", st, x.UI())
	}
	x.noLeftovers()
}

// Declining cleanup keeps a run record for that demo file, not for the
// directory. After the menu exits, `rollator cleanup` on the file finishes it.
func TestDirectoryLeaveKeepsThatDemosRecord(t *testing.T) {
	dir := t.TempDir()
	lifePath := filepath.Join(dir, "life.md")
	writeFile(t, lifePath, life)
	writeFile(t, filepath.Join(dir, "other.md"), md("# Other\n\n## 1. Hi\n\n~~~sh\ntrue\n~~~\n"))
	lifePath, _ = filepath.Abs(lifePath)

	x := newTerm(t)
	x.launch("step", dir)
	x.waitUI("enter: open")
	x.keys("Enter")
	x.findShell()
	x.waitUI("back to demos")
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("q")
	x.waitUI("leaving this demo")
	x.keys("n")
	x.waitUI("enter: open")

	entries, err := os.ReadDir(filepath.Join(x.state, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	matches := 0
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(x.state, "runs", e.Name(), "run.json"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), lifePath) {
			matches++
		}
		if strings.Contains(string(b), "other.md") {
			t.Fatalf("record names the other demo:\n%s", b)
		}
	}
	if matches != 1 {
		t.Fatalf("run records for life.md = %d, among %d", matches, len(entries))
	}

	x.keys("q")
	if st := x.exited(); st != 0 {
		t.Fatalf("exit %d", st)
	}
	x.launch("cleanup", lifePath)
	x.waitUIRe(regexp.MustCompile(`✓\s+Cleanup`))
	if st := x.exited(); st != 0 {
		t.Errorf("cleanup exit %d\n%s", st, x.UI())
	}
	x.noLeftovers()
}

func writeFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
}
