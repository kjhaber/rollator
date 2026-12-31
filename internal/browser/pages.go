package browser

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// EnvPages is the variable rollator sets in the demo's shell to the
// demo's page files, as absolute paths joined like PATH. `rollator
// browser` reads it to resolve names such as GreeterPage.Greet.
const EnvPages = "ROLLATOR_PAGES"

// EnvEnvironment picks which of an app's locations `goto APP` loads.
const EnvEnvironment = "ROLLATOR_ENV"

// UserscriptVersion is what the userscript says it is on every request.
// Named elements (a Target) need at least this version: an older one
// would ignore the page check and the jsLocator.
const UserscriptVersion = 2

// Pages are the apps a demo's page files describe.
type Pages struct {
	Apps []*App
}

// App is one page file: an application, where it runs, and its pages.
// The schema for these files is docs/pages.schema.json.
type App struct {
	Schema      string            `yaml:"$schema"`
	ID          string            `yaml:"id"`
	Name        string            `yaml:"name"`
	Description string            `yaml:"description"`
	Location    map[string]string `yaml:"location"` // environment → base URL; $VAR expands from the demo's shell
	Pages       map[string]*Page  `yaml:"pages"`
	File        string            `yaml:"-"`
}

// Page is one page of an app: how to recognise it, and its elements.
type Page struct {
	Name        string              `yaml:"name"`
	Description string              `yaml:"description"`
	Path        string              `yaml:"path"` // joined to the app's location by goto PAGE
	Match       *PageMatch          `yaml:"match"`
	Elements    map[string]*Element `yaml:"elements"`
}

// PageMatch says how the userscript recognises a page. Every field given
// must hold.
type PageMatch struct {
	Title    string `yaml:"title"`    // the page's title, exactly
	URL      string `yaml:"url"`      // a regular expression the URL matches
	Selector string `yaml:"selector"` // a CSS selector something on the page matches
}

// Element is a named element: a CSS selector, or JavaScript that yields
// the element.
type Element struct {
	Type        string `yaml:"type"` // what it is (input, button…), for people
	Selector    string `yaml:"selector"`
	JSLocator   string `yaml:"jsLocator"`
	Description string `yaml:"description"`
}

// Target is a named element or page, resolved for the tab: how to find
// it, what to call it in messages, and the page it belongs to.
type Target struct {
	Ref  string     `json:"ref"`            // the name the demo used, GreeterPage.Greet
	Desc string     `json:"desc,omitempty"` // what to call it: its description, else Ref
	CSS  string     `json:"css,omitempty"`
	JS   string     `json:"js,omitempty"`
	Page *PageCheck `json:"page,omitempty"` // checked before the action; for wait PAGE, what to wait for
}

// PageCheck is a page's match, for the tab to check.
type PageCheck struct {
	Ref      string `json:"ref"`
	Desc     string `json:"desc,omitempty"`
	Title    string `json:"title,omitempty"`
	URL      string `json:"url,omitempty"`
	Selector string `json:"selector,omitempty"`
}

var identifier = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// LoadPages reads and checks page files (JSON or YAML). Any problem is
// an error that names the file and the field.
func LoadPages(paths []string) (*Pages, error) {
	ps := &Pages{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, fmt.Errorf("page file: %w", err)
		}
		a, err := parseApp(data)
		if err != nil {
			return nil, fmt.Errorf("page file %s: %w", p, err)
		}
		a.File = p
		ps.Apps = append(ps.Apps, a)
	}
	ids := map[string]string{}
	for _, a := range ps.Apps {
		if f, ok := ids[a.ID]; ok {
			return nil, fmt.Errorf("page files %s and %s both describe an app with id %q", f, a.File, a.ID)
		}
		ids[a.ID] = a.File
	}
	for _, a := range ps.Apps {
		for name := range a.Pages {
			if f, ok := ids[name]; ok {
				return nil, fmt.Errorf("page file %s: page %q has the id of the app in %s: names must say which they are", a.File, name, f)
			}
		}
	}
	return ps, nil
}

