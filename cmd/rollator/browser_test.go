package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kjhaber/rollator/internal/browser"
)

// browserEnv gives the test its own state dir (so its own token) and no
// bridge address from outside.
func browserEnv(t *testing.T) (stateDir string) {
	t.Helper()
	stateDir = t.TempDir()
	t.Setenv("ROLLATOR_STATE_DIR", stateDir)
	t.Setenv(browser.EnvURL, "")
	os.Unsetenv(browser.EnvURL)
	return stateDir
}

func TestBrowserNeedsBridge(t *testing.T) {
	browserEnv(t)
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "url"}, &out, &errOut); code != 2 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errOut.String(), "browser: true") {
		t.Errorf("stderr %q doesn't say how to get a bridge", errOut.String())
	}
}

func TestBrowserUsage(t *testing.T) {
	browserEnv(t)
	t.Setenv(browser.EnvURL, "http://127.0.0.1:1")
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"browser"}, "goto"},
		{[]string{"browser", "fly"}, "unknown browser action"},
		{[]string{"browser", "text"}, "SELECTOR"},
		{[]string{"browser", "type", "#a"}, "SELECTOR TEXT"},
	} {
		var out, errOut bytes.Buffer
		if code := run(c.args, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), c.says) {
			t.Errorf("%q: exit %d, stderr %q", c.args, code, errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "url"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "can't reach the browser bridge") {
		t.Errorf("unreachable bridge: exit %d, stderr %q", code, errOut.String())
	}
}

// fakeTab answers the bridge's next command with r.
func fakeTab(t *testing.T, b *browser.Bridge, token string, r browser.Result) <-chan *browser.Command {
	got := make(chan *browser.Command, 1)
	info := browser.TabInfo{Tab: "t", Load: "l", URL: "http://127.0.0.1:8000/", Version: browser.UserscriptVersion}
	// Connected before the action starts: with no tab, goto would open a
	// browser instead.
	body, _ := json.Marshal(info)
	req, _ := http.NewRequest("POST", b.URL()+"/state", bytes.NewReader(body))
	req.Header.Set(browser.TokenHeader, token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	go func() {
		for i := 0; i < 50; i++ {
			body, _ := json.Marshal(info)
			req, _ := http.NewRequest("POST", b.URL()+"/poll", bytes.NewReader(body))
			req.Header.Set(browser.TokenHeader, token)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				close(got)
				return
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				continue
			}
			var c browser.Command
			json.NewDecoder(resp.Body).Decode(&c)
			resp.Body.Close()
			res := info
			res.ID, res.Result = c.ID, &r
			body, _ = json.Marshal(res)
			req, _ = http.NewRequest("POST", b.URL()+"/result", bytes.NewReader(body))
			req.Header.Set(browser.TokenHeader, token)
			if resp, err := http.DefaultClient.Do(req); err == nil {
				resp.Body.Close()
			}
			got <- &c
			return
		}
		close(got)
	}()
	return got
}

func startBridge(t *testing.T, stateDir string) (*browser.Bridge, string) {
	t.Helper()
	token, err := browser.Token(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := browser.Listen("127.0.0.1:0", token)
	if err != nil {
		t.Fatal(err)
	}
	b.PollWait = 200 * time.Millisecond
	b.Open = func(string) error { return errors.New("tests never open a browser") }
	t.Cleanup(func() { b.Close() })
	t.Setenv(browser.EnvURL, b.URL())
	return b, token
}

func TestBrowserAction(t *testing.T) {
	b, token := startBridge(t, browserEnv(t))
	got := fakeTab(t, b, token, browser.Result{OK: true, Value: "Hello"})
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "text", "--timeout", "3s", "h1"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if out.String() != "Hello\n" {
		t.Errorf("stdout %q", out.String())
	}
	c := <-got
	if c == nil || c.Op != "text" || c.Args[0] != "h1" || c.TimeoutMS != 3000 {
		t.Errorf("the tab got %+v", c)
	}
}

func TestBrowserActionFails(t *testing.T) {
	b, token := startBridge(t, browserEnv(t))
	fakeTab(t, b, token, browser.Result{Error: "no element matches #buy"})
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "click", "#buy"}, &out, &errOut); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if !strings.Contains(errOut.String(), "no element matches #buy") || out.Len() != 0 {
		t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
	}
}

// An action that prints nothing prints nothing: no stray blank line.
func TestBrowserQuietAction(t *testing.T) {
	b, token := startBridge(t, browserEnv(t))
	fakeTab(t, b, token, browser.Result{OK: true})
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "type", "#name", "Ada Lovelace"}, &out, &errOut); code != 0 || out.Len() != 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errOut.String())
	}
}

