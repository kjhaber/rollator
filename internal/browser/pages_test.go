package browser

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

const greeterJSON = `{
  "$schema": "https://example.invalid/pages.schema.json",
  "id": "GreeterApp",
  "name": "Greeter application",
  "description": "A small page to greet people",
  "location": {
    "dev": "http://127.0.0.1:$LOCAL_PORT",
    "prod": "https://greeter.example.com"
  },
  "pages": {
    "GreeterPage": {
      "name": "Greeter page",
      "path": "/greet",
      "match": { "title": "Greeter", "url": "/greet$", "selector": "#f" },
      "elements": {
        "Name":   { "type": "input",  "selector": "#name",  "description": "Name textbox" },
        "Greet":  { "type": "button", "selector": "#greet", "description": "Greet button" },
        "Output": { "jsLocator": "document.getElementById('out')", "description": "Output message" },
        "Bare":   { "selector": ".bare" }
      }
    },
    "AboutPage": {
      "elements": { "Heading": { "selector": "h1" } }
    }
  }
}`

const shopYAML = `# A second app, in YAML.
id: Shop
location:
  only: https://shop.example.com/
pages:
  CartPage:
    match: { title: Cart }
    elements:
      Total: { selector: "#total", description: Cart total }
  AboutPage:
    elements:
      Heading: { selector: "h2" }
`

func writePages(t *testing.T, files map[string]string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for name, src := range files {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

func loadTestPages(t *testing.T) *Pages {
	t.Helper()
	ps, err := LoadPages(writePages(t, map[string]string{"greeter.pages.json": greeterJSON, "shop.pages.yaml": shopYAML}))
	if err != nil {
		t.Fatal(err)
	}
	return ps
}

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestLoadPagesJSONAndYAML(t *testing.T) {
	ps := loadTestPages(t)
	if len(ps.Apps) != 2 {
		t.Fatalf("apps = %d", len(ps.Apps))
	}
	g := ps.App("GreeterApp")
	if g == nil || g.Name != "Greeter application" || g.Pages["GreeterPage"].Elements["Output"].JSLocator == "" {
		t.Fatalf("GreeterApp = %+v", g)
	}
	if s := ps.App("Shop"); s == nil || s.Pages["CartPage"].Match.Title != "Cart" {
		t.Fatalf("Shop = %+v", s)
	}
}

func TestLoadPagesRejects(t *testing.T) {
	for _, c := range []struct {
		name, src, says string
	}{
		{"noid.json", `{"pages": {}}`, "id"},
		{"badid.json", `{"id": "Greeter.App"}`, "Greeter.App"},
		{"unknown.json", `{"id": "A", "colour": "red"}`, "colour"},
		{"nolocator.json", `{"id": "A", "pages": {"P": {"elements": {"E": {"description": "x"}}}}}`, "pages.P.elements.E: needs a selector or a jsLocator"},
		{"twolocators.json", `{"id": "A", "pages": {"P": {"elements": {"E": {"selector": "#e", "jsLocator": "x"}}}}}`, "not both"},
		{"badurl.json", `{"id": "A", "pages": {"P": {"match": {"url": "("}}}}`, "pages.P.match.url"},
		{"badelement.json", `{"id": "A", "pages": {"P": {"elements": {"my-el": {"selector": "#e"}}}}}`, "my-el"},
		{"emptyloc.json", `{"id": "A", "location": {"dev": ""}}`, "location.dev"},
		{"syntax.json", `{"id": "A",`, "syntax.json"},
	} {
		_, err := LoadPages(writePages(t, map[string]string{c.name: c.src}))
		if err == nil || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), c.name) {
			t.Errorf("%s: err = %v, want it to name the file and say %q", c.name, err, c.says)
		}
	}
	// Across files: one id per app, and an app's id is no page's name.
	if _, err := LoadPages(writePages(t, map[string]string{"a.json": `{"id": "A"}`, "b.json": `{"id": "A"}`})); err == nil || !strings.Contains(err.Error(), `"A"`) {
		t.Errorf("duplicate app id: err = %v", err)
	}
	if _, err := LoadPages(writePages(t, map[string]string{"a.json": `{"id": "A"}`, "b.json": `{"id": "B", "pages": {"A": {}}}`})); err == nil || !strings.Contains(err.Error(), `"A"`) {
		t.Errorf("app id that is also a page's name: err = %v", err)
	}
	if _, err := LoadPages([]string{filepath.Join(t.TempDir(), "missing.json")}); err == nil || !strings.Contains(err.Error(), "missing.json") {
		t.Errorf("missing file: err = %v", err)
	}
}

