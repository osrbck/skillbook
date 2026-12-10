package gitcommit

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	conventional = regexp.MustCompile(`^(?P<type>[a-z]+)(\((?P<scope>[^()\s][^()]*)\))?(?P<bang>!)?: (?P<desc>\S.*)$`)
	gitmoji      = regexp.MustCompile(`^(:[a-z0-9_+-]+:|[\x{2600}-\x{27BF}\x{1F000}-\x{1FAFF}])`)
	ticket       = regexp.MustCompile(`^\[?([A-Z][A-Z0-9]{1,9}-\d+|#\d+)\]?[:\s]`)
	branchKey    = regexp.MustCompile(`(?:^|[^A-Za-z0-9])([A-Z][A-Z0-9]{1,9}-\d+)(?:[^A-Za-z0-9]|$)`)
	signoff      = regexp.MustCompile(`(?i)^\s*signed-off-by\s*:\s*(.*)$`)
	trailer      = regexp.MustCompile(`^[A-Za-z-]+: \S`)

	conventionalTypes = set("feat", "fix", "docs", "style", "refactor", "perf", "test", "build", "ci", "chore", "revert")
)

// conv is a subject read as Conventional Commits: `type(scope)!: desc`.
type conv struct{ Type, Scope, Bang, Desc string }

func parseConventional(subject string) *conv {
	m := conventional.FindStringSubmatch(subject)
	if m == nil {
		return nil
	}
	at := conventional.SubexpIndex
	return &conv{m[at("type")], m[at("scope")], m[at("bang")], m[at("desc")]}
}

// Style is how a repository writes commit messages, learned from its recent history.
type Style struct {
	CommitsRead    int
	Convention     string // conventional, gitmoji, ticket-prefix, plain, none
	Examples       []string
	BranchIssueKey string
	Note           string
	Types, Scopes  []string
	ScopeShare     float64
	FirstLetter    string
	MedianSubject  int
	TicketShare    float64
	BodyShare      float64
	Signoff        bool
	studied        bool // false when there was too little history to follow
}

func (s Style) json() M {
	m := M{"commits_read": s.CommitsRead, "convention": s.Convention, "examples": s.Examples}
	if s.BranchIssueKey != "" {
		m["branch_issue_key"] = s.BranchIssueKey
	}
	if !s.studied {
		m["note"] = s.Note
		return m
	}
	if s.Convention == "conventional" {
		m["types"], m["scopes"], m["scope_share"] = s.Types, s.Scopes, s.ScopeShare
	}
	if s.FirstLetter != "" {
		m["first_letter"] = s.FirstLetter
	}
	m["median_subject_length"], m["ticket_share"] = s.MedianSubject, s.TicketShare
	m["body_share"], m["signoff"] = s.BodyShare, s.Signoff
	return m
}

