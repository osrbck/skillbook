package gitcommit

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	notSource = regexp.MustCompile(`(^|/)(package-lock\.json|npm-shrinkwrap\.json|yarn\.lock|pnpm-lock\.yaml|bun\.lockb?|` +
		`Cargo\.lock|poetry\.lock|uv\.lock|Pipfile\.lock|go\.sum|composer\.lock|Gemfile\.lock|flake\.lock)$|\.lock$|` +
		`\.min\.(js|css)$|\.map$|\.snap$|(^|/)(dist|build|vendor|__snapshots__)/`)
	diffPath = []*regexp.Regexp{regexp.MustCompile(`(?m)^rename to (.+)$`), regexp.MustCompile(`(?m)^\+\+\+ b/(.+)$`),
		regexp.MustCompile(`(?m)^--- a/(.+)$`), regexp.MustCompile(`(?m)^diff --git a/.+ b/(.+)$`)}
	wordRx    = regexp.MustCompile(`[\p{L}\p{N}_]+`)
	codeFence = regexp.MustCompile("```[a-zA-Z]*")
)

const (
	diffChars    = 60000 // how much diff the model is shown in total
	fileCharsMin = 1500  // per file: at least
	fileCharsMax = 8000  // per file: at most
)

// Unit is one path that can go into a commit; a renamed file is one unit that also carries its
// old path.
type Unit struct{ Path, From, Change string }

// LeftOut is a path that was kept out of the commits, and why.
type LeftOut struct {
	Path string `json:"path"`
	Why  string `json:"why"`
}

// units returns the units, what was left out, and the diff. Flagged paths are left out here,
// before anything is shown to a model, so a secret never leaves the machine.
func units(repo, headRev string, staged bool, include []string) ([]Unit, []LeftOut, string, error) {
	entries, flags, err := changes(repo, headRev != "")
	if err != nil {
		return nil, nil, "", err
	}
	left, flagged := []LeftOut{}, map[string]bool{}
	for _, f := range flags {
		p, kept := strings.TrimRight(f.Path, "/"), false
		for _, inc := range include {
			inc = strings.TrimRight(inc, "/")
			kept = kept || p == inc || strings.HasPrefix(f.Path, inc+"/")
		}
		if kept {
			continue
		}
		flagged[f.Path] = true
		why := map[string]string{"secret": "looks like it holds a " + f.Detail, "sensitive-file": "credentials file",
			"conflict-marker": "unresolved merge marker", "large": "large file (" + f.Detail + ")",
			"junk": "belongs in .gitignore"}[f.Kind]
		left = append(left, LeftOut{f.Path, why})
	}
	var base []string
	if headRev != "" {
		base = []string{headRev}
	}
	var env map[string]string
	if !staged {
		var paths []string
		for _, e := range entries {
			if flagged[e.Path] || e.Change == "conflict" {
				continue
			}
			if strings.HasSuffix(e.Path, "/") { // an untracked folder: its files, minus the flagged ones
				for _, f := range zList(repo, "ls-files", "--others", "--exclude-standard", "-z", "--", e.Path) {
					if !flagged[f] && !isJunk(f) {
						paths = append(paths, f)
					}
				}
				continue
			}
			paths = append(paths, e.Path)
			if e.From != nil {
				paths = append(paths, *e.From)
			}
		}
		// A scratch index holds exactly these paths, so one diff shows everything (new files and
		// renames too) while the real index stays as the user left it.
		scratch, err := os.CreateTemp("", "gitcommit-index-")
		if err != nil {
			return nil, nil, "", stop("git-failed", "git could not read the changes", "output", err.Error())
		}
		scratch.Close()
		os.Remove(scratch.Name())
		defer os.Remove(scratch.Name())
		defer os.Remove(scratch.Name() + ".lock")
		env = map[string]string{"GIT_INDEX_FILE": scratch.Name()}
		if headRev != "" {
			gitWith(repo, gitOpt{env: env}, "read-tree", headRev)
		}
		if code, stderr := stage(repo, paths, env); code != 0 {
			return nil, nil, "", stop("git-failed", "git could not read the changes", "output", tail(strings.TrimSpace(stderr), 500))
		}
	}
	_, raw, _ := gitWith(repo, gitOpt{env: env}, append([]string{"diff", "--cached", "-M", "--name-status", "-z"}, base...)...)
	parts := strings.Split(raw, "\x00")
	found := []Unit{}
	for i := 0; i < len(parts)-1; {
		st := parts[i]
		if st == "" {
			break
		}
		u := Unit{Change: st[:1]}
		if st[0] == 'R' || st[0] == 'C' {
			if i+2 >= len(parts) {
				break
			}
			u.Path = parts[i+2]
			if st[0] == 'R' {
				u.From = parts[i+1]
			}
			i += 3
		} else {
			u.Path = parts[i+1]
			i += 2
		}
		if staged || !flagged[u.Path] {
			found = append(found, u)
		}
	}
	code, diff, _ := gitWith(repo, gitOpt{env: env, timeout: 120 * time.Second},
		append([]string{"-c", "core.quotePath=false", "diff", "--cached", "-M", "-U2", "--no-color", "--no-ext-diff",
			"--src-prefix=a/", "--dst-prefix=b/"}, base...)...)
	if code != 0 {
		diff = ""
	}
	return found, left, diff, nil
}

