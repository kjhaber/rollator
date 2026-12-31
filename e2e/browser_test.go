package e2e

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kjhaber/rollator/internal/browser"
)

// A demo with browser: true can call `rollator browser` from its blocks:
// the shell finds this same rollator on PATH, and its bridge. With no tab
// connected, an action fails with what to do.
func TestBrowserActionsFromDemo(t *testing.T) {
	base := t.TempDir()
	tmp, state := filepath.Join(base, "tmp"), filepath.Join(base, "state")
	os.Mkdir(tmp, 0o755)
	demo := filepath.Join(base, "demo.md")
	src := "---\nrollator:\n  browser: true\n---\n# Browser\n\n" +
		"## 1. Same rollator\n\n```sh\ncommand -v rollator\n```\n\n```assert\nstdout == \"" + bin + "\"\n```\n\n" +
		"## 2. No tab yet\n\n```sh\nrollator browser url --timeout 1s\n```\n\n```assert\nexit 1\nstderr contains \"no browser tab is connected\"\n```\n"
	if err := os.WriteFile(demo, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "run", demo)
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "ROLLATOR_STATE_DIR="+state, "ROLLATOR_BROWSER_PORT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rollator run: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "2 passed") {
		t.Errorf("output:\n%s", out)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("TMPDIR not empty: %v", left)
	}
}

// The browser example, run headless against a real Firefox. Headless
// browsers have no userscript manager, so ROLLATOR_OPEN starts Firefox
// at a proxy in front of the demo's server that adds the userscript, after
// a GM_xmlhttpRequest stand-in that reaches the bridge through the proxy.
// Everything else is as for a person: rollator, the bridge, the
// userscript, the browser.
func TestBrowserExampleInFirefox(t *testing.T) {
	if os.Getenv("ROLLATOR_SKIP_BROWSER") != "" {
		t.Skip("ROLLATOR_SKIP_BROWSER is set")
	}
	firefox := ""
	for _, p := range []string{"firefox", "/Applications/Firefox.app/Contents/MacOS/firefox"} {
		if f, err := exec.LookPath(p); err == nil {
			firefox = f
			break
		}
	}
	if firefox == "" {
		t.Skip("needs Firefox")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("needs python3")
	}
	base := t.TempDir()
	tmp, state, ffTmp := filepath.Join(base, "tmp"), filepath.Join(base, "state"), filepath.Join(base, "fftmp")
	for _, d := range []string{tmp, ffTmp} {
		os.Mkdir(d, 0o755)
	}
	bridgePort := freePort(t)
	token, err := browser.Token(state)
	if err != nil {
		t.Fatal(err)
	}

	// The proxy: the userscript, the bridge, and the demo's own server,
	// whose address the opener leaves in a file.
	targetFile := filepath.Join(base, "target")
	bridge, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", bridgePort))
	toBridge := httputil.NewSingleHostReverseProxy(bridge)
	toDemo := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			b, _ := os.ReadFile(targetFile)
			u, _ := url.Parse(strings.TrimSpace(string(b)))
			r.SetURL(&url.URL{Scheme: u.Scheme, Host: u.Host})
		},
		ModifyResponse: func(resp *http.Response) error {
			if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
				return nil
			}
			body, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return err
			}
			body = append(body, gmShim...)
			resp.Body = io.NopCloser(bytes.NewReader(body))
			resp.ContentLength = int64(len(body))
			resp.Header.Set("Content-Length", strconv.Itoa(len(body)))
			return nil
		},
	}
	mux := http.NewServeMux()
	mux.Handle("/__bridge/", http.StripPrefix("/__bridge", toBridge))
	mux.HandleFunc("/rollator.user.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		io.WriteString(w, browser.Userscript(bridgePort, token, browser.DefaultMatches))
	})
	mux.Handle("/", toDemo)
	proxy := httptest.NewServer(mux)
	defer proxy.Close()

	pidFile := filepath.Join(base, "firefox.pid")
	opener := filepath.Join(base, "opener")
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s' \"$1\" > %q\necho $$ > %q\nTMPDIR=%q exec %q --headless --no-remote --profile %q %q >/dev/null 2>&1\n",
		targetFile, pidFile, ffTmp, firefox, filepath.Join(base, "profile"), proxy.URL+"/")
	if err := os.WriteFile(opener, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	os.Mkdir(filepath.Join(base, "profile"), 0o700)
	defer stopPIDFile(t, pidFile)

	cmd := exec.Command(bin, "run", "examples/browser-demo.md")
	cmd.Dir = repoRoot
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "ROLLATOR_STATE_DIR="+state,
		"ROLLATOR_BROWSER_PORT="+strconv.Itoa(bridgePort), "ROLLATOR_OPEN="+opener)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("rollator run: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "5 passed") || !strings.Contains(string(out), "1 manual") {
		t.Errorf("want setup, three steps and cleanup passed, and one manual step:\n%s", out)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("TMPDIR not empty: %v", left)
	}
}

const gmShim = `<script>
window.GM_xmlhttpRequest = function (o) {
  var u = new URL(o.url);
  fetch('/__bridge' + u.pathname, { method: o.method, headers: o.headers, body: o.data })
    .then(function (r) { return r.text().then(function (t) { o.onload({ status: r.status, responseText: t }); }); })
    .catch(function () { if (o.onerror) o.onerror(); });
};
</script>
<script src="/rollator.user.js"></script>
`

func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// stopPIDFile stops the process whose PID the file holds (one this test
// started), and waits for it to go.
func stopPIDFile(t *testing.T, path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return
	}
	syscall.Kill(pid, syscall.SIGTERM)
	for i := 0; i < 100; i++ {
		if syscall.Kill(pid, 0) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	syscall.Kill(pid, syscall.SIGKILL)
	t.Errorf("Firefox (pid %d) didn't stop on SIGTERM", pid)
}

// A browser demo opened from a directory's menu gets its bridge too, in
// the shell pane.
func TestBrowserDemoFromDirectoryMenu(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "web.md"), md("---\nrollator:\n  browser: true\n---\n# Web\n\n## 1. Bridge\n\n~~~sh\necho \"bridge=${ROLLATOR_BROWSER-unset}\"\n~~~\n\n~~~assert\nstdout matches /^bridge=http:\\/\\/127\\.0\\.0\\.1:[0-9]+$/\n~~~\n"))

	x := newTerm(t)
	x.env = []string{"ROLLATOR_BROWSER_PORT=0"}
	x.launch("step", dir)
	x.waitUI("enter: open")
	x.waitUI("Web")
	x.keys("Enter")
	x.findShell()
	x.waitUI("back to demos")
	x.keys("Enter")
	x.waitUI("1 passed")
	x.keys("q")
	x.waitUI("enter: open")
	x.keys("q")
	if st := x.exited(); st != 0 {
		t.Fatalf("exit %d\n%s", st, x.UI())
	}
	x.noLeftovers()
}
