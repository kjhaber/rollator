package main

import (
	"fmt"
	"strings"

	"github.com/kjhaber/rollator/internal/runner"
)

// sessionOutcome is the short result a directory menu shows for a demo
// opened earlier in this process. Pending steps are left out: opening a
// demo and leaving before anything ran is not an outcome. A failure or an
// error makes it FAIL; anything else that ran is OK.
func sessionOutcome(rep *runner.Report) string {
	if rep == nil {
		return ""
	}
	var parts []string
	bad := false
	for _, s := range []runner.Status{runner.Passed, runner.Failed, runner.Errored, runner.Unchecked, runner.Manual, runner.Skipped} {
		n := rep.Summary[s]
		if n == 0 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, s))
		if s == runner.Failed || s == runner.Errored {
			bad = true
		}
	}
	if len(parts) == 0 {
		return ""
	}
	head := "OK"
	if bad {
		head = "FAIL"
	}
	return head + " · " + strings.Join(parts, ", ")
}