// splitDiff returns {path: its part of the diff} (the new path for a rename).
func splitDiff(diff string) map[string]string {
	result := map[string]string{}
	const mark = "diff --git "
	var starts []int
	for at := 0; at < len(diff); {
		if strings.HasPrefix(diff[at:], mark) {
			starts = append(starts, at)
		}
		next := strings.IndexByte(diff[at:], '\n')
		if next < 0 {
			break
		}
		at += next + 1
	}
	for i, start := range starts {
		end := len(diff)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		chunk := diff[start:end]
		for _, rx := range diffPath {
			if m := rx.FindStringSubmatch(chunk); m != nil {
				result[strings.TrimSpace(m[1])] = chunk
				break
			}
		}
	}
	return result
}

func changedLines(diff string) int {
	n := 0
	for _, ln := range splitLines(diff) {
		if (strings.HasPrefix(ln, "+") || strings.HasPrefix(ln, "-")) &&
			!strings.HasPrefix(ln, "+++ ") && !strings.HasPrefix(ln, "--- ") {
			n++
		}
	}
	return n
}

// promptOpts is what the user said about this run, as far as the model needs to know it.
type promptOpts struct {
	Lang, Hint     string
	Single, Staged bool
}

// buildPrompt writes the one question the small model is asked. How work is grouped is said
// here once; what must hold every time is enforced in consolidate and resolvePlan.
func buildPrompt(found []Unit, diff string, st Style, history []Recent, o promptOpts, budget int) string {
	conv := st.Convention
	var format string
	switch conv {
	case "conventional":
		types, scopes, letter := strings.Join(st.Types, ", "), strings.Join(st.Scopes, ", "), st.FirstLetter
		if types == "" {
			types = "feat, fix, docs"
		}
		if scopes == "" {
			scopes = "none"
		}
		if letter == "" {
			letter = "lower"
		}
		format = fmt.Sprintf("Conventional Commits, as this history writes them: `type(scope): description`. Types in use: %s. "+
			"Scopes in use: %s. The description starts with a %s-case letter.", types, scopes, letter)
	case "gitmoji", "ticket-prefix":
		format = "the same shape as the HISTORY subjects (" + conv + ")."
	case "plain":
		letter := st.FirstLetter
		if letter == "" {
			letter = "upper"
		}
		format = "a plain sentence like the HISTORY subjects, starting with a " + letter + "-case letter."
	default:
		format = "Conventional Commits: `type(scope): description` with feat, fix, docs, refactor, perf, test, build, " +
			"ci, chore, style or revert; a scope only for an obvious module name; lower-case description."
	}
	lang := "Write in English."
	if o.Lang != "" {
		lang = "Write in " + o.Lang + "."
	} else if len(history) > 0 {
		lang = "Write in the language of the HISTORY subjects (Turkish history, Turkish subjects; English, English), with " +
			"the verb form they use. Keep types like feat/fix and code identifiers as they are."
	}
	files, changed := len(found), changedLines(diff)
	var size string
	switch {
	case files <= smallWork[0] && changed <= smallWork[1]:
		size = fmt.Sprintf("This is a small piece of work (%d files, %d lines): expect 1 commit; 2 or 3 only if it holds clearly "+
			"unrelated work.", files, changed)
	case files <= mediumWork[0] && changed <= mediumWork[1]:
		size = fmt.Sprintf("This is a medium piece of work (%d files, %d lines): usually 1 to 3 commits.", files, changed)
	default:
		size = fmt.Sprintf("This is a large piece of work (%d files, %d lines): usually 2 to 5 commits.", files, changed)
	}
	scoped := conv == "conventional" || conv == "none"
	sameWorkRule := "If two of your subjects would differ only in the scope or in a word or two, they are the same work: make " +
		"them one commit."
	if scoped {
		sameWorkRule += " Wrong: `chore(mail): move Go commands to the wrapper`, `chore(imap): move Go " +
			"commands to the wrapper`, `chore(support): move Go test to the wrapper`. Right: " +
			"`chore(mail, imap, support): move Go commands to the wrapper`."
	}
	rules := []string{
		"A commit is one piece of work as a reviewer would name it, not one folder and not one file. The same " +
			"change made in several modules (a tool switched, a rename, a migration, a setting applied everywhere) is " +
			"ONE commit, however many modules it touches.",
		"Start from one commit for everything. Split only where part of the work has another purpose that someone " +
			"would review or revert on its own: an unrelated fix, a separate feature, a dependency change. Tests, docs " +
			"and configuration that belong to a change go in its commit. When unsure, keep it together.",
		sameWorkRule,
		fmt.Sprintf("%s Never more than %d.", size, maxCommits),
		"Every path under CHANGES goes into exactly one commit, spelled exactly as listed. A file with two purposes " +
			"goes with its main one.",
		"Order the commits so that each one stands on its own.",
		fmt.Sprintf("Subject: %s About the effect, in a few words; aim for 50 characters, never more than %d; no period at the "+
			"end; no file lists.", format, subjectMax),
	}
	if scoped {
		rules = append(rules, "Scope: a commit inside one module carries that module. One that spans a few lists them, "+
			"`type(a, b, c): ...`, while the subject still fits; otherwise their common parent, or no scope.")
	}
	rules = append(rules, lang,
		"`body` is [] for almost every commit. Use at most 3 short lines only for a breaking change "+
			"(`BREAKING CHANGE: ...`), a reason nobody could guess, or a step to take after pulling.",
		"Never credit a tool, a model or a co-author, and never mention how the change was made.",
		"Continue the HISTORY: the same vocabulary and scopes; a correction of a recent commit is a new `fix`.")
	if o.Single || o.Staged {
		rules = append(rules, "Exactly one commit for everything.")
	}
	if st.BranchIssueKey != "" && st.TicketShare > 0 {
		rules = append(rules, "The issue key of this branch is "+st.BranchIssueKey+"; use it the way HISTORY does.")
	}
	if o.Hint != "" {
		rules = append(rules, "The user says about this work: "+cut(oneLine(o.Hint), 400))
	}

	parts := splitDiff(diff)
	if n, err := strconv.Atoi(os.Getenv("GITCOMMIT_DIFF_CHARS")); err == nil && n != 0 {
		budget = n
	}
	limit := max(fileCharsMin, min(fileCharsMax, budget/max(1, len(found))))
	shown := map[string]string{}
	bySize := append([]Unit(nil), found...)
	sort.SliceStable(bySize, func(a, b int) bool { return len(parts[bySize[a].Path]) < len(parts[bySize[b].Path]) })
	for _, u := range bySize { // the small files first, so that the budget shows as many as it can
		text := parts[u.Path]
		switch {
		case text == "":
		case notSource.MatchString(u.Path) || strings.Contains(text, "\nBinary files ") || strings.Contains(text, "GIT binary patch"):
			shown[u.Path] = "[lock, generated or binary file: content not shown]"
		case budget <= 0:
			shown[u.Path] = fmt.Sprintf("[not shown: %d lines]", strings.Count(text, "\n"))
		default:
			var kept []string
			for _, ln := range splitLines(text) {
				if !strings.HasPrefix(ln, "diff --git") && !strings.HasPrefix(ln, "index ") &&
					!strings.HasPrefix(ln, "--- ") && !strings.HasPrefix(ln, "+++ ") {
					kept = append(kept, ln)
				}
			}
			body := strings.Join(kept, "\n")
			if size := runeLen(body); size > limit {
				start := cut(body, limit)
				rest := body[len(start):]
				if i := strings.LastIndexByte(start, '\n'); i >= 0 {
					start = start[:i]
				}
				body = fmt.Sprintf("%s\n[… %d more lines]", start, strings.Count(rest, "\n"))
			}
			shown[u.Path] = body
			budget -= runeLen(body)
		}
	}
	kinds := map[string]string{"A": "new", "M": "changed", "D": "deleted", "R": "renamed", "C": "copied", "T": "changed"}
	lines := []string{"You write the git commits for the changes below. Answer with JSON only, no prose and no code fence:",
		`{"commits":[{"subject":"...","body":[],"paths":["..."]}]}`, "", "RULES"}
	for _, r := range rules {
		lines = append(lines, "- "+r)
	}
	lines = append(lines, "", "HISTORY (newest first)")
	for _, c := range history[:min(len(history), 8)] {
		files := strings.Join(c.Files[:min(len(c.Files), 4)], ", ")
		if len(c.Files) > 4 {
			files += " …"
		}
		lines = append(lines, fmt.Sprintf("%s  [%s]", c.Subject, files))
	}
	if len(history) == 0 {
		lines = append(lines, "(no commits yet)")
	}
	lines = append(lines, "", "CHANGES")
	for _, u := range found {
		kind, from := kinds[u.Change], ""
		if kind == "" {
			kind = "changed"
		}
		if u.From != "" {
			from = " from " + u.From
		}
		lines = append(lines, fmt.Sprintf("%s  (%s%s)", u.Path, kind, from))
	}
	lines = append(lines, "", "DIFF")
	for _, u := range found {
		content, ok := shown[u.Path]
		if !ok {
			content = "[no content change]"
		}
		lines = append(lines, "=== "+u.Path, content)
	}
	return strings.Join(lines, "\n") + "\n"
}

