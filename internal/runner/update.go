package runner

import (
	"os"
	"sort"
	"strings"

	"github.com/kjhaber/rollator/internal/plan"
)

// UpdateExpects rewrites, in the plan file, every expect block whose check
// failed in this run with what its command printed: like the stepper's u,
// for the whole plan (rollator run --update). Output is the redacted copy,
// so a secret never lands in the plan. Passing blocks, and blocks with no
// expect block, are left alone. It returns the ids of the steps it changed.
func (r *Runner) UpdateExpects() ([]string, error) {
	type edit struct {
		step  string
		block *plan.Block
		out   string
	}
	var edits []edit
	for _, st := range r.Plan.Steps {
		res := r.Results[st.ID]
		for i, br := range res.Blocks {
			if i >= len(st.Blocks) || st.Blocks[i].Expect == nil || br.Dir == "" {
				continue
			}
			for _, c := range br.Checks {
				if !c.Pass && strings.HasPrefix(c.Check, "expect") {
					edits = append(edits, edit{st.ID, st.Blocks[i], br.Stdout})
					break
				}
			}
		}
	}
	if len(edits) == 0 {
		return nil, nil
	}
	src, err := os.ReadFile(r.Plan.Path)
	if err != nil {
		return nil, err
	}
	// From the bottom up, so earlier line numbers stay valid.
	sort.Slice(edits, func(i, j int) bool { return edits[i].block.Line > edits[j].block.Line })
	var ids []string
	for _, e := range edits {
		src = plan.AcceptExpect(src, e.block, e.out)
		if len(ids) == 0 || ids[len(ids)-1] != e.step {
			ids = append(ids, e.step)
		}
	}
	if err := os.WriteFile(r.Plan.Path, src, 0o644); err != nil {
		return nil, err
	}
	sort.SliceStable(ids, func(i, j int) bool { return r.index(ids[i]) < r.index(ids[j]) })
	return ids, nil
}

func (r *Runner) index(id string) int {
	for i, s := range r.Plan.Steps {
		if s.ID == id {
			return i
		}
	}
	return -1
}
