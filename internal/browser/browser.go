// Package browser lets a demo drive a tab of the person's own browser.
//
// A userscript (Tampermonkey, Violentmonkey…) runs in the pages its @match
// lines allow. It long-polls a bridge that rollator runs on 127.0.0.1, does
// each action it's given in the page, and posts the result back. Demos call
// `rollator browser <action>` from ordinary command blocks, which asks the
// bridge to do the action and prints what came back, so the stepper shows
// every browser action before it runs, like any other command.
package browser

import (
	"fmt"
	"strings"
)

// DefaultPort is where the bridge listens unless ROLLATOR_BROWSER_PORT
// says otherwise. The userscript has the port built in.
const DefaultPort = 47390

// EnvURL is the variable rollator sets in the demo's shell to the bridge's
// address. `rollator browser` reads it.
const EnvURL = "ROLLATOR_BROWSER"

// TokenHeader carries the shared token on every request to the bridge.
const TokenHeader = "X-Rollator-Token"

// Request is one action, as `rollator browser` sends it to the bridge.
type Request struct {
	Op        string   `json:"op"`
	Args      []string `json:"args,omitempty"`
	Target    *Target  `json:"target,omitempty"`
	TimeoutMS int64    `json:"timeout_ms"`
}

// Result is what an action came back with. OK false is the action failing
// (no such element, the page threw…); Error says why.
type Result struct {
	OK         bool   `json:"ok"`
	Value      string `json:"value,omitempty"`
	Error      string `json:"error,omitempty"`
	Navigating bool   `json:"navigating,omitempty"` // from the tab: the action left the page; done when it's back
}

// Command is an action as the bridge hands it to a tab.
type Command struct {
	ID        int64    `json:"id"`
	Op        string   `json:"op"`
	Args      []string `json:"args,omitempty"`
	Target    *Target  `json:"target,omitempty"`
	TimeoutMS int64    `json:"timeout_ms"`
}

// TabInfo is what a tab says about itself on every request: which tab,
// which page load, where it is, and, with a result, which command it ran.
type TabInfo struct {
	Tab     string  `json:"tab"`
	Load    string  `json:"load"`
	URL     string  `json:"url"`
	Title   string  `json:"title"`
	Version int     `json:"version,omitempty"`
	Focused bool    `json:"focused"`
	Visible bool    `json:"visible"`
	ID      int64   `json:"id,omitempty"`
	Result  *Result `json:"result,omitempty"`
}

// Ops are the actions, with how many arguments each takes and what they
// are, for usage messages.
var Ops = []struct {
	Name, Args, Help string
	N                int
}{
	{"goto", "URL", "load URL in the tab (opens it in the default browser when no tab is connected)", 1},
	{"url", "", "print the tab's URL", 0},
	{"title", "", "print the page's title", 0},
	{"click", "SELECTOR", "click the first element matching the CSS selector", 1},
	{"type", "SELECTOR TEXT", "set a field's value to TEXT, as typing would (input and change events)", 2},
	{"wait", "SELECTOR", "wait until an element matches the selector", 1},
	{"text", "SELECTOR", "print an element's text", 1},
	{"html", "SELECTOR", "print an element's HTML", 1},
	{"count", "SELECTOR", "print how many elements match the selector", 1},
	{"eval", "JS", "evaluate JavaScript in the page and print the result as JSON", 1},
}

// CheckArgs says whether op is an action and has the right arguments.
func CheckArgs(op string, args []string) error {
	for _, o := range Ops {
		if o.Name != op {
			continue
		}
		if len(args) != o.N {
			return fmt.Errorf("%s takes %d argument(s): rollator browser %s %s", op, o.N, op, o.Args)
		}
		return nil
	}
	var names []string
	for _, o := range Ops {
		names = append(names, o.Name)
	}
	return fmt.Errorf("unknown browser action %q: want one of %s", op, strings.Join(names, ", "))
}
