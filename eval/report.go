package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	beginMark = "<!-- results:begin -->"
	endMark   = "<!-- results:end -->"
)

var pathRank = map[string]int{"Direct": 0, "Fast": 1, "Standard": 2, "Heavy": 3}

type allResults struct {
	git    *gitcommitResults
	sizing *sizingResults
	review *reviewResults
}

func loadResults(dir string) (allResults, error) {
	var r allResults
	load := func(name string, v any) (bool, error) {
		err := readJSON(filepath.Join(dir, "results", name), v)
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	var g gitcommitResults
	var s sizingResults
	var v reviewResults
	if ok, err := load("gitcommit.json", &g); err != nil {
		return r, err
	} else if ok {
		r.git = &g
	}
	if ok, err := load("sizing.json", &s); err != nil {
		return r, err
	} else if ok {
		r.sizing = &s
	}
	if ok, err := load("review.json", &v); err != nil {
		return r, err
	} else if ok {
		r.review = &v
	}
	return r, nil
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, x := range xs {
		s += x
	}
	return s / float64(len(xs))
}

func median(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	ys := append([]float64(nil), xs...)
	sort.Float64s(ys)
	if n := len(ys); n%2 == 1 {
		return ys[n/2]
	} else {
		return (ys[n/2-1] + ys[n/2]) / 2
	}
}

func f2(x float64) string {
	s := fmt.Sprintf("%.2f", x)
	if s == "-0.00" {
		s = "0.00"
	}
	return s
}

// method is one way of grouping that is scored: a model run or a baseline.
type method struct {
	name     string
	provider string
	rep      int
	baseline func([]string) partition
}

// scored is a method's result on one case; ok is false when it produced no plan.
type scored struct {
	ok      bool
	s       score
	notSeen int
	status  string
}

func scoreRun(t caseTruth, r gitRun) scored {
	if r.Status != "plan" {
		return scored{status: r.Status}
	}
	pred := fromGroups(r.Groups)
	var files, single []string
	for _, f := range t.Files {
		if _, ok := pred[f]; ok {
			files = append(files, f)
		}
	}
	for _, f := range t.Single {
		if _, ok := pred[f]; ok {
			single = append(single, f)
		}
	}
	return scored{ok: true, s: scoreOf(pred, partition(t.Owner), files, single), notSeen: len(t.Files) - len(files), status: r.Status}
}

func scoreBaseline(t caseTruth, b func([]string) partition) scored {
	return scored{ok: true, s: scoreOf(b(t.Files), partition(t.Owner), t.Files, t.Single), status: "plan"}
}

func gitMethods(g *gitcommitResults) []method {
	seen := map[string]bool{}
	var ms []method
	for _, r := range g.Runs {
		key := fmt.Sprintf("%s#%d", r.Provider, r.Rep)
		if seen[key] {
			continue
		}
		seen[key] = true
		model := r.Model
		if model == "" {
			model = r.Provider
		}
		ms = append(ms, method{name: fmt.Sprintf("`%s` run %d", model, r.Rep), provider: r.Provider, rep: r.Rep})
	}
	// the model name of a provider is the one its runs reported
	for i := range ms {
		for _, r := range g.Runs {
			if r.Provider == ms[i].provider && r.Model != "" {
				ms[i].name = fmt.Sprintf("`%s` run %d", r.Model, ms[i].rep)
				break
			}
		}
	}
	return append(ms, method{name: "baseline: all in one commit", baseline: allInOne},
		method{name: "baseline: one commit per top-level directory", baseline: byTopDir})
}

func (g *gitcommitResults) find(caseID, provider string, rep int) (gitRun, bool) {
	for _, r := range g.Runs {
		if r.Case == caseID && r.Provider == provider && r.Rep == rep {
			return r, true
		}
	}
	return gitRun{}, false
}

func (g *gitcommitResults) scoreAll(m method, c gitCase) scored {
	t := g.Truth[c.ID]
	if m.baseline != nil {
		return scoreBaseline(t, m.baseline)
	}
	r, ok := g.find(c.ID, m.provider, m.rep)
	if !ok {
		return scored{status: "missing"}
	}
	return scoreRun(t, r)
}

func renderGit(g *gitcommitResults) string {
	var b strings.Builder
	models := map[string]bool{}
	for _, r := range g.Runs {
		if r.Model != "" {
			models["`"+r.Model+"`"] = true
		}
	}
	var names []string
	for m := range models {
		names = append(names, m)
	}
	sort.Strings(names)
	fmt.Fprintf(&b, "### Part 1: gitcommit grouping\n\nRun on %s; helper built from commit `%s`; models as the helper picked "+
		"them: %s. %d cases, %d runs.\n\n", g.Date, g.HelperCommit, strings.Join(names, ", "), len(g.Cases), len(g.Runs))
	ms := gitMethods(g)
	b.WriteString("| Method | Plans | Mean ARI | Median ARI | Mean ARI, single-owner files | Exact match | Fewer / same / more commits than history |\n")
	b.WriteString("|---|---|---|---|---|---|---|\n")
	for _, m := range ms {
		var aris, singles []float64
		plans, exact, fewer, same, more := 0, 0, 0, 0, 0
		for _, c := range g.Cases {
			s := g.scoreAll(m, c)
			if !s.ok {
				continue
			}
			plans++
			aris = append(aris, s.s.ARI)
			if s.s.ARISingle != nil {
				singles = append(singles, *s.s.ARISingle)
			}
			if s.s.Exact {
				exact++
			}
			switch truth := g.Truth[c.ID].Groups; {
			case s.s.Groups < truth:
				fewer++
			case s.s.Groups == truth:
				same++
			default:
				more++
			}
		}
		fmt.Fprintf(&b, "| %s | %d/%d | %s | %s | %s (%d cases) | %d/%d | %d / %d / %d |\n", m.name, plans, len(g.Cases),
			f2(mean(aris)), f2(median(aris)), f2(mean(singles)), len(singles), exact, plans, fewer, same, more)
	}

	b.WriteString("\nPer case: commits in the run, files, files touched by more than one commit, commits that own a file " +
		"(the truth's group count), then for each method the number of commits it made and its ARI.\n\n")
	b.WriteString("| Case | Commits | Files | Multi | Truth groups |")
	for _, m := range ms {
		fmt.Fprintf(&b, " %s |", shortName(m))
	}
	b.WriteString("\n|---|---|---|---|---|")
	for range ms {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, c := range g.Cases {
		t := g.Truth[c.ID]
		fmt.Fprintf(&b, "| %s | %d | %d | %d | %d |", c.ID, len(c.Commits), len(t.Files), t.MultiCount, t.Groups)
		for _, m := range ms {
			s := g.scoreAll(m, c)
			if !s.ok {
				fmt.Fprintf(&b, " %s |", s.status)
				continue
			}
			cell := fmt.Sprintf("%d · %s", s.s.Groups, f2(s.s.ARI))
			if s.notSeen > 0 {
				cell += fmt.Sprintf(" (%d unseen)", s.notSeen)
			}
			fmt.Fprintf(&b, " %s |", cell)
		}
		b.WriteString("\n")
	}

	// run-to-run variation on the provider that was repeated
	for _, m := range ms {
		if m.baseline != nil || m.rep != 1 {
			continue
		}
		var pairs []float64
		identical, both := 0, 0
		for _, c := range g.Cases {
			r1, ok1 := g.find(c.ID, m.provider, 1)
			r2, ok2 := g.find(c.ID, m.provider, 2)
			if !ok1 || !ok2 || r1.Status != "plan" || r2.Status != "plan" {
				continue
			}
			both++
			p1, p2 := fromGroups(r1.Groups), fromGroups(r2.Groups)
			var files []string
			for _, f := range g.Truth[c.ID].Files {
				_, a := p1[f]
				_, bb := p2[f]
				if a && bb {
					files = append(files, f)
				}
			}
			if sameGrouping(p1, p2, files) {
				identical++
			}
			pairs = append(pairs, ari(labelsOf(p1, files), labelsOf(p2, files)))
		}
		if both > 0 {
			fmt.Fprintf(&b, "\nRun-to-run, `%s` twice on the same input: the same grouping in %d of %d cases; mean ARI between "+
				"the two runs %s.\n", strings.Trim(strings.Fields(m.name)[0], "`"), identical, both, f2(mean(pairs)))
		}
	}
	var callParts []string
	providers := make([]string, 0, len(g.Calls))
	for p := range g.Calls {
		providers = append(providers, p)
	}
	sort.Strings(providers)
	total := 0
	for _, p := range providers {
		callParts = append(callParts, fmt.Sprintf("%s %d", p, g.Calls[p]))
		total += g.Calls[p]
	}
	merged, sentBack := 0, 0
	for _, r := range g.Runs {
		merged += r.Merged
		if r.Calls > 1 {
			sentBack++
		}
	}
	fmt.Fprintf(&b, "\nModel calls: %d (%s). Plans sent back once by the helper (more than one call): %d. Commits merged by the "+
		"helper after the model's plan: %d.\n", total, strings.Join(callParts, ", "), sentBack, merged)
	var failed []string
	for _, r := range g.Runs {
		if r.Status != "plan" {
			failed = append(failed, fmt.Sprintf("%s on %s run %d: %s (%s)", r.Status, r.Case, r.Rep, r.Provider, cutRunes(r.Problem, 160)))
		}
	}
	if len(failed) > 0 {
		b.WriteString("\nRuns without a plan:\n\n")
		for _, f := range failed {
			b.WriteString("- " + f + "\n")
		}
	}
	return b.String()
}

func shortName(m method) string {
	switch {
	case m.baseline != nil && strings.Contains(m.name, "all in one"):
		return "all in one"
	case m.baseline != nil:
		return "per top dir"
	}
	return fmt.Sprintf("%s r%d", m.provider, m.rep)
}

func renderSizing(s *sizingResults) string {
	var b strings.Builder
	providers := []string{}
	seen := map[string]bool{}
	for _, r := range s.Runs {
		if !seen[r.Provider] {
			seen[r.Provider] = true
			providers = append(providers, r.Provider)
		}
	}
	models := []string{}
	for _, p := range providers {
		for _, r := range s.Runs {
			if r.Provider == p {
				models = append(models, fmt.Sprintf("`%s:%s`", p, r.Model))
				break
			}
		}
	}
	fmt.Fprintf(&b, "### Part 2a: agentack sizing\n\nRun on %s from commit `%s`; conductors: %s.\n\n", s.Date, s.ProgramCommit,
		strings.Join(models, ", "))
	b.WriteString("| Task | Label |")
	for _, p := range providers {
		fmt.Fprintf(&b, " %s |", p)
	}
	b.WriteString("\n|---|---|")
	for range providers {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	right, total, over, under := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, t := range s.Tasks {
		fmt.Fprintf(&b, "| %s: %s | %s |", t.ID, cutRunes(t.Task, 70), t.Label)
		for _, p := range providers {
			cell := "missing"
			for _, r := range s.Runs {
				if r.Task != t.ID || r.Provider != p {
					continue
				}
				if r.Status != "answered" {
					cell = r.Status
					break
				}
				total[p]++
				cell = r.Path
				switch got, want := pathRank[r.Path], pathRank[t.Label]; {
				case r.Path == t.Label:
					right[p]++
					cell += " ✓"
				case got > want:
					over[p]++
					cell += " (over)"
				default:
					under[p]++
					cell += " (under)"
				}
				cell += fmt.Sprintf(" · %s/%s/%s", r.Size, r.Contract, r.Risk)
			}
			fmt.Fprintf(&b, " %s |", cell)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	for _, p := range providers {
		fmt.Fprintf(&b, "- %s: the labelled path in %d of %d answers; %d sized up, %d sized down.\n", p, right[p], total[p], over[p], under[p])
	}
	return b.String()
}

func renderReview(v *reviewResults) string {
	var b strings.Builder
	providers := []string{}
	seen := map[string]bool{}
	for _, r := range v.Runs {
		if !seen[r.Provider] {
			seen[r.Provider] = true
			providers = append(providers, r.Provider)
		}
	}
	var names []string
	for _, p := range providers {
		for _, r := range v.Runs {
			if r.Provider == p {
				names = append(names, fmt.Sprintf("`%s:%s` (%s vendor)", p, r.Model, r.Vendor))
				break
			}
		}
	}
	fmt.Fprintf(&b, "### Part 2b: agentack review\n\nRun on %s from commit `%s`; the code is taken as written by `%s`; "+
		"reviewers: %s.\n\nEach cell: verdict · seeded defect found (blocker or major) · blocker+major findings · minor findings.\n\n",
		v.Date, v.ProgramCommit, v.BuilderVendor, strings.Join(names, ", "))
	b.WriteString("| Diff | Seeded defect |")
	for _, p := range providers {
		fmt.Fprintf(&b, " %s |", p)
	}
	b.WriteString("\n|---|---|")
	for range providers {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	hits, seeded, alarms, clean := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, d := range v.Diffs {
		kind := "none (clean)"
		if d.Defect != "" {
			kind = cutRunes(d.Defect, 80)
		}
		fmt.Fprintf(&b, "| %s | %s |", d.ID, kind)
		for _, p := range providers {
			cell := "missing"
			for _, r := range v.Runs {
				if r.Diff != d.ID || r.Provider != p {
					continue
				}
				if r.Status != "answered" {
					cell = r.Status
					break
				}
				serious, minor := 0, 0
				for _, f := range r.Findings {
					if s := severity(f); s == "minor" {
						minor++
					} else {
						serious++
					}
				}
				verdict := r.Verdict
				if verdict == "" {
					verdict = "no verdict"
				}
				hit := "-"
				if d.Defect != "" {
					seeded[p]++
					hit = "missed"
					if found(r.Findings, d.Keywords) {
						hits[p]++
						hit = "found"
					}
				} else {
					clean[p]++
					if serious > 0 {
						alarms[p]++
					}
				}
				cell = fmt.Sprintf("%s · %s · %d · %d", verdict, hit, serious, minor)
			}
			fmt.Fprintf(&b, " %s |", cell)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	for _, p := range providers {
		fmt.Fprintf(&b, "- %s: seeded defects found %d of %d; clean diffs with a blocker or major finding %d of %d.\n",
			p, hits[p], seeded[p], alarms[p], clean[p])
	}
	return b.String()
}

func renderAll(r allResults) string {
	var parts []string
	if r.git != nil {
		parts = append(parts, renderGit(r.git))
	}
	if r.sizing != nil {
		parts = append(parts, renderSizing(r.sizing))
	}
	if r.review != nil {
		parts = append(parts, renderReview(r.review))
	}
	if len(parts) == 0 {
		return "(not run yet)\n"
	}
	return "These tables are written by `go run ./eval report` from `results/*.json`; `go test ./eval/...` fails " +
		"when they differ.\n\n" + strings.Join(parts, "\n")
}

// withTables returns the README with the part between the markers replaced.
func withTables(readme, tables string) (string, error) {
	i, j := strings.Index(readme, beginMark), strings.Index(readme, endMark)
	if i < 0 || j < i {
		return "", errors.New("eval/README.md has no results markers")
	}
	return readme[:i+len(beginMark)] + "\n" + tables + readme[j:], nil
}

func cmdReport(args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	check := fs.Bool("check", false, "only check that the README tables match the results")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := evalDir()
	if err != nil {
		return err
	}
	res, err := loadResults(dir)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "README.md")
	readme, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	updated, err := withTables(string(readme), renderAll(res))
	if err != nil {
		return err
	}
	if *check {
		if updated != string(readme) {
			return errors.New("the tables in eval/README.md differ from results/*.json: run `go run ./eval report`")
		}
		return nil
	}
	return os.WriteFile(file, []byte(updated), 0o644)
}
