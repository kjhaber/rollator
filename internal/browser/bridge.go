package browser

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"
)

// Bridge is the HTTP server between `rollator browser` and the userscript.
//
// Tabs long-poll /poll for their next command, post what it did to
// /result, and report focus changes to /state. `rollator browser` posts
// actions to /do. Every request needs the token: pages can't read the
// bridge's answers (it sends no CORS headers), and without the token they
// can't send it actions either.
//
// One action runs at a time, in the demo's tab: the one the last action
// ran in while it's still connected, else the one focused last.
type Bridge struct {
	// Open shows a URL in the person's browser, for goto when no tab is
	// connected. Listen sets it to SystemOpen.
	Open func(url string) error
	// PollWait is how long a tab's poll is held open when there's nothing
	// for it to do.
	PollWait time.Duration

	token string
	ln    net.Listener
	srv   *http.Server
	one   chan struct{} // held by the action running

	mu      sync.Mutex
	tabs    map[string]*tab
	cur     string        // the demo's tab
	changed chan struct{} // closed and replaced whenever tabs change
	nextID  int64
	closed  bool
}

type tab struct {
	id, load, url string
	version       int // the userscript's UserscriptVersion; 0 before named elements
	focusedAt     time.Time
	seen          time.Time
	polling       int
	queued        *action // waiting for the tab's next poll
	inflight      *action // delivered, not yet answered
}

type action struct {
	cmd        Command
	done       chan Result // buffered: finish never blocks
	load       string      // the page load it was delivered to
	navigating bool        // the tab said it's leaving the page
	finished   bool
}

// alive is how long a tab counts as connected after its last request,
// between polls and while it runs an action.
const alive = 3 * time.Second

// Listen starts a bridge on addr (host:port; port 0 picks one), accepting
// requests that carry token.
func Listen(addr, token string) (*Bridge, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	b := &Bridge{
		Open:     SystemOpen,
		PollWait: 20 * time.Second,
		token:    token,
		ln:       ln,
		one:      make(chan struct{}, 1),
		tabs:     map[string]*tab{},
		changed:  make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /poll", b.auth(b.poll))
	mux.HandleFunc("POST /result", b.auth(b.result))
	mux.HandleFunc("POST /state", b.auth(b.state))
	mux.HandleFunc("POST /do", b.auth(b.do))
	b.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go b.srv.Serve(ln)
	return b, nil
}

// Port is the port the bridge listens on.
func (b *Bridge) Port() int { return b.ln.Addr().(*net.TCPAddr).Port }

// URL is the bridge's base address, http://127.0.0.1:PORT.
func (b *Bridge) URL() string { return fmt.Sprintf("http://127.0.0.1:%d", b.Port()) }

// Close stops the bridge. Actions still waiting fail.
func (b *Bridge) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	for _, t := range b.tabs {
		for _, a := range []*action{t.queued, t.inflight} {
			if a != nil {
				b.finish(a, Result{Error: "the browser bridge stopped"})
			}
		}
	}
	b.notify()
	b.mu.Unlock()
	return b.srv.Close()
}

