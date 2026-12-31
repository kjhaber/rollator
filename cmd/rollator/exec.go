package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/kjhaber/rollator/internal/plan"
)

const execUsage = `rollator exec: print a step's commands for the current shell.

Usage:
  rollator exec [--step REF]... DEMO.md

Prints the step's command blocks as bash, and runs nothing. Eval them in
the current shell so cd and assignments stick:

  eval "$(rollator exec DEMO.md --step setup)"

--step repeats, in the order given, and may come before or after the file.
REF is a step id, a whole name, or the start of a name: the same as
--include, and the first match wins. expect, assert and if-fails fences
are not printed. The blocks are bash. Bash and zsh can both eval the
output; a block that uses bash-only syntax is the user's call under zsh.
A step with no commands is a manual step, and that is an error.
`

// execCommand prints shell code for the named steps. It never runs them:
// a child process cannot change the caller's directory or variables.
func execCommand(args []string, stdout, stderr io.Writer) int {
	var refs []string
	var path string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-h" || a == "--help":
			fmt.Fprint(stderr, execUsage)
			return 2
		case a == "--step" || a == "-step":
			i++
			if i >= len(args) {
				fmt.Fprintln(stderr, "rollator: --step needs a step id")
				return 2
			}
			refs = append(refs, args[i])
		case strings.HasPrefix(a, "--step="):
			refs = append(refs, strings.TrimPrefix(a, "--step="))
		case strings.HasPrefix(a, "-") && a != "-":
			fmt.Fprintf(stderr, "rollator: unknown flag %s\n", a)
			fmt.Fprint(stderr, execUsage)
			return 2
		default:
			if path != "" {
				fmt.Fprintln(stderr, "rollator: exec takes one demo")
				return 2
			}
			path = a
		}
	}
	if path == "" || len(refs) == 0 {
		fmt.Fprint(stderr, execUsage)
		return 2
	}
	src, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	p, err := plan.Parse(path, src)
	if err != nil {
		fmt.Fprintln(stderr, "rollator:", err)
		return 2
	}
	steps := make([]*plan.Step, 0, len(refs))
	bad := false
	for _, ref := range refs {
		s := p.Find(ref)
		if s == nil {
			fmt.Fprintf(stderr, "rollator: no step matches --step %q (rollator list %s shows the ids)\n", ref, path)
			bad = true
			continue
		}
		steps = append(steps, s)
	}
	if bad {
		return 2
	}
	for _, s := range steps {
		if !s.Automated() {
			fmt.Fprintf(stderr, "rollator: step %q has no commands (manual step)\n", s.ID)
			bad = true
		}
	}
	if bad {
		return 2
	}
	fmt.Fprint(stdout, commandSource(steps))
	return 0
}

// commandSource is the steps' command blocks, in order, with nothing of
// the checks or failure guidance. Each block already ends with a newline
// when the demo had one.
func commandSource(steps []*plan.Step) string {
	var b strings.Builder
	for _, s := range steps {
		for _, blk := range s.Blocks {
			if blk.Code == "" {
				continue
			}
			b.WriteString(blk.Code)
			if !strings.HasSuffix(blk.Code, "\n") {
				b.WriteByte('\n')
			}
		}
	}
	return b.String()
}
