package e2e

import (
	"strings"
	"testing"
)

// Two terminals: one keeps a command in the foreground, the other works
// against it. Quitting closes every pane and leaves nothing running.
func TestNamedSessions(t *testing.T) {
	p := plan(t, md(`# Sessions

## Setup

~~~sh
export W=$(mktemp -d "${TMPDIR:-/tmp}/sess.XXXXXX")
echo "$W" > "${TMPDIR}/rollator-sess-w"
printf 'from-default\n' > "$W/marker"
touch "$W/log"
~~~

## Two terminals

~~~sh {session=server}
W=$(cat "${TMPDIR}/rollator-sess-w")
printf 'sees [%s]\n' "${marker-unset}"
~~~

~~~expect
sees [unset]
~~~

~~~sh {session=server background=true}
W=$(cat "${TMPDIR}/rollator-sess-w")
tail -f "$W/log" &
echo $! > "$W/pid"
wait
~~~

~~~sh
W=$(cat "${TMPDIR}/rollator-sess-w")
until [ -s "$W/pid" ]; do sleep 0.05; done
echo ping >> "$W/log"
printf 'default %s\n' "$(cat "$W/marker")"
~~~

~~~expect
default from-default
~~~

## Cleanup

~~~sh
W="${W:-$(cat "${TMPDIR}/rollator-sess-w" 2>/dev/null)}"
if [ -n "${W-}" ] && [ -f "$W/pid" ]; then kill "$(cat "$W/pid")" 2>/dev/null || true; fi
rm -rf "$W" "${TMPDIR}/rollator-sess-w"
~~~
`))

	t.Run("run", func(t *testing.T) {
		x := newTerm(t)
		x.launch("run", p)
		x.waitShellless("passed")
		if st := x.exited(); st != 0 {
			t.Fatalf("exit %d\n%s", st, x.UI())
		}
		x.noLeftovers()
	})

	t.Run("step", func(t *testing.T) {
		x := start(t, p)
		x.keys("n")
		x.waitSelected("Two terminals")
		x.keys("Enter")
		x.waitUI("2 passed")

		var server string
		out := x.must("list-panes", "-t", x.ui, "-F", "#{pane_id}\t#{pane_title}")
		for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
			id, title, _ := strings.Cut(line, "\t")
			if title == "server" {
				server = id
			}
		}
		if server == "" {
			t.Fatalf("no pane titled server:\n%s", out)
		}
		x.waitFor("ping in the server pane", func() bool {
			return strings.Contains(x.capture(server, true), "ping")
		})
		screen := x.capture(server, true)
		if strings.Contains(screen, "from-default") {
			t.Errorf("the server pane shows the default session's variable:\n%s", screen)
		}
		for _, line := range strings.Split(screen, "\n") {
			if strings.Contains(line, "bash: ") {
				t.Errorf("bash complained in the server pane: %q", line)
			}
		}

		x.keys("Tab")
		x.waitFor("server pane focused", func() bool {
			out, err := x.tmux("display", "-p", "-t", server, "#{pane_active}")
			return err == nil && strings.TrimSpace(out) == "1"
		})

		x.quit(true)
		x.noLeftovers()
	})
}