// mostCommon orders items by how often they occur, the first seen first among equals.
func mostCommon(items []string) []string {
	count, order := map[string]int{}, []string{}
	for _, i := range items {
		if count[i] == 0 {
			order = append(order, i)
		}
		count[i]++
	}
	sort.SliceStable(order, func(a, b int) bool { return count[order[a]] > count[order[b]] })
	return order
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// prose is true when a commit body has text of its own, not only trailers.
func prose(body string) bool {
	for _, ln := range splitLines(body) {
		if strings.TrimSpace(ln) != "" && !trailer.MatchString(ln) {
			return true
		}
	}
	return false
}

func studyStyle(repo, branch string) Style {
	code, raw, _ := git(repo, "log", "-n", strconv.Itoa(historyRead), "--no-merges", "--format=%s%x1f%b%x1e")
	type commit struct{ subject, body string }
	var commits []commit
	var subjects []string
	if code == 0 {
		for _, c := range strings.Split(raw, "\x1e") {
			if strings.TrimSpace(c) == "" {
				continue
			}
			subject, body, _ := strings.Cut(strings.Trim(c, "\n"), "\x1f")
			commits = append(commits, commit{subject, body})
			if s := strings.TrimSpace(subject); s != "" {
				subjects = append(subjects, s)
			}
		}
	}
	n := len(subjects)
	// the newest subjects, verbatim: the model reads the format and the language from them
	st := Style{CommitsRead: n, Convention: "none", Examples: []string{}}
	for _, s := range subjects[:min(n, 10)] {
		st.Examples = append(st.Examples, cut(s, 100))
	}
	if m := branchKey.FindStringSubmatch(branch); m != nil {
		st.BranchIssueKey = m[1]
	}
	if n < 3 {
		st.Note = "too little history to follow: use Conventional Commits"
		return st
	}
	st.studied = true
	var convs []*conv
	emoji, tickets := 0, 0
	for _, s := range subjects {
		if c := parseConventional(s); c != nil && conventionalTypes[c.Type] {
			convs = append(convs, c)
		}
		if gitmoji.MatchString(s) {
			emoji++
		}
		if ticket.MatchString(s) {
			tickets++
		}
	}
	var starts []rune
	first := func(s string) rune { r, _ := utf8.DecodeRuneInString(s); return r }
	switch {
	case float64(len(convs))/float64(n) >= 0.6:
		st.Convention = "conventional"
		var types, scopes []string
		for _, c := range convs {
			types = append(types, c.Type)
			if c.Scope != "" {
				scopes = append(scopes, c.Scope)
			}
			starts = append(starts, first(c.Desc))
		}
		st.Types = mostCommon(types)
		st.Scopes = mostCommon(scopes)
		st.Scopes = st.Scopes[:min(len(st.Scopes), 10)]
		st.ScopeShare = round2(float64(len(scopes)) / float64(len(convs)))
	case float64(emoji)/float64(n) >= 0.6:
		st.Convention = "gitmoji"
	case float64(tickets)/float64(n) >= 0.6:
		st.Convention = "ticket-prefix"
	default:
		st.Convention = "plain"
		for _, s := range subjects {
			starts = append(starts, first(s))
		}
	}
	letters, upper := 0, 0
	for _, r := range starts {
		if unicode.IsLetter(r) {
			letters++
			if unicode.IsUpper(r) {
				upper++
			}
		}
	}
	if letters > 0 {
		st.FirstLetter = "lower"
		if upper*2 > letters {
			st.FirstLetter = "upper"
		}
	}
	lengths := make([]int, n)
	for i, s := range subjects {
		lengths[i] = runeLen(s)
	}
	sort.Ints(lengths)
	st.MedianSubject = lengths[n/2]
	st.TicketShare = round2(float64(tickets) / float64(n))
	bodies, signed := 0, 0
	for _, c := range commits {
		if prose(c.body) {
			bodies++
		}
		for _, ln := range splitLines(c.body) {
			if signoff.MatchString(ln) {
				signed++
				break
			}
		}
	}
	st.BodyShare = round2(float64(bodies) / float64(n))
	st.Signoff = float64(signed)/float64(n) >= 0.5
	return st
}

// Recent is one of the last commits on this branch with the files it touched.
type Recent struct {
	Sha          string   `json:"sha"`
	Subject      string   `json:"subject"`
	Date         string   `json:"date"`
	Pushed       bool     `json:"pushed"` // false for a commit no remote has
	Files        []string `json:"files"`
	FilesOmitted int      `json:"files_omitted,omitempty"`
}

// recent lists the last commits, newest first: what the new commits continue, and what is
// already recorded.
func recent(repo string, count int) []Recent {
	rows := []Recent{}
	code, raw, _ := git(repo, "-c", "core.quotePath=false", "log", "-n", strconv.Itoa(count), "--no-renames",
		"--name-only", "--format=%x1e%H%x1f%s%x1f%cI")
	if code != 0 {
		return rows
	}
	local := set(strings.Fields(out(repo, "rev-list", "-n", "200", "HEAD", "--not", "--remotes"))...)
	for _, chunk := range strings.Split(raw, "\x1e") {
		headLine, rest, _ := strings.Cut(chunk, "\n")
		f := strings.Split(headLine, "\x1f")
		if len(f) != 3 {
			continue
		}
		files := []string{}
		for _, ln := range splitLines(rest) {
			if strings.TrimSpace(ln) != "" {
				files = append(files, ln)
			}
		}
		row := Recent{Sha: cut(f[0], 8), Subject: cut(f[1], 100), Date: cut(f[2], 10), Pushed: !local[f[0]],
			Files: files[:min(len(files), 8)]}
		if len(files) > 8 {
			row.FilesOmitted = len(files) - 8
		}
		rows = append(rows, row)
	}
	return rows
}

// tooling lists what runs or judges a commit in this repository. Informational: nothing is
// bypassed.
func tooling(repo string) M {
	var lint any
	for _, n := range []string{"commitlint.config.js", "commitlint.config.cjs", "commitlint.config.mjs",
		"commitlint.config.ts", ".commitlintrc", ".commitlintrc.json", ".commitlintrc.yml", ".commitlintrc.yaml",
		".commitlintrc.js", ".commitlintrc.cjs"} {
		if isFile(filepath.Join(repo, n)) {
			lint = n
			break
		}
	}
	if lint == nil {
		if data, err := os.ReadFile(filepath.Join(repo, "package.json")); err == nil {
			var pkg map[string]json.RawMessage
			if json.Unmarshal(data, &pkg) == nil {
				if _, has := pkg["commitlint"]; has {
					lint = "package.json"
				}
			}
		}
	}
	hooks := []string{}
	if dir := out(repo, "rev-parse", "--git-path", "hooks"); dir != "" {
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(repo, dir)
		}
		for _, h := range []string{"pre-commit", "prepare-commit-msg", "commit-msg", "pre-push"} {
			if isExecutable(filepath.Join(dir, h)) {
				hooks = append(hooks, h)
			}
		}
	}
	managers := []string{}
	for _, m := range [][2]string{{"husky", ".husky"}, {"lefthook", "lefthook.yml"}, {"lefthook", ".lefthook.yml"},
		{"pre-commit", ".pre-commit-config.yaml"}} {
		_, err := os.Stat(filepath.Join(repo, m[1]))
		if err == nil && (len(managers) == 0 || managers[len(managers)-1] != m[0]) {
			managers = append(managers, m[0])
		}
	}
	return M{"commitlint": lint, "hooks": hooks, "hook_managers": managers,
		"gitignore": isFile(filepath.Join(repo, ".gitignore"))}
}

