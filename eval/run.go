package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type gitcommitResults struct {
	Date          string               `json:"date"`
	ProgramCommit string               `json:"program_commit"`
	HelperCommit  string               `json:"helper_commit"`
	Platform      string               `json:"platform"`
	Cases         []gitCase            `json:"cases"`
	Truth         map[string]caseTruth `json:"truth"`
	Runs          []gitRun             `json:"runs"`
	Calls         map[string]int       `json:"calls"`
}

type sizingResults struct {
	Date          string            `json:"date"`
	ProgramCommit string            `json:"program_commit"`
	SkillSection  string            `json:"skill_section"`
	Inputs        map[string]string `json:"inputs,omitempty"` // skill file → whether it matched HEAD
	Tasks         []sizingTask      `json:"tasks"`
	Runs          []sizingRun       `json:"runs"`
	Calls         map[string]int    `json:"calls"`
}

type reviewResults struct {
	Date          string            `json:"date"`
	ProgramCommit string            `json:"program_commit"`
	BuilderVendor string            `json:"builder_vendor"`
	Inputs        map[string]string `json:"inputs,omitempty"`
	Diffs         []reviewDiff      `json:"diffs"`
	Runs          []reviewRun       `json:"runs"`
	Calls         map[string]int    `json:"calls"`
}

// job is one model run of the plan, in the order it is run.
type job struct {
	part     string // gitcommit, sizing, review
	item     int    // index of the case, task or diff
	provider string
	rep      int
}