func TestBrowserUserscript(t *testing.T) {
	stateDir := browserEnv(t)
	t.Setenv("ROLLATOR_BROWSER_PORT", "47555")
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "userscript", "--match", "https://app.test/*"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	token, _ := browser.Token(stateDir)
	s := out.String()
	for _, want := range []string{"// @match        https://app.test/*\n", "http://127.0.0.1:47555", token} {
		if !strings.Contains(s, want) {
			t.Errorf("userscript lacks %q", want)
		}
	}
	if strings.Contains(s, "http://localhost/*") {
		t.Error("--match should replace the default matches")
	}
	out.Reset()
	if code := run([]string{"browser", "userscript"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "// @match        http://localhost/*\n") {
		t.Errorf("default matches: exit %d\n%s", code, out.String())
	}
}

// A demo with browser: true gets a bridge for its run, and its shell the
// bridge's address; other demos get neither.
func TestRunStartsBridgeWhenAsked(t *testing.T) {
	browserEnv(t)
	t.Setenv("ROLLATOR_BROWSER_PORT", "0")
	dir := t.TempDir()
	demo := func(fm, assert string) string {
		p := filepath.Join(dir, strconv.Itoa(len(fm))+".md")
		src := fm + "# T\n\n## 1. Bridge\n\n```sh\necho \"${ROLLATOR_BROWSER-unset}\"\n```\n\n```assert\n" + assert + "\n```\n"
		os.WriteFile(p, []byte(src), 0o644)
		return p
	}
	var out, errOut bytes.Buffer
	with := demo("---\nrollator:\n  browser: true\n---\n", `stdout matches /^http:\/\/127\.0\.0\.1:[0-9]+$/`)
	if code := run([]string{"run", "-C", dir, with}, &out, &errOut); code != 0 {
		t.Errorf("browser demo: exit %d\n%s\n%s", code, out.String(), errOut.String())
	}
	if v, ok := os.LookupEnv(browser.EnvURL); ok {
		t.Errorf("rollator left %s=%s set after the run", browser.EnvURL, v)
	}
	without := demo("", `stdout == "unset"`)
	if code := run([]string{"run", "-C", dir, without}, &out, &errOut); code != 0 {
		t.Errorf("plain demo: exit %d\n%s\n%s", code, out.String(), errOut.String())
	}
}

func TestRunBridgePortInUse(t *testing.T) {
	browserEnv(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	t.Setenv("ROLLATOR_BROWSER_PORT", strconv.Itoa(l.Addr().(*net.TCPAddr).Port))
	p := filepath.Join(t.TempDir(), "d.md")
	os.WriteFile(p, []byte("---\nrollator:\n  browser: true\n---\n# T\n\n## 1. X\n\n```sh\ntrue\n```\n"), 0o644)
	var out, errOut bytes.Buffer
	if code := run([]string{"run", p}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "browser bridge") {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
}

// --timeout reads naturally after the action's arguments too, and --
// lets an argument start with a dash.
func TestBrowserTimeoutAnywhere(t *testing.T) {
	b, token := startBridge(t, browserEnv(t))
	for _, args := range [][]string{
		{"browser", "goto", "http://127.0.0.1:8000/", "--timeout", "4s"},
		{"browser", "goto", "--timeout=4s", "http://127.0.0.1:8000/"},
		{"browser", "eval", "--timeout", "4s", "--", "-1"},
	} {
		got := fakeTab(t, b, token, browser.Result{OK: true})
		var out, errOut bytes.Buffer
		if code := run(args, &out, &errOut); code != 0 {
			t.Fatalf("%q: exit %d, stderr %q", args, code, errOut.String())
		}
		c := <-got
		if c == nil || c.TimeoutMS != 4000 || len(c.Args) != 1 || strings.HasPrefix(c.Args[0], "--") {
			t.Errorf("%q: the tab got %+v", args, c)
		}
	}
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "url", "--timeout", "soon"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "duration") {
		t.Errorf("bad timeout: exit %d, stderr %q", code, errOut.String())
	}
}

const greeterPages = `{
  "id": "GreeterApp",
  "name": "Greeter application",
  "location": { "local": "http://127.0.0.1:$GREETER_PORT/" },
  "pages": {
    "GreeterPage": {
      "match": { "title": "Greeter" },
      "elements": {
        "Greet": { "type": "button", "selector": "#greet", "description": "Greet button" },
        "Output": { "jsLocator": "document.getElementById('out')", "description": "Output message" }
      }
    }
  }
}`

func writeGreeterPages(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "greeter.pages.json")
	if err := os.WriteFile(p, []byte(greeterPages), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// With page files in ROLLATOR_PAGES, an action names an element and the
// tab gets its locator, its description and the page to check.
func TestBrowserActionByName(t *testing.T) {
	b, token := startBridge(t, browserEnv(t))
	t.Setenv(browser.EnvPages, writeGreeterPages(t))
	got := fakeTab(t, b, token, browser.Result{OK: true})
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "click", "GreeterPage.Greet"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	c := <-got
	if c == nil || c.Args[0] != "#greet" || c.Target == nil || c.Target.CSS != "#greet" || c.Target.Desc != "Greet button" || c.Target.Page == nil || c.Target.Page.Title != "Greeter" {
		t.Errorf("the tab got %+v (target %+v)", c, c.Target)
	}

	t.Setenv("GREETER_PORT", "8123")
	got = fakeTab(t, b, token, browser.Result{OK: true})
	if code := run([]string{"browser", "goto", "GreeterApp"}, &out, &errOut); code != 0 {
		t.Fatalf("goto GreeterApp: exit %d, stderr %q", code, errOut.String())
	}
	if c := <-got; c == nil || c.Args[0] != "http://127.0.0.1:8123/" || c.Target != nil {
		t.Errorf("goto GreeterApp: the tab got %+v", c)
	}
}

// A name the page files don't know is a usage error, before anything
// reaches the browser; so is a page file that doesn't load.
func TestBrowserBadName(t *testing.T) {
	browserEnv(t)
	t.Setenv(browser.EnvURL, "http://127.0.0.1:1") // never reached
	t.Setenv(browser.EnvPages, writeGreeterPages(t))
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "click", "GreeterPage.Gret"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "GreeterPage has no element Gret") {
		t.Errorf("unknown element: exit %d, stderr %q", code, errOut.String())
	}
	bad := filepath.Join(t.TempDir(), "bad.pages.json")
	os.WriteFile(bad, []byte(`{"id": "X", "pages": {"P": {"elements": {"E": {}}}}}`), 0o644)
	t.Setenv(browser.EnvPages, bad)
	errOut.Reset()
	if code := run([]string{"browser", "click", "#greet"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "bad.pages.json") {
		t.Errorf("bad page file: exit %d, stderr %q", code, errOut.String())
	}
}

// rollator browser pages lists what the page files name, from the files
// given or from ROLLATOR_PAGES, and needs no bridge.
func TestBrowserPages(t *testing.T) {
	browserEnv(t)
	p := writeGreeterPages(t)
	var out, errOut bytes.Buffer
	if code := run([]string{"browser", "pages", p}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	for _, want := range []string{"GreeterApp", "Greeter application", "local", "$GREETER_PORT", "GreeterPage", `title "Greeter"`, "GreeterPage.Greet", "Greet button", "#greet", "GreeterPage.Output", "document.getElementById('out')"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("pages output lacks %q:\n%s", want, out.String())
		}
	}
	t.Setenv(browser.EnvPages, p)
	out.Reset()
	if code := run([]string{"browser", "pages"}, &out, &errOut); code != 0 || !strings.Contains(out.String(), "GreeterPage.Greet") {
		t.Errorf("from %s: exit %d, stdout %q", browser.EnvPages, code, out.String())
	}
	os.Unsetenv(browser.EnvPages)
	errOut.Reset()
	if code := run([]string{"browser", "pages"}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "pages:") {
		t.Errorf("no files: exit %d, stderr %q", code, errOut.String())
	}
}

// pages: in the frontmatter, relative to the demo, reaches the demo's
// shell as absolute paths in ROLLATOR_PAGES; a page file that doesn't
// load stops the run before anything runs.
func TestRunPassesPageFiles(t *testing.T) {
	browserEnv(t)
	t.Setenv("ROLLATOR_BROWSER_PORT", "0")
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "greeter.pages.json"), []byte(greeterPages), 0o644)
	p := filepath.Join(dir, "d.md")
	os.WriteFile(p, []byte("---\nrollator:\n  browser: true\n  pages: [greeter.pages.json]\n---\n# T\n\n## 1. Pages\n\n```sh\necho \"$ROLLATOR_PAGES\"\n```\n\n```assert\nstdout == \""+filepath.Join(dir, "greeter.pages.json")+"\"\n```\n"), 0o644)
	var out, errOut bytes.Buffer
	if code := run([]string{"run", "-C", t.TempDir(), p}, &out, &errOut); code != 0 {
		t.Errorf("exit %d\n%s\n%s", code, out.String(), errOut.String())
	}
	if v, ok := os.LookupEnv(browser.EnvPages); ok {
		t.Errorf("rollator left %s=%s set after the run", browser.EnvPages, v)
	}

	os.WriteFile(filepath.Join(dir, "greeter.pages.json"), []byte(`{"id": "Greeter.App"}`), 0o644)
	out.Reset()
	errOut.Reset()
	if code := run([]string{"run", p}, &out, &errOut); code != 2 || !strings.Contains(errOut.String(), "greeter.pages.json") || strings.Contains(out.String(), "Pages") {
		t.Errorf("bad page file: exit %d\nstdout %q\nstderr %q", code, out.String(), errOut.String())
	}
}