// -- one piece of work, one commit -------------------------------------------------------------

// PlanCommit is one commit of a plan, with the exact paths it holds.
type PlanCommit struct {
	Subject string   `json:"subject"`
	Body    string   `json:"body"`
	Paths   []string `json:"paths"`
	Merged  int      `json:"merged,omitempty"` // how many commits of the model's plan this one replaces
}

func words(text string) map[string]bool {
	return set(wordRx.FindAllString(strings.ToLower(text), -1)...)
}

// sameDescription: two descriptions that say the same thing: equal, or all but a word or two
// in common.
func sameDescription(a, b string) bool {
	wa, wb := words(a), words(b)
	if len(wa) == 0 || len(wb) == 0 {
		return false
	}
	shared := 0
	for w := range wa {
		if wb[w] {
			shared++
		}
	}
	if shared == len(wa) && shared == len(wb) {
		return true
	}
	return shared >= 3 && float64(shared)/float64(len(wa)+len(wb)-shared) >= sameWork
}

type planned struct {
	PlanCommit
	conv *conv
	desc string
}

// oneJob: the same words are the same job. Nearly the same words are the same job only when
// the two commits sit in different modules: `chore(imap): move Go commands to the wrapper` and
// `chore(support): move Go test to the wrapper` are one migration, while `feat(api): add the
// user endpoint` and `feat(api): add the order endpoint` are two features.
func oneJob(a, b planned) bool {
	wa, wb := words(a.desc), words(b.desc)
	if len(wa) == len(wb) {
		equal := true
		for w := range wa {
			equal = equal && wb[w]
		}
		if equal {
			return true
		}
	}
	if a.conv == nil || b.conv == nil || a.conv.Type != b.conv.Type {
		return false
	}
	return a.conv.Scope != "" && b.conv.Scope != "" && a.conv.Scope != b.conv.Scope && sameDescription(a.desc, b.desc)
}

