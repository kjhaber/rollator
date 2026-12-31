package browser

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The userscript in a real browser. Headless browsers have no userscript
// manager, so the fixture pages load the userscript themselves, after a
// small GM_xmlhttpRequest stand-in that sends its requests through the
// fixture server to the bridge (a page's own fetch can't reach another
// origin; the real GM_xmlhttpRequest can). Everything else is the real
// userscript, in the real browser.
//
// Each browser found is tried; none found skips. ROLLATOR_SKIP_BROWSER
// skips too.

var browsers = []struct {
	name  string
	paths []string
	args  func(profile, url string) []string
}{
	{"firefox", []string{"firefox", "/Applications/Firefox.app/Contents/MacOS/firefox"},
		func(p, u string) []string { return []string{"--headless", "--no-remote", "--profile", p, u} }},
	{"chrome", []string{"google-chrome", "chromium", "chromium-browser", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"},
		func(p, u string) []string {
			return []string{"--headless=new", "--user-data-dir=" + p, "--no-first-run", "--no-default-browser-check", "--disable-gpu", u}
		}},
}

func findBrowser(paths []string) string {
	for _, p := range paths {
		if filepath.IsAbs(p) {
			if _, err := os.Stat(p); err == nil {
				return p
			}
			continue
		}
		if f, err := exec.LookPath(p); err == nil {
			return f
		}
	}
	return ""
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

const fixtureHome = `<!doctype html><html><head><title>Fixture home</title></head><body>
<h1>Hello, fixture</h1>
<ul><li>one</li><li>two</li><li>three</li></ul>
<input id="name"> <button id="greet">Greet</button>
<p id="out"></p>
<button id="later">Later</button>
<a id="next" href="/next">Next page</a>
<script>
var typed = [];
document.getElementById('name').addEventListener('input', function (e) { typed.push(e.target.value); });
document.getElementById('greet').addEventListener('click', function () {
  document.getElementById('out').textContent = 'hello, ' + document.getElementById('name').value;
});
document.getElementById('later').addEventListener('click', function () {
  setTimeout(function () { var p = document.createElement('p'); p.id = 'late'; p.textContent = 'here now'; document.body.appendChild(p); }, 300);
});
window.answer = 42;
</script>
` + gmShim + `</body></html>`

const fixtureNext = `<!doctype html><html><head><title>Fixture next</title></head><body>
<h2>The second page</h2>
` + gmShim + `</body></html>`

func TestUserscriptInRealBrowser(t *testing.T) {
	if os.Getenv("ROLLATOR_SKIP_BROWSER") != "" {
		t.Skip("ROLLATOR_SKIP_BROWSER is set")
	}
	found := false
	for _, br := range browsers {
		path := findBrowser(br.paths)
		if path == "" {
			continue
		}
		found = true
		t.Run(br.name, func(t *testing.T) { realBrowser(t, path, br.args) })
	}
	if !found {
		t.Skip("no Firefox or Chrome found")
	}
}

func realBrowser(t *testing.T, exe string, args func(profile, url string) []string) {
	b := newBridge(t)
	port := b.Port()
	bridgeURL, _ := url.Parse(b.URL())
	proxy := httputil.NewSingleHostReverseProxy(bridgeURL)
	mux := http.NewServeMux()
	mux.Handle("/__bridge/", http.StripPrefix("/__bridge", proxy))
	mux.HandleFunc("/rollator.user.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		fmt.Fprint(w, Userscript(port, testToken, DefaultMatches))
	})
	page := func(html string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, html)
		}
	}
	mux.HandleFunc("/next", page(fixtureNext))
	mux.HandleFunc("/", page(fixtureHome))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	// goto with no tab connected opens the browser, as the desktop would.
	profile := t.TempDir()
	var proc *exec.Cmd
	b.Open = func(u string) error {
		proc = exec.Command(exe, args(profile, u)...)
		proc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return proc.Start()
	}
	t.Cleanup(func() {
		if proc != nil && proc.Process != nil {
			syscall.Kill(-proc.Process.Pid, syscall.SIGTERM)
			done := make(chan struct{})
			go func() { proc.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				syscall.Kill(-proc.Process.Pid, syscall.SIGKILL)
				<-done
			}
		}
	})

	act := func(timeout time.Duration, op string, a ...string) Result {
		t.Helper()
		return b.Do(context.Background(), Request{Op: op, Args: a, TimeoutMS: timeout.Milliseconds()})
	}
	ok := func(op string, a ...string) string {
		t.Helper()
		r := act(10*time.Second, op, a...)
		if !r.OK {
			t.Fatalf("%s %q: %s", op, a, r.Error)
		}
		return r.Value
	}
	home := srv.URL + "/"
	if r := act(60*time.Second, "goto", home); !r.OK { // a cold browser start is slow
		t.Fatalf("goto: %s", r.Error)
	}
	if got := ok("url"); got != home {
		t.Errorf("url = %q, want %q", got, home)
	}
	if got := ok("title"); got != "Fixture home" {
		t.Errorf("title = %q", got)
	}
	if got := ok("text", "h1"); got != "Hello, fixture" {
		t.Errorf("text = %q", got)
	}
	if got := ok("count", "li"); got != "3" {
		t.Errorf("count = %q", got)
	}
	if got := ok("html", "li"); got != "<li>one</li>" {
		t.Errorf("html = %q", got)
	}
	ok("type", "#name", "Ada")
	if got := ok("eval", "typed"); got != `["Ada"]` {
		t.Errorf("the page saw input events %s, want [\"Ada\"]", got)
	}
	ok("click", "#greet")
	if got := ok("text", "#out"); got != "hello, Ada" {
		t.Errorf("after click, #out = %q", got)
	}
	if got := ok("eval", "answer"); got != "42" { // a page global
		t.Errorf("eval answer = %q", got)
	}
	if got := ok("eval", "Promise.resolve(6 * 7)"); got != "42" {
		t.Errorf("eval of a promise = %q", got)
	}

	if r := act(5*time.Second, "text", "#nope"); r.OK || !strings.Contains(r.Error, "#nope") {
		t.Errorf("text #nope = %+v", r)
	}
	if r := act(5*time.Second, "eval", "throw new Error('boom')"); r.OK || !strings.Contains(r.Error, "boom") {
		t.Errorf("eval throw = %+v", r)
	}
	if r := act(2*time.Second, "wait", "#never"); r.OK || !strings.Contains(r.Error, "#never") {
		t.Errorf("wait #never = %+v", r)
	}

	ok("click", "#later")
	ok("wait", "#late")
	if got := ok("text", "#late"); got != "here now" {
		t.Errorf("#late = %q", got)
	}

	// Named elements: the page is checked first, an element can be found
	// by JS, and failures say what the element is.
	named := func(timeout time.Duration, op string, tg *Target, a ...string) Result {
		t.Helper()
		return b.Do(context.Background(), Request{Op: op, Args: a, Target: tg, TimeoutMS: timeout.Milliseconds()})
	}
	homePage := &PageCheck{Ref: "Home", Desc: "Home page", Title: "Fixture home", URL: "/$", Selector: "#greet"}
	if r := named(5*time.Second, "type", &Target{Ref: "Home.Name", Desc: "Name box", CSS: "#name", Page: homePage}, "#name", "Grace"); !r.OK {
		t.Fatalf("type Home.Name: %s", r.Error)
	}
	ok("click", "#greet")
	if r := named(5*time.Second, "text", &Target{Ref: "Home.Out", Desc: "Output", JS: "document.getElementById('out')", Page: homePage}, "Home.Out"); !r.OK || r.Value != "hello, Grace" {
		t.Errorf("text Home.Out by jsLocator = %+v", r)
	}
	if r := named(5*time.Second, "count", &Target{Ref: "Home.Items", JS: "document.querySelectorAll('li')"}, "Home.Items"); !r.OK || r.Value != "3" {
		t.Errorf("count by jsLocator = %+v", r)
	}
	if r := named(5*time.Second, "count", &Target{Ref: "Home.Nothing", JS: "null"}, "Home.Nothing"); !r.OK || r.Value != "0" {
		t.Errorf("count of a null jsLocator = %+v", r)
	}
	if r := named(5*time.Second, "click", &Target{Ref: "Home.Buy", Desc: "Buy button", CSS: "#buy", Page: homePage}, "#buy"); r.OK || !strings.Contains(r.Error, "Buy button") || !strings.Contains(r.Error, "Home.Buy") {
		t.Errorf("click a missing element = %+v, want its description and name", r)
	}
	if r := named(5*time.Second, "text", &Target{Ref: "Home.Gone", Desc: "Gone", JS: "document.getElementById('gone')"}, "Home.Gone"); r.OK || !strings.Contains(r.Error, "Gone") {
		t.Errorf("text of a jsLocator that finds nothing = %+v", r)
	}
	for _, c := range []struct {
		page *PageCheck
		says string
	}{
		{&PageCheck{Ref: "Cart", Desc: "Cart page", Title: "Cart"}, `"Fixture home"`},
		{&PageCheck{Ref: "Cart", Desc: "Cart page", URL: "/cart$"}, "/cart$"},
		{&PageCheck{Ref: "Cart", Desc: "Cart page", Selector: "#total"}, "#total"},
	} {
		r := named(5*time.Second, "click", &Target{Ref: "Cart.Greet", CSS: "#greet", Page: c.page}, "#greet")
		if r.OK || !strings.Contains(r.Error, "not on Cart page (Cart)") || !strings.Contains(r.Error, c.says) {
			t.Errorf("click on the wrong page (%+v) = %+v", c.page, r)
		}
	}
	if r := named(5*time.Second, "wait", &Target{Ref: "Home", Page: homePage}, "Home"); !r.OK {
		t.Errorf("wait Home = %+v", r)
	}
	if r := named(2*time.Second, "wait", &Target{Ref: "Cart", Desc: "Cart page", Page: &PageCheck{Ref: "Cart", Desc: "Cart page", Title: "Cart"}}, "Cart"); r.OK || !strings.Contains(r.Error, "Cart page") {
		t.Errorf("wait for a page that never comes = %+v", r)
	}

	// A click that navigates, then the new page.
	ok("click", "#next")
	ok("wait", "h2")
	if got := ok("title"); got != "Fixture next" {
		t.Errorf("after the link, title = %q", got)
	}
	// goto within the same origin keeps the same tab.
	ok("goto", home)
	if got := ok("title"); got != "Fixture home" {
		t.Errorf("after goto, title = %q", got)
	}
	if got := ok("goto", "#frag"); !strings.HasSuffix(got, "/#frag") {
		t.Errorf("goto #frag = %q", got)
	}
}