func TestResolveElement(t *testing.T) {
	ps := loadTestPages(t)
	args, tg, err := ps.Resolve("type", []string{"GreeterPage.Name", "Ada"}, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	want := &Target{
		Ref: "GreeterPage.Name", Desc: "Name textbox", CSS: "#name",
		Page: &PageCheck{Ref: "GreeterPage", Desc: "Greeter page", Title: "Greeter", URL: "/greet$", Selector: "#f"},
	}
	if !reflect.DeepEqual(tg, want) || !reflect.DeepEqual(args, []string{"#name", "Ada"}) {
		t.Errorf("type GreeterPage.Name: args %q, target %+v", args, tg)
	}

	// A jsLocator, the full App.Page.Element form, and an element with
	// no description, described by its name.
	args, tg, err = ps.Resolve("text", []string{"GreeterApp.GreeterPage.Output"}, env(nil))
	if err != nil || tg.JS != "document.getElementById('out')" || tg.CSS != "" || tg.Desc != "Output message" || args[0] != "GreeterPage.Output" {
		t.Errorf("text GreeterApp.GreeterPage.Output: args %q, target %+v, err %v", args, tg, err)
	}
	_, tg, err = ps.Resolve("click", []string{"GreeterPage.Bare"}, env(nil))
	if err != nil || tg.Desc != "GreeterPage.Bare" {
		t.Errorf("click GreeterPage.Bare: target %+v, err %v", tg, err)
	}
	// A page with no match: nothing to check.
	_, tg, err = ps.Resolve("text", []string{"CartPage.Total"}, env(nil))
	if err != nil || tg.Page == nil || tg.Page.Title != "Cart" {
		t.Errorf("text CartPage.Total: target %+v, err %v", tg, err)
	}
}

func TestResolveLeavesSelectorsAndURLsAlone(t *testing.T) {
	ps := loadTestPages(t)
	for _, c := range []struct {
		op   string
		args []string
	}{
		{"click", []string{"#greet"}},
		{"text", []string{"div.GreeterPage"}},
		{"count", []string{"ul li"}},
		{"goto", []string{"http://127.0.0.1:8000/"}},
		{"goto", []string{"#frag"}},
		{"eval", []string{"GreeterPage.Name"}}, // JS is JS
		{"url", nil},
	} {
		args, tg, err := ps.Resolve(c.op, c.args, env(nil))
		if err != nil || tg != nil || !reflect.DeepEqual(args, c.args) {
			t.Errorf("%s %q: args %q, target %+v, err %v", c.op, c.args, args, tg, err)
		}
	}
	// No page files: everything is left alone.
	var none *Pages
	if args, tg, err := none.Resolve("click", []string{"GreeterPage.Greet"}, env(nil)); err != nil || tg != nil || args[0] != "GreeterPage.Greet" {
		t.Errorf("nil Pages: args %q, target %+v, err %v", args, tg, err)
	}
}

func TestResolveErrors(t *testing.T) {
	ps := loadTestPages(t)
	for _, c := range []struct {
		op   string
		args []string
		says []string
	}{
		{"click", []string{"GreeterPage.Greeet"}, []string{"GreeterPage has no element Greeet", "Bare, Greet, Name, Output"}},
		{"click", []string{"GreeterApp.NoPage.Greet"}, []string{"GreeterApp has no page NoPage", "AboutPage, GreeterPage"}},
		{"click", []string{"AboutPage.Heading"}, []string{"AboutPage", "GreeterApp.AboutPage", "Shop.AboutPage"}},
		{"click", []string{"GreeterPage"}, []string{"GreeterPage is a page", "GreeterPage.Bare"}},
		{"type", []string{"GreeterApp", "x"}, []string{"GreeterApp is an app"}},
		{"text", []string{"GreeterPage.Name.Extra.More"}, []string{"GreeterPage.Name.Extra.More"}},
	} {
		_, _, err := ps.Resolve(c.op, c.args, env(nil))
		for _, s := range c.says {
			if err == nil || !strings.Contains(err.Error(), s) {
				t.Errorf("%s %q: err = %v, want %q", c.op, c.args, err, s)
			}
		}
	}
}

// wait PAGE waits until the tab is on that page.
func TestResolveWaitForPage(t *testing.T) {
	ps := loadTestPages(t)
	args, tg, err := ps.Resolve("wait", []string{"CartPage"}, env(nil))
	if err != nil || tg == nil || tg.CSS != "" || tg.JS != "" || tg.Page == nil || tg.Page.Title != "Cart" || tg.Ref != "CartPage" || args[0] != "CartPage" {
		t.Errorf("wait CartPage: args %q, target %+v, err %v", args, tg, err)
	}
	if _, _, err := ps.Resolve("wait", []string{"GreeterApp.AboutPage"}, env(nil)); err == nil || !strings.Contains(err.Error(), "nothing to wait for") {
		t.Errorf("wait for a page with no match: err = %v", err)
	}
}

func TestResolveGoto(t *testing.T) {
	ps := loadTestPages(t)
	goTo := func(ref string, e map[string]string) (string, error) {
		t.Helper()
		args, tg, err := ps.Resolve("goto", []string{ref}, env(e))
		if tg != nil {
			t.Errorf("goto %s: target %+v", ref, tg)
		}
		if err != nil {
			return "", err
		}
		return args[0], nil
	}
	if u, err := goTo("GreeterApp", map[string]string{"ROLLATOR_ENV": "dev", "LOCAL_PORT": "8123"}); err != nil || u != "http://127.0.0.1:8123" {
		t.Errorf("goto GreeterApp in dev = %q, %v", u, err)
	}
	if u, err := goTo("GreeterApp", map[string]string{"ROLLATOR_ENV": "prod"}); err != nil || u != "https://greeter.example.com" {
		t.Errorf("goto GreeterApp in prod = %q, %v", u, err)
	}
	// A page's path joins its app's location, with one slash between.
	if u, err := goTo("GreeterPage", map[string]string{"ROLLATOR_ENV": "prod"}); err != nil || u != "https://greeter.example.com/greet" {
		t.Errorf("goto GreeterPage = %q, %v", u, err)
	}
	// One location needs no ROLLATOR_ENV.
	if u, err := goTo("Shop", nil); err != nil || u != "https://shop.example.com/" {
		t.Errorf("goto Shop = %q, %v", u, err)
	}
	for _, c := range []struct {
		ref  string
		env  map[string]string
		says string
	}{
		{"GreeterApp", nil, "ROLLATOR_ENV"},
		{"GreeterApp", nil, "dev, prod"},
		{"GreeterApp", map[string]string{"ROLLATOR_ENV": "staging"}, "no location for staging"},
		{"GreeterApp", map[string]string{"ROLLATOR_ENV": "dev"}, "$LOCAL_PORT"},
		{"Shop", map[string]string{"ROLLATOR_ENV": "dev"}, "no location for dev"},
		{"CartPage", nil, "CartPage has no path"},
		{"GreeterPage.Name", map[string]string{"ROLLATOR_ENV": "dev"}, "an element"},
	} {
		if _, err := goTo(c.ref, c.env); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("goto %s with %v: err = %v, want %q", c.ref, c.env, err, c.says)
		}
	}
}

