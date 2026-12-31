package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testToken = "test-token-0123456789"

func newBridge(t *testing.T) *Bridge {
	t.Helper()
	b, err := Listen("127.0.0.1:0", testToken)
	if err != nil {
		t.Fatal(err)
	}
	b.PollWait = 200 * time.Millisecond
	b.Open = func(string) error { return errors.New("no browser in tests") }
	t.Cleanup(func() { b.Close() })
	return b
}

// fakeTab stands in for the userscript in one tab.
type fakeTab struct {
	t    *testing.T
	b    *Bridge
	info TabInfo
	got  chan *Command // what background polls received, for next
}

func newTab(t *testing.T, b *Bridge, id, url string) *fakeTab {
	return &fakeTab{t: t, b: b, got: make(chan *Command, 4), info: TabInfo{Tab: id, Load: "load-1", URL: url, Title: "Page", Visible: true}}
}

func post(t *testing.T, url, token string, body any) (*http.Response, []byte) {
	t.Helper()
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	buf.ReadFrom(resp.Body)
	return resp, buf.Bytes()
}

// poll asks for the next command; nil when the poll came back empty.
func (f *fakeTab) poll() *Command {
	f.t.Helper()
	resp, body := post(f.t, f.b.URL()+"/poll", testToken, f.info)
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusOK:
		var c Command
		if err := json.Unmarshal(body, &c); err != nil {
			f.t.Fatalf("poll: %v: %s", err, body)
		}
		return &c
	}
	f.t.Fatalf("poll: %s: %s", resp.Status, body)
	return nil
}

// goPoll polls in the background, as a tab coming back to a new page
// does. A command it receives is kept for next, as the userscript would
// run it.
func (f *fakeTab) goPoll() {
	info := f.info
	// The test may end with this poll still waiting: let it finish before
	// the bridge closes (cleanups run last first), or it fails a test
	// that is over.
	done := make(chan struct{})
	f.t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		g := *f
		g.info = info
		if c := g.poll(); c != nil {
			f.got <- c
		}
	}()
}

// next polls until a command comes.
func (f *fakeTab) next() *Command {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case c := <-f.got:
			return c
		default:
		}
		if c := f.poll(); c != nil {
			return c
		}
	}
	f.t.Fatal("no command came")
	return nil
}

func (f *fakeTab) answer(c *Command, r Result) {
	f.t.Helper()
	info := f.info
	info.ID, info.Result = c.ID, &r
	if resp, body := post(f.t, f.b.URL()+"/result", testToken, info); resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("result: %s: %s", resp.Status, body)
	}
}

func (f *fakeTab) state() {
	f.t.Helper()
	if resp, body := post(f.t, f.b.URL()+"/state", testToken, f.info); resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("state: %s: %s", resp.Status, body)
	}
}

// do runs req through the bridge in the background.
func do(b *Bridge, req Request) <-chan Result {
	ch := make(chan Result, 1)
	go func() { ch <- b.Do(context.Background(), req) }()
	return ch
}

func await(t *testing.T, ch <-chan Result) Result {
	t.Helper()
	select {
	case r := <-ch:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("the action never finished")
	}
	return Result{}
}

func TestActionRoundTrip(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll() // the tab connects
	ch := do(b, Request{Op: "text", Args: []string{"h1"}, TimeoutMS: 5000})
	c := tab.next()
	if c.Op != "text" || len(c.Args) != 1 || c.Args[0] != "h1" || c.TimeoutMS != 5000 {
		t.Fatalf("tab got %+v", c)
	}
	tab.answer(c, Result{OK: true, Value: "Hello"})
	if r := await(t, ch); !r.OK || r.Value != "Hello" {
		t.Fatalf("result %+v", r)
	}
}

func TestActionFailureComesBack(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()
	ch := do(b, Request{Op: "click", Args: []string{"#nope"}, TimeoutMS: 5000})
	tab.answer(tab.next(), Result{Error: "no element matches #nope"})
	if r := await(t, ch); r.OK || r.Error != "no element matches #nope" {
		t.Fatalf("result %+v", r)
	}
}

