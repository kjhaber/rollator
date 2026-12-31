package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// File is one markdown file sitting directly in a directory of demos.
// Err is set when the file does not parse; it is listed, not opened.
type File struct {
	Name  string // base name
	Path  string
	Title string
	Steps int
	Err   error
}

// StepsLabel is the step count as a short phrase ("1 step", "3 steps").
func (f File) StepsLabel() string {
	if f.Steps == 1 {
		return "1 step"
	}
	return fmt.Sprintf("%d steps", f.Steps)
}

// DemosIn lists the *.md files directly in dir. It does not look in
// subdirectories, and it skips names that start with ".". A file that
// does not parse is still listed, with Err set. A symlink to a markdown
// file is listed under the link's name; a symlink to a directory is not.
func DemosIn(dir string) ([]File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []File
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".md") {
			continue
		}
		path := filepath.Join(dir, name)
		f := File{Name: name, Path: path}
		st, err := os.Stat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue // a broken symlink
			}
			f.Err = err
			out = append(out, f)
			continue
		}
		if !st.Mode().IsRegular() {
			continue
		}
		src, err := os.ReadFile(path)
		if err != nil {
			f.Err = err
			out = append(out, f)
			continue
		}
		p, err := Parse(path, src)
		if err != nil {
			f.Err = err
			out = append(out, f)
			continue
		}
		f.Title, f.Steps = p.Title, len(p.Steps)
		out = append(out, f)
	}
	slices.SortFunc(out, func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}