func (b *Bridge) auth(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get(TokenHeader)), []byte(b.token)) != 1 {
			http.Error(w, "wrong or missing token", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// notify wakes everyone waiting on a change. Call with mu held.
func (b *Bridge) notify() {
	close(b.changed)
	b.changed = make(chan struct{})
}

// finish completes an action once. Call with mu held.
func (b *Bridge) finish(a *action, r Result) {
	if !a.finished {
		a.finished = true
		a.done <- r
	}
}

func (b *Bridge) isAlive(t *tab, now time.Time) bool {
	return t.polling > 0 || now.Sub(t.seen) < alive
}

// target is the tab the next action goes to, or nil. Call with mu held.
func (b *Bridge) target() *tab {
	now := time.Now()
	if t := b.tabs[b.cur]; t != nil && b.isAlive(t, now) {
		return t
	}
	var best *tab
	for _, t := range b.tabs {
		if !b.isAlive(t, now) {
			continue
		}
		if best == nil || t.focusedAt.After(best.focusedAt) || (t.focusedAt.Equal(best.focusedAt) && t.seen.After(best.seen)) {
			best = t
		}
	}
	return best
}

// update records what a tab says about itself, and settles the action it
// was running if the tab has moved on to a new page. Call with mu held.
func (b *Bridge) update(in TabInfo) *tab {
	now := time.Now()
	t := b.tabs[in.Tab]
	if t == nil {
		t = &tab{id: in.Tab, load: in.Load}
		b.tabs[in.Tab] = t
		// A navigation to another origin comes back as a new tab (the
		// page's storage is per origin): it takes over that goto.
		for _, o := range b.tabs {
			if a := o.inflight; o != t && a != nil && a.navigating && a.cmd.Op == "goto" {
				o.inflight = nil
				b.cur = t.id
				b.finish(a, Result{OK: true, Value: in.URL})
			}
		}
	}
	if in.Load != t.load {
		// A new page in this tab.
		if a := t.inflight; a != nil {
			t.inflight = nil
			switch {
			case a.navigating, a.cmd.Op == "goto", a.cmd.Op == "click":
				b.finish(a, Result{OK: true, Value: in.URL})
			default:
				b.finish(a, Result{Error: fmt.Sprintf("the page navigated away before %s finished", a.cmd.Op)})
			}
		}
		t.load = in.Load
	}
	t.url, t.seen, t.version = in.URL, now, in.Version
	if in.Focused {
		t.focusedAt = now
	}
	b.notify()
	return t
}

func readInfo(w http.ResponseWriter, r *http.Request) (TabInfo, bool) {
	var in TabInfo
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&in); err != nil || in.Tab == "" {
		http.Error(w, "want a JSON tab description", http.StatusBadRequest)
		return in, false
	}
	return in, true
}

func (b *Bridge) state(w http.ResponseWriter, r *http.Request) {
	in, ok := readInfo(w, r)
	if !ok {
		return
	}
	b.mu.Lock()
	b.update(in)
	b.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) result(w http.ResponseWriter, r *http.Request) {
	in, ok := readInfo(w, r)
	if !ok {
		return
	}
	b.mu.Lock()
	t := b.update(in)
	if a := t.inflight; a != nil && in.Result != nil && a.cmd.ID == in.ID {
		res := *in.Result
		if res.Navigating && res.OK {
			a.navigating = true // done when the tab is back on the new page
		} else {
			t.inflight = nil
			res.Navigating = false
			b.finish(a, res)
		}
	}
	b.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) poll(w http.ResponseWriter, r *http.Request) {
	in, ok := readInfo(w, r)
	if !ok {
		return
	}
	timer := time.NewTimer(b.PollWait)
	defer timer.Stop()
	b.mu.Lock()
	t := b.update(in)
	t.polling++
	defer func() {
		t.polling--
		t.seen = time.Now()
		b.mu.Unlock()
	}()
	for {
		if a := t.queued; a != nil && t.load == in.Load && !b.closed {
			t.queued, t.inflight = nil, a
			a.load = t.load
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(a.cmd)
			return
		}
		if b.closed || t.load != in.Load {
			break // a newer page in this tab is polling
		}
		changed := b.changed
		b.mu.Unlock()
		expired, gone := false, false
		select {
		case <-changed:
		case <-timer.C:
			expired = true
		case <-r.Context().Done():
			gone = true
		}
		b.mu.Lock()
		if gone {
			return
		}
		if expired {
			break
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) do(w http.ResponseWriter, r *http.Request) {
	var req Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
		http.Error(w, "want a JSON action", http.StatusBadRequest)
		return
	}
	res := b.Do(r.Context(), req)
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(res)
}

// Do runs one action in the demo's tab and waits for its result, at most
// req.TimeoutMS. With no tab connected, goto opens its URL in the
// person's browser and waits for the tab to connect.
func (b *Bridge) Do(ctx context.Context, req Request) Result {
	if err := CheckArgs(req.Op, req.Args); err != nil {
		return Result{Error: err.Error()}
	}
	timeout := time.Duration(req.TimeoutMS) * time.Millisecond
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case b.one <- struct{}{}:
		defer func() { <-b.one }()
	case <-ctx.Done():
		return Result{Error: fmt.Sprintf("another browser action was still running after %s", timeout)}
	}

	b.mu.Lock()
	b.nextID++
	a := &action{cmd: Command{ID: b.nextID, Op: req.Op, Args: req.Args, Target: req.Target, TimeoutMS: req.TimeoutMS}, done: make(chan Result, 1)}
	opened := false
	var t *tab
	for {
		if b.closed {
			b.mu.Unlock()
			return Result{Error: "the browser bridge stopped"}
		}
		t = b.target()
		if t != nil && opened {
			// The tab that connects after opening the URL is where it went.
			b.cur = t.id
			url := t.url
			b.mu.Unlock()
			return Result{OK: true, Value: url}
		}
		if t != nil {
			break
		}
		if req.Op == "goto" && !opened {
			opened = true
			b.mu.Unlock()
			if err := b.Open(req.Args[0]); err != nil {
				return Result{Error: fmt.Sprintf("no browser tab is connected, and opening %s failed: %v", req.Args[0], err)}
			}
			b.mu.Lock()
			continue
		}
		changed := b.changed
		b.mu.Unlock()
		select {
		case <-changed:
		case <-time.After(250 * time.Millisecond): // tabs also stop counting as connected
		case <-ctx.Done():
			if opened {
				return Result{Error: fmt.Sprintf("opened %s, but no browser tab connected within %s: is the userscript installed and enabled, and does its @match cover that page? (rollator browser userscript --match … makes one)", req.Args[0], timeout)}
			}
			return Result{Error: fmt.Sprintf("no browser tab is connected after %s: open a page the userscript runs on (rollator browser userscript prints it, to install in Tampermonkey), or start with rollator browser goto URL", timeout)}
		}
		b.mu.Lock()
	}
	if req.Target != nil && t.version < UserscriptVersion {
		b.mu.Unlock()
		return Result{Error: fmt.Sprintf("%s names %s from a page file, and the userscript in the tab (%s) is too old for names: reinstall it from rollator browser userscript", req.Op, req.Target.Ref, t.url)}
	}
	b.cur = t.id
	t.queued = a
	b.notify()
	b.mu.Unlock()

	select {
	case r := <-a.done:
		return r
	case <-ctx.Done():
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case r := <-a.done: // just made it
		return r
	default:
	}
	a.finished = true
	switch {
	case t.queued == a:
		t.queued = nil
		if ctx.Err() == context.Canceled {
			return Result{Error: "cancelled"}
		}
		return Result{Error: fmt.Sprintf("the tab (%s) didn't take the action within %s: is it still open?", t.url, timeout)}
	case t.inflight == a:
		t.inflight = nil
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return Result{Error: "cancelled"}
	}
	if a.navigating {
		return Result{Error: fmt.Sprintf("the tab didn't come back within %s after leaving for %s: is that page covered by the userscript's @match? (rollator browser userscript --match … makes one that is)", timeout, navTarget(a))}
	}
	return Result{Error: fmt.Sprintf("the page didn't finish %s within %s", req.Op, timeout)}
}

func navTarget(a *action) string {
	if a.cmd.Op == "goto" && len(a.cmd.Args) > 0 {
		return a.cmd.Args[0]
	}
	return "a new page"
}