func parseApp(data []byte) (*App, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var a App
	if err := dec.Decode(&a); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("it is empty")
		}
		return nil, err
	}
	if a.ID == "" {
		return nil, errors.New("id: required")
	}
	if !identifier.MatchString(a.ID) {
		return nil, fmt.Errorf("id %q: want letters, digits and _, starting with a letter", a.ID)
	}
	for env, u := range a.Location {
		if strings.TrimSpace(u) == "" {
			return nil, fmt.Errorf("location.%s: empty", env)
		}
	}
	for pn, pg := range a.Pages {
		at := "pages." + pn
		if !identifier.MatchString(pn) {
			return nil, fmt.Errorf("%s: a page's name wants letters, digits and _, starting with a letter", at)
		}
		if pg == nil {
			a.Pages[pn] = &Page{}
			continue
		}
		if m := pg.Match; m != nil && m.URL != "" {
			if _, err := regexp.Compile(m.URL); err != nil {
				return nil, fmt.Errorf("%s.match.url: %v", at, err)
			}
		}
		for en, el := range pg.Elements {
			eat := at + ".elements." + en
			if !identifier.MatchString(en) {
				return nil, fmt.Errorf("%s: an element's name wants letters, digits and _, starting with a letter", eat)
			}
			switch {
			case el == nil || el.Selector == "" && el.JSLocator == "":
				return nil, fmt.Errorf("%s: needs a selector or a jsLocator", eat)
			case el.Selector != "" && el.JSLocator != "":
				return nil, fmt.Errorf("%s: has a selector and a jsLocator: give one, not both", eat)
			}
		}
	}
	return &a, nil
}