func TestTokenRequired(t *testing.T) {
	b := newBridge(t)
	info := TabInfo{Tab: "t1", Load: "l"}
	for _, path := range []string{"/poll", "/result", "/state", "/do"} {
		for _, tok := range []string{"", "wrong"} {
			resp, _ := post(t, b.URL()+path, tok, info)
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s with token %q: %s, want 403", path, tok, resp.Status)
			}
		}
	}
	// No CORS: a web page can't read the bridge's answers.
	resp, _ := post(t, b.URL()+"/poll", "", info)
	if v := resp.Header.Get("Access-Control-Allow-Origin"); v != "" {
		t.Errorf("Access-Control-Allow-Origin = %q", v)
	}
}

func TestNoTabConnected(t *testing.T) {
	b := newBridge(t)
	start := time.Now()
	r := b.Do(context.Background(), Request{Op: "title", TimeoutMS: 300})
	if r.OK || !strings.Contains(r.Error, "no browser tab is connected") || !strings.Contains(r.Error, "rollator browser userscript") {
		t.Fatalf("result %+v", r)
	}
	if d := time.Since(start); d < 250*time.Millisecond || d > 3*time.Second {
		t.Errorf("gave up after %s, want about the timeout", d)
	}
}

// goto with no tab opens the URL in the default browser; the tab that
// then connects is the one it drives.
func TestGotoWithoutTabOpensBrowser(t *testing.T) {
	b := newBridge(t)
	var mu sync.Mutex
	var opened []string
	b.Open = func(u string) error { mu.Lock(); opened = append(opened, u); mu.Unlock(); return nil }
	ch := do(b, Request{Op: "goto", Args: []string{"http://127.0.0.1:8000/app"}, TimeoutMS: 5000})
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		n := len(opened)
		mu.Unlock()
		if n > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	if len(opened) != 1 || opened[0] != "http://127.0.0.1:8000/app" {
		t.Fatalf("opened %q", opened)
	}
	mu.Unlock()
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/app")
	tab.goPoll()
	if r := await(t, ch); !r.OK || r.Value != "http://127.0.0.1:8000/app" {
		t.Fatalf("result %+v", r)
	}
	// The next action goes to that tab.
	ch = do(b, Request{Op: "url", TimeoutMS: 5000})
	c := tab.next()
	tab.answer(c, Result{OK: true, Value: tab.info.URL})
	if r := await(t, ch); !r.OK {
		t.Fatalf("result %+v", r)
	}
}

func TestGotoOpenFails(t *testing.T) {
	b := newBridge(t)
	r := b.Do(context.Background(), Request{Op: "goto", Args: []string{"http://x/"}, TimeoutMS: 2000})
	if r.OK || !strings.Contains(r.Error, "no browser in tests") {
		t.Fatalf("result %+v", r)
	}
}