// -- messages --------------------------------------------------------------------------------

// Lines that credit anyone or anything but the committer. A commit made by this skill never
// has one. The second rule is not applied to subjects: "docs: written by an AI team" is a
// subject somebody may well mean.
var attribution = []struct {
	rx   *regexp.Regexp
	what string
}{
	{regexp.MustCompile(`(?i)^\s*co-authored-by\s*:`), "a Co-authored-by trailer"},
	{regexp.MustCompile(`(?i)\b(generated|created|written|authored|made|produced)\s+(with|by|using)\b.{0,40}` +
		`\b(claude|codex|copilot|cursor|gemini|chatgpt|gpt|anthropic|openai|kiro|antigravity|` +
		`aider|windsurf|devin|ai|llm|an? (ai|agent|assistant))\b`), "an AI attribution line"},
	{regexp.MustCompile(`noreply@anthropic\.com|\x{1F916}`), "an AI attribution line"},
}

// messageProblems is the one place a commit message is judged, so `commit` and `check` agree.
func messageProblems(subject, body string, w *who) []string {
	problems := []string{}
	if strings.TrimSpace(subject) == "" {
		problems = append(problems, "the subject is empty")
	}
	if strings.Contains(strings.TrimSpace(subject), "\n") {
		problems = append(problems, "the subject has more than one line")
	}
	if n := runeLen(subject); n > subjectMax {
		problems = append(problems, fmt.Sprintf("the subject is %d characters (limit %d, aim for 50)", n, subjectMax))
	}
	if strings.HasSuffix(strings.TrimRightFunc(subject, unicode.IsSpace), ".") {
		problems = append(problems, "the subject ends with a period")
	}
	var lines []string
	for _, ln := range splitLines(body) {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) > bodyMaxLines {
		problems = append(problems, fmt.Sprintf("the body is %d lines (limit %d): say only what the subject cannot",
			len(lines), bodyMaxLines))
	}
	for _, ln := range lines {
		if n := runeLen(ln); n > bodyLineMax && !strings.Contains(ln, "://") {
			problems = append(problems, fmt.Sprintf("a body line is %d characters (limit %d)", n, bodyLineMax))
			break
		}
	}
	for i, ln := range append([]string{subject}, lines...) {
		hit := ""
		for r, rule := range attribution {
			if (i == 0 && r == 1) || !rule.rx.MatchString(ln) {
				continue
			}
			hit = rule.what
			break
		}
		if hit != "" {
			problems = append(problems, fmt.Sprintf("the message has %s: %s", hit, cut(strings.TrimSpace(ln), 80)))
			continue
		}
		if m := signoff.FindStringSubmatch(ln); m != nil && w != nil &&
			!strings.Contains(strings.ToLower(m[1]), strings.ToLower(w.Email)) {
			problems = append(problems, "the message is signed off by someone else: "+cut(strings.TrimSpace(m[1]), 80))
		}
	}
	return problems
}

