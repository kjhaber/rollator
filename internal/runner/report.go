package runner

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"
	"time"

	"github.com/kjhaber/rollator/internal/check"
	"github.com/kjhaber/rollator/internal/shell"
)

// StepResult is one step's outcome.
type StepResult struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	Kind       string         `json:"kind"`
	Line       int            `json:"line"`
	Status     Status         `json:"status"`
	DurationMS int64          `json:"duration_ms"`
	Verdict    string         `json:"verdict,omitempty"` // a person's: pass or fail
	Notes      string         `json:"notes,omitempty"`
	Error      string         `json:"error,omitempty"`
	Blocks     []*BlockResult `json:"blocks,omitempty"`
}

// BlockResult is one command block's outcome.
type BlockResult struct {
	Line        int            `json:"line"`
	Code        string         `json:"code"`
	Exit        int            `json:"exit"`
	Started     time.Time      `json:"started"`
	DurationMS  int64          `json:"duration_ms"`
	Stdout      string         `json:"stdout"`
	Stderr      string         `json:"stderr"`
	Checks      []check.Result `json:"checks,omitempty"`
	Error       string         `json:"error,omitempty"`
	TimedOut    bool           `json:"timed_out,omitempty"`
	Stuck       []shell.Proc   `json:"stuck,omitempty"`        // processes it left running: they ignored the stop signal
	Guidance    string         `json:"if_fails,omitempty"`     // the demo's if-fails advice, when it failed
	Session     string         `json:"session,omitempty"`      // named terminal; empty is the default
	LeftRunning bool           `json:"left_running,omitempty"` // {background=true}: still running in its session
	Dir         string         `json:"-"`
}

// Summary counts steps by status.
type Summary map[Status]int

func (s *Summary) add(st Status) {
	if *s == nil {
		*s = Summary{}
	}
	(*s)[st]++
}

// Report is a whole run: what the demo showed, for a person and for
// anything that reads the file.
type Report struct {
	Plan       string        `json:"plan"` // path of the demo
	Title      string        `json:"title"`
	Started    time.Time     `json:"started"`
	DurationMS int64         `json:"duration_ms"`
	Strict     bool          `json:"strict"`
	Pass       bool          `json:"ok"`
	Summary    Summary       `json:"summary"`
	Steps      []*StepResult `json:"steps"`
}

func (r *Report) ok() bool {
	for _, s := range r.Steps {
		switch s.Status {
		case Failed, Errored, Pending, Running:
			return false
		case Unchecked, Manual:
			if r.Strict {
				return false
			}
		}
	}
	return true
}

// OK reports whether the run passed: nothing failed, errored or was left
// pending, and in a strict run nothing was left unchecked or manual.
func (r *Report) OK() bool { r.Pass = r.ok(); return r.Pass }

func (r *Report) step(id string) *StepResult {
	for _, s := range r.Steps {
		if s.ID == id {
			return s
		}
	}
	return nil
}

// JSON renders the report for machines, coding agents included.
func (r *Report) JSON() []byte {
	r.OK()
	b, _ := json.MarshalIndent(r, "", "  ")
	return append(b, '\n')
}

// JUnit renders the report as one JUnit test suite, one test case per step.
// Unchecked and manual steps count as skipped: nothing verified them.
func (r *Report) JUnit() []byte {
	type failure struct {
		Message string `xml:"message,attr"`
		Text    string `xml:",chardata"`
	}
	type skipped struct {
		Message string `xml:"message,attr"`
	}
	type tc struct {
		Name      string   `xml:"name,attr"`
		Classname string   `xml:"classname,attr"`
		Time      string   `xml:"time,attr"`
		Failure   *failure `xml:"failure,omitempty"`
		Error     *failure `xml:"error,omitempty"`
		Skipped   *skipped `xml:"skipped,omitempty"`
		SystemOut string   `xml:"system-out,omitempty"`
	}
	type suite struct {
		XMLName  xml.Name `xml:"testsuite"`
		Name     string   `xml:"name,attr"`
		Tests    int      `xml:"tests,attr"`
		Failures int      `xml:"failures,attr"`
		Errors   int      `xml:"errors,attr"`
		Skipped  int      `xml:"skipped,attr"`
		Time     string   `xml:"time,attr"`
		Cases    []tc     `xml:"testcase"`
	}
	s := suite{Name: r.Title, Time: secs(r.DurationMS)}
	for _, st := range r.Steps {
		c := tc{Name: st.Title, Classname: r.Plan, Time: secs(st.DurationMS)}
		var out strings.Builder
		for _, b := range st.Blocks {
			out.WriteString(b.Stdout)
			out.WriteString(b.Stderr)
		}
		c.SystemOut = out.String()
		switch st.Status {
		case Failed:
			s.Failures++
			c.Failure = &failure{Message: failMessage(st), Text: failDetail(st)}
		case Errored, Pending, Running:
			s.Errors++
			c.Error = &failure{Message: failMessage(st), Text: failDetail(st)}
		case Skipped, Manual, Unchecked:
			s.Skipped++
			msg := st.Error
			if st.Status != Skipped {
				msg = string(st.Status) + ": needs a person's verdict"
			}
			c.Skipped = &skipped{Message: msg}
		}
		s.Cases = append(s.Cases, c)
	}
	s.Tests = len(s.Cases)
	b, _ := xml.MarshalIndent(s, "", "  ")
	return append([]byte(xml.Header), append(b, '\n')...)
}

func failMessage(st *StepResult) string {
	if st.Verdict == "fail" {
		return "failed by reviewer: " + st.Notes
	}
	if st.Error != "" {
		return st.Error
	}
	for _, b := range st.Blocks {
		if b.Error != "" {
			return b.Error
		}
		for _, c := range b.Checks {
			if !c.Pass {
				return c.Check
			}
		}
	}
	return string(st.Status)
}

func failDetail(st *StepResult) string {
	var b strings.Builder
	for _, bl := range st.Blocks {
		for _, c := range bl.Checks {
			if !c.Pass {
				fmt.Fprintf(&b, "%s: %s\n", c.Check, c.Message)
			}
		}
		if bl.Error != "" {
			fmt.Fprintf(&b, "error: %s\n", bl.Error)
		}
		if bl.Guidance != "" {
			fmt.Fprintf(&b, "if it fails: %s\n", bl.Guidance)
		}
	}
	return b.String()
}

func secs(ms int64) string { return fmt.Sprintf("%.3f", float64(ms)/1000) }