// App is the app with that id, or nil.
func (ps *Pages) App(id string) *App {
	if ps == nil {
		return nil
	}
	for _, a := range ps.Apps {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// pagesNamed are the apps that have a page with that name.
func (ps *Pages) pagesNamed(name string) []*App {
	var apps []*App
	for _, a := range ps.Apps {
		if _, ok := a.Pages[name]; ok {
			apps = append(apps, a)
		}
	}
	return apps
}

// named is what a name in an action stands for.
type named struct {
	app      *App
	page     *Page
	pageName string
	el       *Element
	elName   string
}

// lookup reads ref as APP, PAGE, APP.PAGE, PAGE.ELEMENT or
// APP.PAGE.ELEMENT. ok is false when ref's first part names no app or
// page, so it is a selector or URL.
func (ps *Pages) lookup(ref string) (n named, ok bool, err error) {
	parts := strings.Split(ref, ".")
	first := parts[0]
	if a := ps.App(first); a != nil {
		n.app = a
		parts = parts[1:]
		if len(parts) == 0 {
			return n, true, nil
		}
		pg, ok := a.Pages[parts[0]]
		if !ok {
			return n, true, fmt.Errorf("%s: %s has no page %s; it has %s", ref, a.ID, parts[0], keys(a.Pages))
		}
		n.page, n.pageName = pg, parts[0]
	} else {
		apps := ps.pagesNamed(first)
		switch len(apps) {
		case 0:
			return n, false, nil
		case 1:
		default:
			var full []string
			for _, a := range apps {
				full = append(full, a.ID+"."+first)
			}
			return n, true, fmt.Errorf("%s: %s is a page in more than one app: say %s", ref, first, strings.Join(full, " or "))
		}
		n.app, n.page, n.pageName = apps[0], apps[0].Pages[first], first
	}
	parts = parts[1:]
	switch len(parts) {
	case 0:
		return n, true, nil
	case 1:
		el, ok := n.page.Elements[parts[0]]
		if !ok {
			return n, true, fmt.Errorf("%s: %s has no element %s; it has %s", ref, n.pageName, parts[0], keys(n.page.Elements))
		}
		n.el, n.elName = el, parts[0]
		return n, true, nil
	}
	return n, true, fmt.Errorf("%s: want PAGE.ELEMENT or APP.PAGE.ELEMENT", ref)
}

func keys[V any](m map[string]V) string {
	if len(m) == 0 {
		return "none"
	}
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return strings.Join(ks, ", ")
}

// takesElement are the actions whose first argument is a selector.
var takesElement = map[string]bool{"click": true, "type": true, "wait": true, "text": true, "html": true, "count": true}

// Resolve turns names in an action's arguments into what the tab needs:
// goto APP or goto PAGE becomes a URL; an element becomes its selector
// (or its name, for a jsLocator) plus a Target with its locator,
// description and page check; wait PAGE waits for that page. Arguments
// whose first part names no app or page are selectors and URLs, and are
// left alone. lookupEnv reads the demo's environment (os.LookupEnv).
func (ps *Pages) Resolve(op string, args []string, lookupEnv func(string) (string, bool)) ([]string, *Target, error) {
	if ps == nil || len(ps.Apps) == 0 || len(args) == 0 || op != "goto" && !takesElement[op] {
		return args, nil, nil
	}
	ref := args[0]
	n, ok, err := ps.lookup(ref)
	if !ok {
		return args, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	out := append([]string(nil), args...)
	if op == "goto" {
		if n.el != nil {
			return nil, nil, fmt.Errorf("goto %s: that is an element; goto takes a URL, an app or a page", ref)
		}
		u, err := n.url(lookupEnv)
		if err != nil {
			return nil, nil, fmt.Errorf("goto %s: %w", ref, err)
		}
		out[0] = u
		return out, nil, nil
	}
	if n.page == nil {
		return nil, nil, fmt.Errorf("%s %s: %s is an app; name one of its pages' elements, PAGE.ELEMENT", op, ref, n.app.ID)
	}
	check := n.check()
	if n.el == nil {
		if op != "wait" {
			return nil, nil, fmt.Errorf("%s %s: %s is a page, not an element; name one of its elements, such as %s.%s", op, ref, ref, n.pageName, firstKey(n.page.Elements))
		}
		if check.Title == "" && check.URL == "" && check.Selector == "" {
			return nil, nil, fmt.Errorf("wait %s: the page has no match (title, url or selector), so there is nothing to wait for", ref)
		}
		return out, &Target{Ref: ref, Desc: check.Desc, Page: check}, nil
	}
	tg := &Target{Ref: n.pageName + "." + n.elName, Desc: n.el.Description, CSS: n.el.Selector, JS: n.el.JSLocator}
	if tg.Desc == "" {
		tg.Desc = tg.Ref
	}
	if check.Title != "" || check.URL != "" || check.Selector != "" {
		tg.Page = check
	}
	if tg.CSS != "" {
		out[0] = tg.CSS
	} else {
		out[0] = tg.Ref
	}
	return out, tg, nil
}

func firstKey[V any](m map[string]V) string {
	if len(m) == 0 {
		return "ELEMENT"
	}
	k, _, _ := strings.Cut(keys(m), ", ")
	return k
}

func (n named) check() *PageCheck {
	c := &PageCheck{Ref: n.pageName, Desc: n.page.Name}
	if c.Desc == "" {
		c.Desc = n.page.Description
	}
	if c.Desc == "" {
		c.Desc = n.pageName
	}
	if m := n.page.Match; m != nil {
		c.Title, c.URL, c.Selector = m.Title, m.URL, m.Selector
	}
	return c
}

// url is where goto APP or goto PAGE goes: the app's location for
// $ROLLATOR_ENV (or its only one), with $VARs from the environment, and
// the page's path.
func (n named) url(lookupEnv func(string) (string, bool)) (string, error) {
	a := n.app
	if len(a.Location) == 0 {
		return "", fmt.Errorf("%s has no location (in %s)", a.ID, a.File)
	}
	env, set := lookupEnv(EnvEnvironment)
	var base string
	switch {
	case set && env != "":
		u, ok := a.Location[env]
		if !ok {
			return "", fmt.Errorf("%s has no location for %s (from %s); it has %s", a.ID, env, EnvEnvironment, keys(a.Location))
		}
		base = u
	case len(a.Location) == 1:
		for _, u := range a.Location {
			base = u
		}
	default:
		return "", fmt.Errorf("%s has locations %s: set %s to one of them", a.ID, keys(a.Location), EnvEnvironment)
	}
	var missing []string
	raw := base
	base = os.Expand(base, func(k string) string {
		v, ok := lookupEnv(k)
		if !ok {
			missing = append(missing, "$"+k)
		}
		return v
	})
	if len(missing) > 0 {
		return "", fmt.Errorf("%s's location %q needs %s, which is unset", a.ID, raw, strings.Join(missing, ", "))
	}
	if n.page == nil {
		return base, nil
	}
	if n.page.Path == "" {
		return "", fmt.Errorf("%s has no path, so goto can't load it; goto %s, then follow links", n.pageName, a.ID)
	}
	return strings.TrimRight(base, "/") + "/" + strings.TrimLeft(n.page.Path, "/"), nil
}