type commitRecord struct {
	Sha, AuthorName, AuthorEmail, CommitterName, CommitterEmail, Subject, Body string
}

func commitProblems(c commitRecord, w *who) []string {
	problems := messageProblems(c.Subject, c.Body, w)
	if w == nil {
		return problems
	}
	for _, role := range [][3]string{{"author", c.AuthorName, c.AuthorEmail}, {"committer", c.CommitterName, c.CommitterEmail}} {
		if role[1] != w.Name || !strings.EqualFold(role[2], w.Email) {
			problems = append(problems, fmt.Sprintf("the %s is %s <%s>, not %s <%s>", role[0], role[1], role[2], w.Name, w.Email))
		}
	}
	return problems
}

func readCommits(repo string, revs ...string) ([]commitRecord, error) {
	args := append([]string{"log", "--format=%H%x1f%an%x1f%ae%x1f%cn%x1f%ce%x1f%s%x1f%b%x1e"}, revs...)
	code, raw, stderr := git(repo, args...)
	if code != 0 {
		why := "?"
		if lines := splitLines(strings.TrimSpace(stderr)); len(lines) > 0 {
			why = lines[len(lines)-1]
		}
		return nil, stop("bad-revision", "cannot read commits: "+why)
	}
	var commits []commitRecord
	for _, chunk := range strings.Split(raw, "\x1e") {
		f := strings.Split(strings.Trim(chunk, "\n"), "\x1f")
		if len(f) == 7 {
			commits = append(commits, commitRecord{f[0], f[1], f[2], f[3], f[4], f[5], strings.TrimSpace(f[6])})
		}
	}
	return commits, nil
}

// runCheck reports the problems in the commits made since `since` (a commit, or "root" for a
// repository that had none).
func runCheck(repo, since string) (M, error) {
	if out(repo, "rev-parse", "-q", "--verify", "HEAD") == "" {
		return M{"ok": true, "range": nil, "commits": []M{}}, nil
	}
	revs, label := "HEAD", "every commit on this branch"
	switch since {
	case "", "root", "none", "null":
	default:
		revs, label = since+"..HEAD", cut(since, 12)+"..HEAD"
	}
	commits, err := readCommits(repo, revs)
	if err != nil {
		return nil, err
	}
	w := identity(repo)
	rows, ok := []M{}, true
	for _, c := range commits {
		problems := commitProblems(c, w)
		ok = ok && len(problems) == 0
		rows = append(rows, M{"sha": cut(c.Sha, 8), "subject": c.Subject, "problems": problems})
	}
	return M{"ok": ok, "range": label, "commits": rows}, nil
}
