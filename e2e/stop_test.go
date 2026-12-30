package e2e

import (
	"regexp"
	"testing"
)

// stubborn has a command that ignores Ctrl-C and one with a short timeout.
// Its processes mention $W, so noLeftovers sees any that survive.
var stubborn = md(`# Stubborn

## Setup

~~~sh
export W=$(mktemp -d "${TMPDIR:-/tmp}/stubborn.XXXXXX")
~~~

## 1. Ignores ctrl-c

~~~sh
touch "$W/stuck"; (trap '' INT; exec tail -f "$W/stuck")
~~~

## 2. Waits

~~~sh {timeout=10s}
touch "$W/wait"; tail -f "$W/wait"
~~~

## 3. After

~~~sh
echo after
~~~

~~~expect
after
~~~

## Cleanup

~~~sh
rm -rf "$W"
~~~
`)

// Ctrl-C doesn't stop the command: the stepper says what's still running,
// K kills it, and the shell pane is free again.
func TestStuckCommandAndK(t *testing.T) {
	x := start(t, plan(t, stubborn))
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("Down")
	x.waitSelected("1. Ignores ctrl-c")
	x.keys("Enter")
	x.waitShellRe(regexp.MustCompile(`(?m)^\$ touch "\$W/stuck"`))
	x.waitUI("running")
	x.keys("C-c")
	x.waitUIRe(regexp.MustCompile(`still running · K: kill -9 \d+`))
	x.keys("K")
	x.waitUIRe(regexp.MustCompile(`sent kill -9 to \d+`))
	x.keys("Down", "Down")
	x.waitSelected("3. After")
	x.keys("Enter")
	x.waitUIRe(regexp.MustCompile(`✓\s+3\. After`))
	x.quit(true)
	x.noLeftovers()
}

// The stepper counts down to a block's timeout, then leaves it running
// past it; the person stops it, and the step fails for the timeout.
func TestTimeoutCountdown(t *testing.T) {
	x := start(t, plan(t, stubborn))
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("Down", "Down")
	x.waitSelected("2. Waits")
	x.keys("Enter")
	x.waitUIRe(regexp.MustCompile(`times out in [1-5]s`))
	x.waitUI("past its 10s timeout")
	x.keys("C-c")
	x.waitUIRe(regexp.MustCompile(`✗\s+2\. Waits`))
	x.waitUI("past its 10s timeout, and was interrupted")
	x.quit(true)
	x.noLeftovers()
}
