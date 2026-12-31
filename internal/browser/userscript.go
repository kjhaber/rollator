package browser

import (
	_ "embed"
	"strconv"
	"strings"
)

// DefaultMatches are the pages the userscript runs on unless --match says
// otherwise: local servers, on any port.
var DefaultMatches = []string{"http://localhost/*", "http://127.0.0.1/*"}

//go:embed rollator.user.js
var userscript string

// Userscript is the userscript to install in Tampermonkey (or another
// userscript manager), for a bridge on port with token, running on the
// pages matches allows.
func Userscript(port int, token string, matches []string) string {
	var m strings.Builder
	for _, p := range matches {
		// One header line each: a newline would add headers of its own.
		p = strings.Join(strings.Fields(p), "")
		if p != "" {
			m.WriteString("\n// @match        " + p)
		}
	}
	return strings.NewReplacer(
		"\n//@@MATCHES@@", m.String(),
		"@@PORT@@", strconv.Itoa(port),
		"@@VERSION@@", strconv.Itoa(UserscriptVersion),
		"@@TOKEN@@", jsSafe(token),
	).Replace(userscript)
}

// jsSafe keeps a token to characters that need no escaping in a JS string.
func jsSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r == '-' || r == '_' {
			return r
		}
		return -1
	}, s)
}
