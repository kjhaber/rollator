package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"

	"github.com/kjhaber/rollator/internal/browser"
	"github.com/kjhaber/rollator/internal/plan"
)

// envPageFiles are the page files $ROLLATOR_PAGES lists.
func envPageFiles() []string {
	var files []string
	for _, f := range filepath.SplitList(os.Getenv(browser.EnvPages)) {
		if f != "" {
			files = append(files, f)
		}
	}
	return files
}

// demoPageFiles are the demo's pages: files, relative to the demo.
func demoPageFiles(p *plan.Plan) []string {
	var files []string
	for _, f := range p.Meta.Pages {
		if !filepath.IsAbs(f) {
			f = filepath.Join(filepath.Dir(p.Path), f)
		}
		if abs, err := filepath.Abs(f); err == nil {
			f = abs
		}
		files = append(files, f)
	}
	return files
}

// pagesCommand lists what page files name, for writing demos and for
// checking a page file.
func pagesCommand(files []string, stdout, stderr io.Writer) int {
	if len(files) == 0 {
		files = envPageFiles()
	}
	if len(files) == 0 {
		fmt.Fprintf(stderr, "rollator browser pages: no page files: name some, or run it from a demo whose frontmatter lists them under pages: (%s is unset)\n", browser.EnvPages)
		return 2
	}
	ps, err := browser.LoadPages(files)
	if err != nil {
		fmt.Fprintln(stderr, "rollator browser pages:", err)
		return 2
	}
	w := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	for i, a := range ps.Apps {
		if i > 0 {
			fmt.Fprintln(w)
		}
		head := a.ID
		if a.Name != "" {
			head += ": " + a.Name
		}
		fmt.Fprintf(w, "%s (%s)\n", head, a.File)
		if a.Description != "" {
			fmt.Fprintf(w, "  %s\n", a.Description)
		}
		for _, env := range sortedKeys(a.Location) {
			fmt.Fprintf(w, "  location %s\t%s\n", env, a.Location[env])
		}
		for _, pn := range sortedKeys(a.Pages) {
			pg := a.Pages[pn]
			var about []string
			if pg.Name != "" {
				about = append(about, pg.Name)
			}
			if pg.Path != "" {
				about = append(about, "path "+pg.Path)
			}
			if m := pg.Match; m != nil {
				if m.Title != "" {
					about = append(about, fmt.Sprintf("title %q", m.Title))
				}
				if m.URL != "" {
					about = append(about, "url /"+m.URL+"/")
				}
				if m.Selector != "" {
					about = append(about, "selector "+m.Selector)
				}
			}
			fmt.Fprintf(w, "  %s\t%s\n", pn, strings.Join(about, ", "))
			for _, en := range sortedKeys(pg.Elements) {
				el := pg.Elements[en]
				how := el.Selector
				if how == "" {
					how = "js: " + el.JSLocator
				}
				fmt.Fprintf(w, "    %s.%s\t%s\t%s\n", pn, en, el.Description, how)
			}
		}
	}
	w.Flush()
	return 0
}

func sortedKeys[V any](m map[string]V) []string {
	ks := make([]string, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}
