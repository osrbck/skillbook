package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// -- the case rule (see "How the gitcommit cases were chosen" in README.md) --------------------

type repoSpec struct {
	URL, Language, License string
}

var repos = []repoSpec{
	{"https://github.com/spf13/cobra", "Go", "Apache-2.0"},
	{"https://github.com/pallets/click", "Python", "BSD-3-Clause"},
	{"https://github.com/sindresorhus/ky", "TypeScript", "MIT"},
	{"https://github.com/BurntSushi/ripgrep", "Rust", "MIT OR Unlicense"},
	{"https://github.com/rack/rack", "Ruby", "MIT"},
	{"https://github.com/jqlang/jq", "C", "MIT"},
}

const (
	casesPerRepo  = 2
	cutoff        = "2026-12-01T00:00:00Z"
	maxScan       = 5000 // commits looked at per repository, newest first
	commitFiles   = 20
	commitLines   = 500
	runFilesMin   = 3
	runFilesMax   = 40
	runLinesMax   = 1500
	firstRunLen   = 2
	runLenChoices = 4 // k is 2, 3, 4, 5, 2, …
)

var botRx = regexp.MustCompile(`(?i)\[bot\]|dependabot|renovate|github-actions`)

// gitCase is one case: a pointer to the commits, never their content.
type gitCase struct {
	ID       string   `json:"id"`
	Repo     string   `json:"repo"`
	Language string   `json:"language"`
	License  string   `json:"license"`
	Base     string   `json:"base"`    // the parent of the first commit
	Commits  []string `json:"commits"` // oldest first
}

type commitInfo struct {
	SHA, Parents, Author, Email, Date, Subject string
	Files, Lines                               int
}

func qualifies(c commitInfo) bool {
	return !strings.Contains(c.Parents, " ") && c.Parents != "" && !botRx.MatchString(c.Author+" "+c.Email) &&
		!strings.HasPrefix(c.Subject, "Revert") && !strings.HasPrefix(c.Subject, "Merge") &&
		c.Files >= 1 && c.Files <= commitFiles && c.Lines <= commitLines
}

// history reads the newest commits of the default branch before the cutoff, with their size.
func history(mirror string) ([]commitInfo, error) {
	raw, err := git(mirror, "log", "--date-order", "--before="+cutoff, "-n", strconv.Itoa(maxScan), "--numstat",
		"--format=%x00%H%x1f%P%x1f%an%x1f%ae%x1f%cI%x1f%s", "HEAD")
	if err != nil {
		return nil, err
	}
	var out []commitInfo
	for _, rec := range strings.Split(raw, "\x00")[1:] {
		head, stat, _ := strings.Cut(rec, "\n")
		f := strings.Split(head, "\x1f")
		if len(f) < 6 {
			continue
		}
		c := commitInfo{SHA: f[0], Parents: f[1], Author: f[2], Email: f[3], Date: f[4], Subject: f[5]}
		for _, ln := range strings.Split(stat, "\n") {
			parts := strings.SplitN(ln, "\t", 3)
			if len(parts) != 3 {
				continue
			}
			c.Files++
			a, _ := strconv.Atoi(parts[0]) // "-" for a binary file counts as 0
			d, _ := strconv.Atoi(parts[1])
			c.Lines += a + d
		}
		out = append(out, c)
	}
	return out, nil
}

