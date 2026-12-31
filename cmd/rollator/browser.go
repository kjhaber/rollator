package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kjhaber/rollator/internal/browser"
	"github.com/kjhaber/rollator/internal/plan"
	"github.com/kjhaber/rollator/internal/state"
)

const browserUsage = `rollator browser: drive a tab of your own browser from a demo.

A demo with "browser: true" under "rollator:" in its frontmatter gets a
bridge while it runs. Its command blocks then call:

`

const browserUsageEnd = `
  rollator browser userscript [--match PATTERN]...
      print the userscript to install in Tampermonkey (or another userscript
      manager); it runs on the pages --match allows (default: localhost and
      127.0.0.1, any port)
  rollator browser pages [FILE]...
      list the apps, pages and elements page files name, checking each file
      (default: the demo's page files, from ROLLATOR_PAGES)

Where an action takes a SELECTOR, it also takes a name from the demo's page
files ("pages:" under "rollator:"): PAGE.ELEMENT or APP.PAGE.ELEMENT. The tab
checks it is on that page first. goto also takes APP or PAGE (ROLLATOR_ENV
picks among the app's locations), and wait takes PAGE.

Actions take --timeout (default 10s) anywhere after the action's name, and -- ends
options (for JS that starts with -). A failed
action exits 1 and says why on stderr.
`

func printBrowserUsage(w io.Writer) {
	fmt.Fprint(w, browserUsage)
	for _, o := range browser.Ops {
		fmt.Fprintf(w, "  rollator browser %s %s\n      %s\n", o.Name, o.Args, o.Help)
	}
	fmt.Fprint(w, browserUsageEnd)
}

// browserPort is the bridge's port: $ROLLATOR_BROWSER_PORT, else the
// default the userscript is made for.
func browserPort() (int, error) {
	v := os.Getenv("ROLLATOR_BROWSER_PORT")
	if v == "" {
		return browser.DefaultPort, nil
	}
	p, err := strconv.Atoi(v)
	if err != nil || p < 0 || p > 65535 {
		return 0, fmt.Errorf("ROLLATOR_BROWSER_PORT=%q: want a port number", v)
	}
	return p, nil
}

func browserCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		printBrowserUsage(stderr)
		return 2
	}
	op := args[0]
	fs := flag.NewFlagSet("rollator browser "+op, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { printBrowserUsage(stderr) }

	if op == "pages" {
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		return pagesCommand(fs.Args(), stdout, stderr)
	}

	if op == "userscript" {
		var matches stringList
		fs.Var(&matches, "match", "a page `pattern` the userscript runs on (repeatable)")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		port, err := browserPort()
		if err != nil {
			fmt.Fprintln(stderr, "rollator browser:", err)
			return 2
		}
		token, err := browser.Token(state.DefaultDir())
		if err != nil {
			fmt.Fprintln(stderr, "rollator browser: the token:", err)
			return 2
		}
		if len(matches) == 0 {
			matches = browser.DefaultMatches
		}
		fmt.Fprint(stdout, browser.Userscript(port, token, matches))
		return 0
	}

	timeout, rest, err := actionArgs(args[1:])
	if err != nil {
		fmt.Fprintln(stderr, "rollator browser:", err)
		return 2
	}
	if err := browser.CheckArgs(op, rest); err != nil {
		fmt.Fprintln(stderr, "rollator browser:", err)
		return 2
	}
	// Names from the demo's page files become locators here, so a name
	// they don't know is an error before anything reaches the browser.
	var target *browser.Target
	if files := envPageFiles(); len(files) > 0 {
		ps, err := browser.LoadPages(files)
		if err != nil {
			fmt.Fprintln(stderr, "rollator browser:", err)
			return 2
		}
		if rest, target, err = ps.Resolve(op, rest, os.LookupEnv); err != nil {
			fmt.Fprintln(stderr, "rollator browser:", err)
			return 2
		}
	}
	base := os.Getenv(browser.EnvURL)
	if base == "" {
		fmt.Fprintf(stderr, "rollator browser: no browser bridge here. A demo gets one while it runs when its frontmatter says browser: true under rollator: (%s is unset)\n", browser.EnvURL)
		return 2
	}
	token, err := browser.Token(state.DefaultDir())
	if err != nil {
		fmt.Fprintln(stderr, "rollator browser: the token:", err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	// The bridge gives up at the timeout and says why; this is only in
	// case it never answers.
	ctx, cancel := context.WithTimeout(ctx, timeout+5*time.Second)
	defer cancel()
	res, err := browser.Do(ctx, base, token, browser.Request{Op: op, Args: rest, Target: target, TimeoutMS: timeout.Milliseconds()})
	switch {
	case err == nil:
	case errors.Is(err, browser.ErrToken):
		fmt.Fprintf(stderr, "rollator browser: %v (is %s another rollator's bridge?)\n", err, base)
		return 2
	case ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded):
		return 130
	default:
		fmt.Fprintf(stderr, "rollator browser: can't reach the browser bridge at %s: is the demo still running? (%v)\n", base, err)
		return 2
	}
	if !res.OK {
		fmt.Fprintln(stderr, "rollator browser:", res.Error)
		return 1
	}
	switch op {
	case "url", "title", "text", "html", "count", "eval":
		fmt.Fprintln(stdout, res.Value)
	}
	return 0
}

// actionArgs takes --timeout from anywhere among an action's arguments
// (goto URL --timeout 30s reads naturally), up to a -- that ends options.
func actionArgs(args []string) (timeout time.Duration, rest []string, err error) {
	timeout = 10 * time.Second
	for i := 0; i < len(args); i++ {
		a := args[i]
		v, isTimeout := "", false
		switch {
		case a == "--":
			return timeout, append(rest, args[i+1:]...), nil
		case a == "--timeout" || a == "-timeout":
			if i+1 == len(args) {
				return 0, nil, fmt.Errorf("%s needs a duration, such as 30s", a)
			}
			i++
			v, isTimeout = args[i], true
		case strings.HasPrefix(a, "--timeout=") || strings.HasPrefix(a, "-timeout="):
			v, isTimeout = a[strings.Index(a, "=")+1:], true
		}
		if !isTimeout {
			rest = append(rest, a)
			continue
		}
		if timeout, err = time.ParseDuration(v); err != nil || timeout <= 0 {
			return 0, nil, fmt.Errorf("--timeout %q: want a duration, such as 30s", v)
		}
	}
	return timeout, rest, nil
}

// runBridge runs the browser bridge for a demo that asks for it, and
// gives the demo's shell its address and this rollator on PATH, so
// `rollator browser` in a block is this rollator and finds this bridge.
// The demo's page files, checked first, reach the shell in
// ROLLATOR_PAGES. stop closes it and puts the environment back.
func runBridge(p *plan.Plan) (stop func(), err error) {
	pageFiles := demoPageFiles(p)
	if len(pageFiles) > 0 {
		if _, err := browser.LoadPages(pageFiles); err != nil {
			return nil, err
		}
	}
	port, err := browserPort()
	if err != nil {
		return nil, err
	}
	token, err := browser.Token(state.DefaultDir())
	if err != nil {
		return nil, fmt.Errorf("the browser bridge's token: %w", err)
	}
	b, err := browser.Listen(fmt.Sprintf("127.0.0.1:%d", port), token)
	if err != nil {
		return nil, fmt.Errorf("can't start the browser bridge on 127.0.0.1:%d (is another demo that uses the browser running? ROLLATOR_BROWSER_PORT picks another port, and the userscript must be made for it): %w", port, err)
	}
	oldURL, hadURL := os.LookupEnv(browser.EnvURL)
	oldPages, hadPages := os.LookupEnv(browser.EnvPages)
	oldPath := os.Getenv("PATH")
	os.Setenv(browser.EnvURL, b.URL())
	if len(pageFiles) > 0 {
		os.Setenv(browser.EnvPages, strings.Join(pageFiles, string(os.PathListSeparator)))
	}
	if exe, err := os.Executable(); err == nil {
		os.Setenv("PATH", filepath.Dir(exe)+string(os.PathListSeparator)+oldPath)
	}
	return func() {
		b.Close()
		os.Setenv("PATH", oldPath)
		if hadPages {
			os.Setenv(browser.EnvPages, oldPages)
		} else {
			os.Unsetenv(browser.EnvPages)
		}
		if hadURL {
			os.Setenv(browser.EnvURL, oldURL)
		} else {
			os.Unsetenv(browser.EnvURL)
		}
	}, nil
}