// A goto that leaves the page finishes when the same tab is back, on a
// new page load.
func TestGotoWaitsForNewPage(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()
	ch := do(b, Request{Op: "goto", Args: []string{"/next"}, TimeoutMS: 5000})
	c := tab.next()
	tab.answer(c, Result{OK: true, Navigating: true, Value: "http://127.0.0.1:8000/next"})
	select {
	case r := <-ch:
		t.Fatalf("finished before the page loaded: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	tab.info.Load, tab.info.URL = "load-2", "http://127.0.0.1:8000/next"
	tab.goPoll()
	if r := await(t, ch); !r.OK || r.Value != "http://127.0.0.1:8000/next" {
		t.Fatalf("result %+v", r)
	}
}

// A goto to another origin comes back as a new tab id (the page's storage
// is per origin): that tab takes over.
func TestGotoAnotherOriginAdoptsNewTab(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()
	ch := do(b, Request{Op: "goto", Args: []string{"http://localhost:9000/"}, TimeoutMS: 5000})
	tab.answer(tab.next(), Result{OK: true, Navigating: true})
	other := newTab(t, b, "t2", "http://localhost:9000/")
	other.goPoll()
	if r := await(t, ch); !r.OK || r.Value != "http://localhost:9000/" {
		t.Fatalf("result %+v", r)
	}
	ch = do(b, Request{Op: "title", TimeoutMS: 5000})
	other.answer(other.next(), Result{OK: true, Value: "Other"})
	if r := await(t, ch); r.Value != "Other" {
		t.Fatalf("result %+v", r)
	}
}

func TestGotoNeverComesBack(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()
	ch := do(b, Request{Op: "goto", Args: []string{"https://example.org/"}, TimeoutMS: 500})
	tab.answer(tab.next(), Result{OK: true, Navigating: true})
	r := await(t, ch)
	if r.OK || !strings.Contains(r.Error, "@match") || !strings.Contains(r.Error, "https://example.org/") {
		t.Fatalf("result %+v", r)
	}
}

// A click that leaves the page is done; anything else the page didn't
// answer before it went is an error.
func TestNavigatedAwayWhileRunning(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()

	ch := do(b, Request{Op: "click", Args: []string{"a"}, TimeoutMS: 5000})
	tab.next() // never answered: the page went
	tab.info.Load = "load-2"
	tab.goPoll()
	if r := await(t, ch); !r.OK {
		t.Fatalf("click: %+v", r)
	}

	ch = do(b, Request{Op: "text", Args: []string{"h1"}, TimeoutMS: 5000})
	tab.next()
	tab.info.Load = "load-3"
	tab.goPoll()
	if r := await(t, ch); r.OK || !strings.Contains(r.Error, "navigated away") {
		t.Fatalf("text: %+v", r)
	}
}

// Actions go to the tab last focused, and stay with it.
func TestTabChoice(t *testing.T) {
	b := newBridge(t)
	a := newTab(t, b, "a", "http://127.0.0.1:8000/a")
	c := newTab(t, b, "c", "http://127.0.0.1:8000/c")
	a.poll()
	c.info.Focused = true
	c.state()
	ch := do(b, Request{Op: "url", TimeoutMS: 5000})
	a.goPoll() // a polls too, but isn't the one
	cmd := c.next()
	c.answer(cmd, Result{OK: true, Value: c.info.URL})
	if r := await(t, ch); r.Value != c.info.URL {
		t.Fatalf("result %+v", r)
	}
	// Focus moves to a, but c is still the demo's tab while it's connected.
	c.info.Focused = false
	c.state()
	a.info.Focused = true
	a.state()
	ch = do(b, Request{Op: "url", TimeoutMS: 5000})
	cmd = c.next()
	c.answer(cmd, Result{OK: true, Value: c.info.URL})
	if r := await(t, ch); r.Value != c.info.URL {
		t.Fatalf("result %+v", r)
	}
}

// An action given up on before a tab took it is never delivered.
func TestCancelledActionIsDropped(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	ctx, cancel := context.WithCancel(context.Background())
	tab.state() // connected, but not polling
	done := make(chan Result, 1)
	go func() { done <- b.Do(ctx, Request{Op: "click", Args: []string{"#buy"}, TimeoutMS: 5000}) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	if r := await(t, done); r.OK {
		t.Fatalf("result %+v", r)
	}
	if c := tab.poll(); c != nil {
		t.Fatalf("tab got a cancelled action: %+v", c)
	}
}

// The HTTP client side: Do over /do.
func TestClient(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll()
	go func() {
		c := tab.next()
		tab.answer(c, Result{OK: true, Value: "3"})
	}()
	r, err := Do(context.Background(), b.URL(), testToken, Request{Op: "count", Args: []string{"li"}, TimeoutMS: 5000})
	if err != nil || !r.OK || r.Value != "3" {
		t.Fatalf("Do = %+v, %v", r, err)
	}
	if _, err := Do(context.Background(), b.URL(), "wrong", Request{Op: "url", TimeoutMS: 100}); !errors.Is(err, ErrToken) {
		t.Errorf("wrong token: err = %v", err)
	}
	r, err = Do(context.Background(), b.URL(), testToken, Request{Op: "fly", TimeoutMS: 100})
	if err != nil || r.OK || !strings.Contains(r.Error, "unknown browser action") {
		t.Errorf("unknown op: %+v, %v", r, err)
	}
	b.Close()
	if _, err := Do(context.Background(), b.URL(), testToken, Request{Op: "url", TimeoutMS: 100}); err == nil || errors.Is(err, ErrToken) {
		t.Errorf("closed bridge: err = %v", err)
	}
}

func TestToken(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	a, err := Token(dir)
	if err != nil || len(a) < 32 {
		t.Fatalf("Token = %q, %v", a, err)
	}
	b, err := Token(dir)
	if err != nil || b != a {
		t.Fatalf("second Token = %q, %v; want the same", b, err)
	}
	fi, err := os.Stat(filepath.Join(dir, "browser-token"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("token file: %v, %v", fi, err)
	}
}

func TestUserscript(t *testing.T) {
	s := Userscript(47391, "tok123", []string{"http://localhost/*", "https://app.test/*"})
	for _, want := range []string{
		"// ==UserScript==",
		"// @match        http://localhost/*\n",
		"// @match        https://app.test/*\n",
		"// @connect      127.0.0.1\n",
		"// @grant        GM_xmlhttpRequest\n",
		"// @grant        unsafeWindow\n",
		"// @noframes",
		"http://127.0.0.1:47391",
		"'tok123'",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("userscript lacks %q", want)
		}
	}
}

func TestCheckArgs(t *testing.T) {
	if err := CheckArgs("type", []string{"#name", "Ada"}); err != nil {
		t.Error(err)
	}
	if err := CheckArgs("type", []string{"#name"}); err == nil || !strings.Contains(err.Error(), "SELECTOR TEXT") {
		t.Errorf("type with one arg: %v", err)
	}
	if err := CheckArgs("fly", nil); err == nil || !strings.Contains(err.Error(), "goto") {
		t.Errorf("fly: %v", err)
	}
}

// A named element reaches the tab with its locator, description and page
// check, for the userscript to use.
func TestTargetReachesTab(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.info.Version = UserscriptVersion
	tab.poll()
	tg := &Target{Ref: "P.E", Desc: "The E", JS: "document.body", Page: &PageCheck{Ref: "P", Title: "Page"}}
	ch := do(b, Request{Op: "text", Args: []string{"P.E"}, Target: tg, TimeoutMS: 5000})
	c := tab.next()
	if c.Target == nil || c.Target.JS != "document.body" || c.Target.Page == nil || c.Target.Page.Title != "Page" {
		t.Fatalf("tab got %+v (target %+v)", c, c.Target)
	}
	tab.answer(c, Result{OK: true, Value: "x"})
	if r := await(t, ch); !r.OK {
		t.Fatalf("result %+v", r)
	}
}

// A tab whose userscript predates named elements would ignore the page
// check and the jsLocator, so it isn't given one: the person is told to
// reinstall the userscript.
func TestTargetNeedsNewUserscript(t *testing.T) {
	b := newBridge(t)
	tab := newTab(t, b, "t1", "http://127.0.0.1:8000/")
	tab.poll() // no version: an older userscript
	ch := do(b, Request{Op: "click", Args: []string{"#e"}, Target: &Target{Ref: "P.E", CSS: "#e"}, TimeoutMS: 2000})
	r := await(t, ch)
	if r.OK || !strings.Contains(r.Error, "rollator browser userscript") {
		t.Fatalf("result %+v", r)
	}
	// Plain selectors still work with it.
	ch = do(b, Request{Op: "click", Args: []string{"#e"}, TimeoutMS: 5000})
	tab.answer(tab.next(), Result{OK: true})
	if r := await(t, ch); !r.OK {
		t.Fatalf("plain click: %+v", r)
	}
}

func TestUserscriptSaysItsVersion(t *testing.T) {
	s := Userscript(47391, "tok", DefaultMatches)
	if !strings.Contains(s, fmt.Sprintf("// @version      %d\n", UserscriptVersion)) || !strings.Contains(s, fmt.Sprintf("var VERSION = %d;", UserscriptVersion)) {
		t.Errorf("userscript doesn't say version %d", UserscriptVersion)
	}
}