// netSize is the number of files and changed lines between two commits.
func netSize(mirror, base, tip string) (int, int, error) {
	raw, err := git(mirror, "diff", "-M", "--numstat", base, tip)
	if err != nil {
		return 0, 0, err
	}
	files, lines := 0, 0
	for _, ln := range strings.Split(strings.TrimSpace(raw), "\n") {
		parts := strings.SplitN(ln, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		files++
		a, _ := strconv.Atoi(parts[0])
		d, _ := strconv.Atoi(parts[1])
		lines += a + d
	}
	return files, lines, nil
}

func mirrorPath(work, url string) string {
	return filepath.Join(work, "mirrors", strings.ReplaceAll(strings.TrimPrefix(url, "https://github.com/"), "/", "__")+".git")
}

// ensureMirror clones a repository bare (all history, no working tree), once.
func ensureMirror(work, url string) (string, error) {
	dir := mirrorPath(work, url)
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		return dir, nil
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	fmt.Fprintln(os.Stderr, "cloning", url)
	_, err := git(filepath.Dir(dir), "clone", "--quiet", "--bare", "--single-branch", url, dir)
	return dir, err
}

func selectCases(work string) ([]gitCase, []string, error) {
	var cases []gitCase
	var notes []string
	for _, r := range repos {
		mirror, err := ensureMirror(work, r.URL)
		if err != nil {
			return nil, nil, err
		}
		commits, err := history(mirror)
		if err != nil {
			return nil, nil, err
		}
		bySHA := map[string]commitInfo{}
		for _, c := range commits {
			bySHA[c.SHA] = c
		}
		used := map[string]bool{}
		found := 0
		for _, tip := range commits {
			if found == casesPerRepo {
				break
			}
			k := firstRunLen + len(cases)%runLenChoices
			chain := []commitInfo{}
			for c, ok := tip, true; ok && len(chain) < k; c, ok = bySHA[c.Parents] {
				if used[c.SHA] || !qualifies(c) {
					break
				}
				chain = append(chain, c)
			}
			if len(chain) < k {
				continue
			}
			base := chain[k-1].Parents
			files, lines, err := netSize(mirror, base, tip.SHA)
			if err != nil {
				return nil, nil, err
			}
			if files < runFilesMin || files > runFilesMax || lines > runLinesMax {
				continue
			}
			gc := gitCase{Repo: r.URL, Language: r.Language, License: r.License, Base: base}
			for i := k - 1; i >= 0; i-- {
				gc.Commits = append(gc.Commits, chain[i].SHA)
				used[chain[i].SHA] = true
			}
			gc.ID = fmt.Sprintf("%s-%d", strings.ToLower(r.Language), found+1)
			cases = append(cases, gc)
			found++
		}
		if found < casesPerRepo {
			notes = append(notes, fmt.Sprintf("%s: only %d qualifying runs in the newest %d commits", r.URL, found, maxScan))
		}
	}
	return cases, notes, nil
}

func cmdSelect(args []string) error {
	fs := flag.NewFlagSet("select", flag.ContinueOnError)
	work := fs.String("work", filepath.Join(os.TempDir(), "skillbook-eval"), "")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir, err := evalDir()
	if err != nil {
		return err
	}
	cases, notes, err := selectCases(*work)
	if err != nil {
		return err
	}
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "note:", n)
	}
	out := filepath.Join(dir, "cases", "gitcommit.json")
	if err := writeJSON(out, map[string]any{"rule": "see eval/README.md, How the gitcommit cases were chosen",
		"cutoff": cutoff, "notes": notes, "cases": cases}); err != nil {
		return err
	}
	fmt.Printf("%d cases written to %s\n", len(cases), out)
	return nil
}

// -- truth ---------------------------------------------------------------------------------------

// numstatZ parses `git diff-tree -r -M --numstat -z`: added, deleted, path (old and new path for
// a rename).
func numstatZ(raw string) (lines map[string]int, renames map[string]string) {
	lines, renames = map[string]int{}, map[string]string{}
	parts := strings.Split(raw, "\x00")
	for i := 0; i < len(parts); i++ {
		head := parts[i]
		fields := strings.SplitN(head, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		a, _ := strconv.Atoi(fields[0])
		d, _ := strconv.Atoi(fields[1])
		p := fields[2]
		if p == "" && i+2 < len(parts) { // a rename: the two paths follow
			from, to := parts[i+1], parts[i+2]
			renames[from] = to
			p = to
			i += 2
		}
		lines[p] += a + d
	}
	return lines, renames
}

type caseTruth struct {
	Files      []string       `json:"files"` // the files of the squashed change
	Owner      map[string]int `json:"owner"` // file → original commit (index, oldest first)
	Single     []string       `json:"single_owner"`
	MultiCount int            `json:"multi_touched"`
	Groups     int            `json:"groups"` // original commits that own at least one file
}

func truthFor(mirror string, c gitCase) (caseTruth, error) {
	raw, err := git(mirror, "diff", "-M", "--name-only", "-z", c.Base, c.Commits[len(c.Commits)-1])
	if err != nil {
		return caseTruth{}, err
	}
	net := map[string]bool{}
	var files []string
	for _, f := range strings.Split(raw, "\x00") {
		if f != "" {
			net[f] = true
			files = append(files, f)
		}
	}
	sort.Strings(files)
	perCommit := make([]map[string]int, len(c.Commits))
	renames := make([]map[string]string, len(c.Commits))
	for i, sha := range c.Commits {
		raw, err := git(mirror, "diff-tree", "-r", "-M", "--no-commit-id", "--numstat", "-z", sha)
		if err != nil {
			return caseTruth{}, err
		}
		perCommit[i], renames[i] = numstatZ(raw)
	}
	touches := map[string][]touch{}
	for i := range c.Commits {
		for p, n := range perCommit[i] {
			final := resolveRenames(p, renames, i+1)
			if net[final] {
				touches[final] = append(touches[final], touch{Commit: i, Lines: n})
			} else if net[p] {
				touches[p] = append(touches[p], touch{Commit: i, Lines: n})
			}
		}
		for from := range renames[i] { // a deleted old name of a net rename
			if net[from] {
				touches[from] = append(touches[from], touch{Commit: i, Lines: 0})
			}
		}
	}
	owner, single := truthOf(touches)
	t := caseTruth{Files: []string{}, Owner: owner, Single: single}
	for _, f := range files {
		if _, ok := owner[f]; ok {
			t.Files = append(t.Files, f)
		}
	}
	t.MultiCount = len(t.Files) - len(single)
	t.Groups = groupCount(owner, t.Files)
	return t, nil
}

// -- running the helper ---------------------------------------------------------------------------

// prepare makes a throwaway clone with HEAD at the base and the working tree at the last commit
// of the run, and no remote.
func prepare(work, mirror string, c gitCase) (string, error) {
	dir := filepath.Join(work, "trees", c.ID)
	os.RemoveAll(dir)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return "", err
	}
	tip := c.Commits[len(c.Commits)-1]
	steps := [][]string{
		{"clone", "--quiet", "--shared", "--no-checkout", mirror, dir},
	}
	for _, s := range steps {
		if _, err := git(filepath.Dir(dir), s...); err != nil {
			return "", err
		}
	}
	for _, s := range [][]string{
		{"remote", "remove", "origin"},
		{"-c", "advice.detachedHead=false", "checkout", "--quiet", "-B", "eval", tip},
		{"reset", "--quiet", c.Base}, // HEAD and index at the base, the files as at the tip
	} {
		if _, err := git(dir, s...); err != nil {
			return "", err
		}
	}
	if out, _ := git(dir, "remote"); strings.TrimSpace(out) != "" {
		return "", fmt.Errorf("%s still has a remote", dir)
	}
	return dir, nil
}