func unique(items []string) []string {
	seen, result := map[string]bool{}, []string{}
	for _, i := range items {
		if !seen[i] {
			seen[i] = true
			result = append(result, i)
		}
	}
	return result
}

// scopedSubject writes `type(a, b): desc` with every scope when that fits, else their parents,
// else no scope.
func scopedSubject(kind, bang string, scopes []string, desc string) string {
	var parents []string
	for _, s := range scopes {
		parent, _, _ := strings.Cut(s, "/")
		parents = append(parents, parent)
	}
	for _, candidate := range [][]string{scopes, unique(parents)} {
		if len(candidate) > 0 && len(candidate) <= maxScopes {
			subject := fmt.Sprintf("%s(%s)%s: %s", kind, strings.Join(candidate, ", "), bang, desc)
			if runeLen(subject) <= subjectMax {
				return subject
			}
		}
	}
	return kind + bang + ": " + desc
}

func bodyLines(group []planned) []string {
	var lines []string
	for _, c := range group {
		for _, ln := range splitLines(c.Body) {
			if strings.TrimSpace(ln) != "" {
				lines = append(lines, ln)
			}
		}
	}
	return unique(lines)
}

// consolidate merges commits that are one piece of work cut up by module. The model is told
// not to do this; a small model does it anyway, so the rule is enforced here. A merged commit
// keeps the place of its first part and the wording of its largest, and lists the scopes of
// all. It never merges two things a reviewer would want apart: when in doubt it leaves them.
func consolidate(commits []PlanCommit) []PlanCommit {
	var groups [][]planned
next:
	for _, commit := range commits {
		c := planned{PlanCommit: commit, conv: parseConventional(commit.Subject), desc: commit.Subject}
		if c.conv != nil {
			c.desc = c.conv.Desc
		}
		for i, g := range groups {
			first := g[0]
			if (c.conv == nil) != (first.conv == nil) || (c.conv != nil && c.conv.Bang != first.conv.Bang) {
				continue
			}
			same := false
			for _, other := range g {
				same = same || oneJob(c, other)
			}
			if !same || len(bodyLines(append(g[:len(g):len(g)], c))) > bodyMaxLines {
				continue
			}
			groups[i] = append(g, c)
			continue next
		}
		groups = append(groups, []planned{c})
	}
	result := []PlanCommit{}
	for _, g := range groups {
		if len(g) == 1 {
			result = append(result, g[0].PlanCommit)
			continue
		}
		lead := g[0]
		for _, c := range g[1:] {
			if len(c.Paths) > len(lead.Paths) {
				lead = c
			}
		}
		merged := PlanCommit{Subject: lead.Subject, Body: strings.Join(bodyLines(g), "\n"), Merged: len(g)}
		if lead.conv != nil {
			var scopes []string
			for _, c := range g {
				for _, s := range strings.Split(c.conv.Scope, ",") {
					if s = strings.TrimSpace(s); s != "" {
						scopes = append(scopes, s)
					}
				}
			}
			merged.Subject = scopedSubject(lead.conv.Type, lead.conv.Bang, unique(scopes), lead.desc)
		}
		for _, c := range g {
			merged.Paths = append(merged.Paths, c.Paths...)
		}
		result = append(result, merged)
	}
	return result
}