// The schema in docs describes the same fields the loader takes, level by
// level, so editors and the loader agree on what a page file is.
func TestPagesSchemaMatchesLoader(t *testing.T) {
	data, err := os.ReadFile("../../docs/pages.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatalf("docs/pages.schema.json: %v", err)
	}
	defs, _ := schema["$defs"].(map[string]any)
	props := func(o any) []string {
		m, _ := o.(map[string]any)
		p, _ := m["properties"].(map[string]any)
		var names []string
		for k := range p {
			names = append(names, k)
		}
		sort.Strings(names)
		return names
	}
	tags := func(v any) []string {
		var names []string
		rt := reflect.TypeOf(v)
		for i := 0; i < rt.NumField(); i++ {
			if tag := strings.Split(rt.Field(i).Tag.Get("yaml"), ",")[0]; tag != "" && tag != "-" {
				names = append(names, tag)
			}
		}
		sort.Strings(names)
		return names
	}
	for _, c := range []struct {
		where  string
		schema any
		goType any
	}{
		{"the top level", schema, App{}},
		{"$defs.page", defs["page"], Page{}},
		{"$defs.match", defs["match"], PageMatch{}},
		{"$defs.element", defs["element"], Element{}},
	} {
		if s, g := props(c.schema), tags(c.goType); !reflect.DeepEqual(s, g) {
			t.Errorf("%s: schema has %q, the loader %q", c.where, s, g)
		}
	}
	if s, _ := schema["additionalProperties"].(bool); s {
		t.Error("the schema should refuse unknown fields, as the loader does")
	}
}
