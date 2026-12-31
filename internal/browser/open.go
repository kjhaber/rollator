package browser

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
)

// SystemOpen opens a URL or file the way the desktop does: with
// $ROLLATOR_OPEN if it's set (run as `$ROLLATOR_OPEN TARGET`), else `open`
// on macOS or `xdg-open` elsewhere. It doesn't wait for the browser.
func SystemOpen(target string) error {
	var c *exec.Cmd
	switch {
	case os.Getenv("ROLLATOR_OPEN") != "":
		// The target is an argument, never part of the shell's code.
		c = exec.Command("sh", "-c", `exec $ROLLATOR_OPEN "$1"`, "sh", target)
	case runtime.GOOS == "darwin":
		c = exec.Command("open", target)
	default:
		c = exec.Command("xdg-open", target)
	}
	if c.Args[0] == "sh" {
		// sh starts whatever ROLLATOR_OPEN names; say so when it can't.
		if _, err := exec.LookPath(firstWord(os.Getenv("ROLLATOR_OPEN"))); err != nil {
			return fmt.Errorf("ROLLATOR_OPEN: %w", err)
		}
	}
	if err := c.Start(); err != nil {
		return err
	}
	go c.Wait() // xdg-open and open return quickly; don't leave a zombie
	return nil
}

func firstWord(s string) string {
	for i, r := range s {
		if r == ' ' || r == '\t' {
			return s[:i]
		}
	}
	return s
}