// -- the plan ----------------------------------------------------------------------------------

// parsePlan finds the plan in a model's answer, whatever it wrapped it in.
func parsePlan(text string) map[string]any {
	text = codeFence.ReplaceAllString(text, "")
	for at := 0; ; {
		i := strings.IndexByte(text[at:], '{')
		if i < 0 {
			return nil
		}
		at += i
		var data map[string]any
		if json.NewDecoder(strings.NewReader(text[at:])).Decode(&data) == nil {
			if _, ok := data["commits"].([]any); ok {
				return data
			}
		}
		at++
	}
}

func text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	}
	return fmt.Sprint(v)
}

// resolvePlan turns a plan into commits ready to make, each with the exact paths it holds, or
// says what is wrong with it.
func resolvePlan(plan map[string]any, found []Unit, w *who, one bool) ([]PlanCommit, []string) {
	if plan == nil {
		return nil, []string{"the answer was not the JSON object that was asked for"}
	}
	problems := []string{}
	taken := map[string]int{}
	commits := []PlanCommit{}
	items, _ := plan["commits"].([]any)
	for i, item := range items {
		n := i + 1
		c, ok := item.(map[string]any)
		if !ok {
			problems = append(problems, fmt.Sprintf("commit %d is not an object", n))
			continue
		}
		subject := strings.TrimSpace(text(c["subject"]))
		var lines []string
		switch b := c["body"].(type) {
		case nil:
		case []any:
			for _, x := range b {
				lines = append(lines, strings.TrimRight(text(x), " \t\r\n"))
			}
		default:
			lines = append(lines, strings.TrimRight(text(b), " \t\r\n"))
		}
		body := strings.TrimSpace(strings.Join(lines, "\n"))
		for _, msg := range messageProblems(subject, body, w) {
			problems = append(problems, fmt.Sprintf("commit %d (%s): %s", n, cut(subject, 40), msg))
		}
		var named []any
		switch p := c["paths"].(type) {
		case []any:
			named = p
		case string:
			named = []any{p}
		}
		commit := PlanCommit{Subject: subject, Body: body, Paths: []string{}}
		holds := false
		for _, raw := range named {
			p := strings.TrimPrefix(strings.TrimRight(strings.TrimSpace(text(raw)), "/"), "./")
			hit := false
			for _, u := range found {
				if !(p == "" || p == "." || p == "*" || u.Path == p || strings.HasPrefix(u.Path, p+"/") || (u.From != "" && u.From == p)) {
					continue
				}
				hit = true
				if owner, has := taken[u.Path]; has {
					if owner != n {
						problems = append(problems, fmt.Sprintf("%s is in commit %d and in commit %d", u.Path, owner, n))
					}
					continue
				}
				taken[u.Path], holds = n, true
				commit.Paths = append(commit.Paths, u.Path)
				if u.From != "" {
					commit.Paths = append(commit.Paths, u.From)
				}
			}
			if !hit {
				problems = append(problems, fmt.Sprintf("commit %d names a path that is not under CHANGES: %s", n, p))
			}
		}
		if !holds {
			problems = append(problems, fmt.Sprintf("commit %d holds no path", n))
		}
		commits = append(commits, commit)
	}
	var missing []string
	for _, u := range found {
		if _, has := taken[u.Path]; !has {
			missing = append(missing, u.Path)
		}
	}
	if len(missing) > 0 {
		problems = append(problems, "these paths are in no commit: "+strings.Join(missing[:min(len(missing), 20)], ", "))
	}
	if len(commits) == 0 {
		problems = append(problems, "the plan has no commits")
	}
	if len(problems) == 0 {
		commits = consolidate(commits)
	}
	if one && len(commits) != 1 {
		problems = append(problems, fmt.Sprintf("exactly one commit was asked for, the plan has %d", len(commits)))
	}
	return commits, problems
}