func planJobs(parts map[string]bool, nCases, nTasks, nDiffs int, gitProviders []string, repeat int) []job {
	var jobs []job
	add := func(part string, n int, provider string, rep int) {
		if parts[part] {
			for i := 0; i < n; i++ {
				jobs = append(jobs, job{part, i, provider, rep})
			}
		}
	}
	// What the budget must cover first comes first: one pass of the main provider, the agentack
	// parts, then the repeats and the other providers.
	if len(gitProviders) > 0 {
		add("gitcommit", nCases, gitProviders[0], 1)
	}
	for _, p := range []string{"claude", "agy"} {
		add("sizing", nTasks, p, 1)
	}
	for _, p := range []string{"claude", "agy"} {
		add("review", nDiffs, p, 1)
	}
	if len(gitProviders) > 0 {
		for rep := 2; rep <= repeat; rep++ {
			add("gitcommit", nCases, gitProviders[0], rep)
		}
	}
	for _, p := range gitProviders[min(1, len(gitProviders)):] {
		add("gitcommit", nCases, p, 1)
	}
	return jobs
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	part := fs.String("part", "all", "all, gitcommit, sizing or review")
	maxCalls := fs.Int("max-calls", 150, "stop calling models after this many calls")
	planOnly := fs.Bool("plan", false, "print the expected number of calls and stop")
	work := fs.String("work", filepath.Join(os.TempDir(), "skillbook-eval"), "")
	binary := fs.String("skillbook", "", "the skillbook binary to test (default: build it)")
	helperCommit := fs.String("helper-commit", "", "the commit the --skillbook binary was built from")
	providers := fs.String("providers", "claude,agy,kiro", "providers for part 1, the first one repeated")
	repeat := fs.Int("repeat", 2, "runs per case on the first provider of part 1")
	only := fs.String("cases", "", "comma-separated case ids of part 1 (default: all)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := evalDir()
	if err != nil {
		return err
	}
	root := filepath.Dir(dir)
	parts := map[string]bool{}
	for _, p := range strings.Split(*part, ",") {
		if p == "all" {
			parts["gitcommit"], parts["sizing"], parts["review"] = true, true, true
		} else {
			parts[p] = true
		}
	}
	var gc struct {
		Cases []gitCase `json:"cases"`
	}
	if parts["gitcommit"] {
		if err := readJSON(filepath.Join(dir, "cases", "gitcommit.json"), &gc); err != nil {
			return fmt.Errorf("no cases for part 1 (run `go run ./eval select` first): %w", err)
		}
		if *only != "" {
			keep := map[string]bool{}
			for _, id := range strings.Split(*only, ",") {
				keep[id] = true
			}
			var kept []gitCase
			for _, c := range gc.Cases {
				if keep[c.ID] {
					kept = append(kept, c)
				}
			}
			gc.Cases = kept
		}
	}
	var sc sizingCases
	var rc reviewCases
	if err := readJSON(filepath.Join(dir, "cases", "sizing.json"), &sc); err != nil {
		return err
	}
	if err := readJSON(filepath.Join(dir, "cases", "review.json"), &rc); err != nil {
		return err
	}
	gitProviders := strings.Split(*providers, ",")
	jobs := planJobs(parts, len(gc.Cases), len(sc.Tasks), len(rc.Diffs), gitProviders, *repeat)
	gitJobs := 0
	for _, j := range jobs {
		if j.part == "gitcommit" {
			gitJobs++
		}
	}
	fmt.Printf("plan: %d runs; expected %d model calls, at most %d if every commit plan is sent back once; limit %d\n",
		len(jobs), len(jobs), len(jobs)+gitJobs, *maxCalls)
	if *planOnly {
		return nil
	}
	if err := os.MkdirAll(*work, 0o755); err != nil {
		return err
	}
	stamp := time.Now().UTC().Format("20060102-150405")
	led := &ledger{file: filepath.Join(*work, "calls-"+stamp+".tsv")}
	shims := filepath.Join(*work, "shims-"+stamp)
	env, err := installShims(shims, led.file, *maxCalls)
	if err != nil {
		return err
	}
	defer os.RemoveAll(shims)
	tmp := filepath.Join(*work, "tmp")
	os.MkdirAll(tmp, 0o755)
	env = append(env, "TMPDIR="+tmp)
	for _, kv := range env { // the agentack parts call provider.Ask from this process
		if k, v, _ := strings.Cut(kv, "="); strings.HasPrefix(k, "SKILLBOOK_EVAL_") {
			os.Setenv(k, v)
		}
	}
	program := programCommit(root)
	if parts["gitcommit"] && *binary == "" {
		*binary = filepath.Join(*work, "skillbook")
		build := exec.Command("go", "build", "-o", *binary, "./cmd/skillbook")
		build.Dir = root
		if out, err := build.CombinedOutput(); err != nil {
			return fmt.Errorf("go build: %v: %s", err, out)
		}
		*helperCommit = program
	}
	if *helperCommit == "" {
		*helperCommit = "unknown"
	}

	// part 1: prepare the trees and the truth
	trees := map[string]string{}
	gres := gitcommitResults{Date: today(), ProgramCommit: program, HelperCommit: *helperCommit, Platform: platform(),
		Cases: gc.Cases, Truth: map[string]caseTruth{}}
	if parts["gitcommit"] {
		for _, c := range gc.Cases {
			mirror, err := ensureMirror(*work, c.Repo)
			if err != nil {
				return err
			}
			t, err := truthFor(mirror, c)
			if err != nil {
				return err
			}
			gres.Truth[c.ID] = t
			if trees[c.ID], err = prepare(*work, mirror, c); err != nil {
				return err
			}
		}
	}
	sres := sizingResults{Date: today(), ProgramCommit: program, SkillSection: sizingHeading, Tasks: sc.Tasks,
		Inputs: inputState(root, "skills/agentack/SKILL.md", "skills/agentack/references/sizing.md")}
	rres := reviewResults{Date: today(), ProgramCommit: program, BuilderVendor: rc.BuilderVendor, Diffs: rc.Diffs,
		Inputs: inputState(root, "skills/agentack/roles/reviewer.md")}

	failures := map[string]int{} // consecutive provider failures
	const giveUp = 2
	for i, j := range jobs {
		label := fmt.Sprintf("[%d/%d] %s %d %s", i+1, len(jobs), j.part, j.item+1, j.provider)
		skip := ""
		if failures[j.provider] >= giveUp {
			skip = fmt.Sprintf("%s failed %d times in a row", j.provider, giveUp)
		} else if led.count() >= *maxCalls {
			skip = "call limit reached"
		}
		switch j.part {
		case "gitcommit":
			c := gc.Cases[j.item]
			var r gitRun
			if skip != "" {
				r = gitRun{Provider: j.provider, Status: "skipped", Problem: skip}
			} else {
				r = runHelper(*binary, trees[c.ID], j.provider, env, led)
				if r.Status == "need-plan" && (strings.Contains(r.Problem, "gave no answer") || strings.Contains(r.Problem, "not on PATH")) {
					failures[j.provider]++
				} else {
					failures[j.provider] = 0
				}
				if st, _ := git(trees[c.ID], "rev-parse", "HEAD"); strings.TrimSpace(st) != c.Base {
					return fmt.Errorf("%s: the dry run moved HEAD", c.ID)
				}
			}
			r.Case, r.Rep = c.ID, j.rep
			gres.Runs = append(gres.Runs, r)
			fmt.Printf("%s: %s %s (%d calls, %.0fs) %s\n", label, r.Status, r.Model, r.Calls, r.Seconds, cutRunes(r.Problem, 120))
		case "sizing":
			t := sc.Tasks[j.item]
			r := sizingRun{Task: t.ID, Provider: j.provider, Model: s3[j.provider]}
			if skip != "" {
				r.Status, r.Problem = "skipped", skip
			} else {
				prompt, err := sizingPrompt(root, t)
				if err != nil {
					return err
				}
				answer, why, took := (&asker{shims: shims}).ask(j.provider, s3[j.provider],
					"You are the conductor of a multi-agent coding workflow. Answer with one JSON object and nothing else.",
					prompt, 300*time.Second)
				r.Seconds = took
				if answer == "" {
					r.Status, r.Problem = "failed", why
					failures[j.provider]++
				} else if parsed, ok := parseSizing(answer); ok {
					failures[j.provider] = 0
					parsed.Task, parsed.Provider, parsed.Model, parsed.Seconds = r.Task, r.Provider, r.Model, r.Seconds
					parsed.Status = "answered"
					r = parsed
				} else {
					failures[j.provider] = 0
					r.Status, r.Problem = "unparsed", cutRunes(answer, 300)
				}
			}
			sres.Runs = append(sres.Runs, r)
			fmt.Printf("%s: %s %s (label %s)\n", label, r.Status, r.Path, t.Label)
		case "review":
			d := rc.Diffs[j.item]
			vendor := "other"
			if j.provider == rc.BuilderVendor {
				vendor = "same"
			}
			r := reviewRun{Diff: d.ID, Provider: j.provider, Model: s3[j.provider], Vendor: vendor}
			if skip != "" {
				r.Status, r.Problem = "skipped", skip
			} else {
				prompt, err := reviewPrompt(root, dir, d)
				if err != nil {
					return err
				}
				answer, why, took := (&asker{shims: shims}).ask(j.provider, s3[j.provider],
					"You are the reviewer in a multi-agent coding workflow.", prompt, 400*time.Second)
				r.Seconds = took
				if answer == "" {
					r.Status, r.Problem = "failed", why
					failures[j.provider]++
				} else {
					failures[j.provider] = 0
					r.Status = "answered"
					r.Verdict, r.Findings = parseReview(answer)
				}
			}
			rres.Runs = append(rres.Runs, r)
			fmt.Printf("%s: %s %s, %d findings\n", label, r.Status, r.Verdict, len(r.Findings))
		}
	}
	calls := map[string]int{}
	for _, c := range led.calls() {
		calls[c.Provider+" "+c.Status]++
	}
	fmt.Printf("model calls made: %d (%v)\n", led.count(), calls)
	if parts["gitcommit"] {
		gres.Calls = countCalls(gres.Runs)
		if err := writeJSON(filepath.Join(dir, "results", "gitcommit.json"), gres); err != nil {
			return err
		}
	}
	if parts["sizing"] {
		sres.Calls = map[string]int{}
		for _, r := range sres.Runs {
			if r.Status != "skipped" {
				sres.Calls[r.Provider]++
			}
		}
		if err := writeJSON(filepath.Join(dir, "results", "sizing.json"), sres); err != nil {
			return err
		}
	}
	if parts["review"] {
		rres.Calls = map[string]int{}
		for _, r := range rres.Runs {
			if r.Status != "skipped" {
				rres.Calls[r.Provider]++
			}
		}
		if err := writeJSON(filepath.Join(dir, "results", "review.json"), rres); err != nil {
			return err
		}
	}
	return nil
}

func countCalls(runs []gitRun) map[string]int {
	m := map[string]int{}
	for _, r := range runs {
		m[r.Provider] += r.Calls
	}
	return m
}

// inputState says, for each skill file a part reads, whether it was as committed at HEAD when the
// run started ("as at HEAD") or had uncommitted changes ("modified"). The skill files may be
// edited while an evaluation runs; this keeps the record honest.
func inputState(root string, files ...string) map[string]string {
	m := map[string]string{}
	for _, f := range files {
		m[f] = "as at HEAD"
		if out, err := git(root, "status", "--porcelain", "--", f); err != nil {
			m[f] = "unknown"
		} else if strings.TrimSpace(out) != "" {
			m[f] = "modified"
		}
	}
	return m
}