type gitRun struct {
	Case     string     `json:"case"`
	Provider string     `json:"provider"`
	Rep      int        `json:"rep"`
	Model    string     `json:"model,omitempty"`
	Status   string     `json:"status"` // plan, need-plan, skipped, error
	Problem  string     `json:"problem,omitempty"`
	Calls    int        `json:"calls"`
	Seconds  float64    `json:"seconds"`
	Groups   [][]string `json:"groups,omitempty"`
	Subjects []string   `json:"subjects,omitempty"`
	Merged   int        `json:"merged,omitempty"` // commits the helper merged after the model's plan
	LeftOut  string     `json:"left_out,omitempty"`
}

var leftOutRx = regexp.MustCompile(`(?m)^Left out: .*$`)

func runHelper(binary, tree, provider string, env []string, led *ledger) gitRun {
	r := gitRun{Provider: provider}
	before := led.count()
	start := time.Now()
	cmd := exec.Command(binary, "gitcommit", "--repo", tree, "run", "--in", provider, "--dry-run", "--json", "--timeout", "150")
	cmd.Dir = tree
	cmd.Env = env
	out, err := cmd.Output()
	r.Seconds = float64(time.Since(start).Milliseconds()) / 1000
	r.Calls = led.count() - before
	var data struct {
		Status   string `json:"status"`
		Model    string `json:"model"`
		Problems []string
		Brief    string `json:"brief"`
		Report   string `json:"report"`
		Text     string `json:"text"`
		Plan     []struct {
			Subject string   `json:"subject"`
			Paths   []string `json:"paths"`
			Merged  int      `json:"merged"`
		} `json:"plan"`
	}
	if jerr := json.Unmarshal(out, &data); jerr != nil {
		r.Status = "error"
		r.Problem = fmt.Sprint(err, jerr)
		return r
	}
	if data.Brief != "" {
		os.Remove(data.Brief)
	}
	r.Model = data.Model
	r.Status = data.Status
	if r.Status == "" {
		r.Status = "error"
	}
	if len(data.Problems) > 0 {
		r.Problem = cutRunes(strings.Join(data.Problems, "; "), 300)
	} else if data.Status != "plan" {
		r.Problem = cutRunes(data.Report+data.Text, 300)
	}
	for _, c := range data.Plan {
		r.Groups = append(r.Groups, c.Paths)
		r.Subjects = append(r.Subjects, c.Subject)
		if c.Merged > 1 {
			r.Merged += c.Merged - 1
		}
	}
	r.LeftOut = leftOutRx.FindString(data.Report)
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		r.Status, r.Problem = "error", err.Error()
	}
	return r
}

func cutRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
