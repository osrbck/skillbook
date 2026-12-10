package worklog

import (
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Raw sessions become a compact digest, grouped by project, that a model can summarise.

type sessionOut struct {
	Tool           string         `json:"tool"`
	ID             string         `json:"id"`
	Title          *string        `json:"title"`
	Start          string         `json:"start"`
	End            string         `json:"end"`
	ActiveMinutes  int            `json:"active_minutes"`
	Days           map[string]int `json:"days"`
	Branch         *string        `json:"branch"`
	Prompts        []string       `json:"prompts"`
	PromptsOmitted int            `json:"prompts_omitted"`
	Files          []string       `json:"files"`
	FilesOmitted   int            `json:"files_omitted"`
	Commands       []string       `json:"commands"`
	LastReply      *string        `json:"last_reply"`
	Subagents      int            `json:"subagents"`
	Subtasks       []string       `json:"subtasks"`
}

type projectOut struct {
	Name          string         `json:"name"`
	Root          string         `json:"root"`
	IsGit         bool           `json:"is_git"`
	ActiveMinutes int            `json:"active_minutes"`
	Days          map[string]int `json:"days"`
	First         string         `json:"first"`
	Last          string         `json:"last"`
	Tools         []string       `json:"tools"`
	Branches      []string       `json:"branches"`
	IssueKeys     []string       `json:"issue_keys"`
	Commits       []commit       `json:"commits"`
	Sessions      []sessionOut   `json:"sessions"`
}

type rangeOut struct {
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

type totals struct {
	ActiveMinutes int `json:"active_minutes"`
	Projects      int `json:"projects"`
	Sessions      int `json:"sessions"`
	Commits       int `json:"commits"`
	IdleThreshold int `json:"idle_minutes_threshold"`
}

type digest struct {
	Range       rangeOut     `json:"range"`
	Totals      totals       `json:"totals"`
	Projects    []projectOut `json:"projects"`
	Sources     []any        `json:"sources"`
	Version     string       `json:"version"`
	ConfigError string       `json:"config_error,omitempty"`
}

// activeMinutes adds up the gaps between events that are no longer than idle; every burst of
// activity is credited `burst` minutes on top.
func activeMinutes(events []time.Time, idle, burst int) int {
	if len(events) == 0 {
		return 0
	}
	ev := append([]time.Time(nil), events...)
	sort.Slice(ev, func(i, j int) bool { return ev[i].Before(ev[j]) })
	var total time.Duration
	bursts := 1
	for i := 1; i < len(ev); i++ {
		if gap := ev[i].Sub(ev[i-1]); gap <= time.Duration(idle)*time.Minute {
			total += gap
		} else {
			bursts++
		}
	}
	return int(math.RoundToEven(total.Seconds()/60)) + bursts*burst
}

func perDay(events []time.Time, idle, burst int) map[string]int {
	days := map[string][]time.Time{}
	for _, e := range events {
		day := e.Local().Format("2006-01-02")
		days[day] = append(days[day], e)
	}
	out := map[string]int{}
	for day, ev := range days {
		out[day] = activeMinutes(ev, idle, burst)
	}
	return out
}

// mergeSubagents folds subagent and workflow threads into their root session. When the root
// has no activity in range, the threads are folded into the first of them.
func mergeSubagents(sessions []*session) []*session {
	type key struct{ tool, id string }
	byKey, anchors := map[key]*session{}, map[key]*session{}
	for _, s := range sessions {
		byKey[key{s.tool, s.id}] = s
	}
	sort.SliceStable(sessions, func(i, j int) bool { return sessions[i].start().Before(sessions[j].start()) })
	var out []*session
	for _, s := range sessions {
		if s.parent == "" {
			out = append(out, s)
			continue
		}
		k := key{s.tool, s.parent}
		parent := byKey[k]
		if parent == nil {
			parent = anchors[k]
		}
		if parent == nil || parent == s {
			anchors[k] = s
			if s.title == "" {
				s.title = s.agent
			}
			s.addSubtask(s.agent)
			out = append(out, s)
			continue
		}
		parent.events = append(parent.events, s.events...)
		for _, f := range s.files {
			parent.addFile(f)
		}
		for _, c := range s.commands {
			parent.addCommand(c)
		}
		parent.addSubtask(s.agent)
		parent.subagents++
		if parent.lastReply == "" {
			parent.lastReply = s.lastReply
		}
	}
	return out
}

// ownQuestion: the session is a question a skillbook helper put to a small model. Those run in
// an empty folder made for the purpose (see provider.Ask) and are not the user's work.
func ownQuestion(cwd string) bool {
	name := filepath.Base(cwd)
	if !strings.HasPrefix(name, "skillbook-") && !strings.HasPrefix(name, "gitcommit-") {
		return false
	}
	parent := filepath.Dir(cwd)
	return parent == filepath.Clean(os.TempDir()) || parent == realPath(os.TempDir()) || parent == "/tmp"
}

func under(path, base string) bool {
	sep := string(os.PathSeparator)
	return path == base || strings.HasPrefix(path, strings.TrimRight(base, sep)+sep)
}

// rel writes a path the short way: relative to the project root, or from ~.
func rel(path, root, cwd string) string {
	if path == "" {
		return path
	}
	p := path
	if !filepath.IsAbs(p) && cwd != "" {
		p = filepath.Join(cwd, p)
	}
	if root != "" {
		// The root is a resolved path; a session may have recorded the same file through a
		// symlink (macOS: /var -> /private/var, or a linked project folder).
		for _, candidate := range []string{p, realPath(p)} {
			if under(candidate, root) {
				if r, err := filepath.Rel(root, candidate); err == nil {
					return r
				}
			}
		}
	}
	if home := homeDir(); home != "" && strings.HasPrefix(p, home+string(os.PathSeparator)) {
		return "~" + p[len(home):]
	}
	return p
}

var scratchDirs = []string{"/tmp/", "/var/folders/", "/private/tmp/", "/dev/"}

// scratch: a temporary file outside the project (/tmp/helper.mjs) is not project work.
func scratch(path, root, cwd string) bool {
	if path == "" {
		return true
	}
	for _, base := range []string{root, cwd} {
		if base != "" && under(path, base) {
			return false
		}
	}
	for _, dir := range scratchDirs {
		if strings.HasPrefix(path, dir) {
			return true
		}
	}
	return false
}

// glob matches a shell pattern in which * also crosses folder separators.
func glob(pattern, name string) bool {
	var re strings.Builder
	re.WriteString("(?s)^")
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*':
			re.WriteString(".*")
		case '?':
			re.WriteString(".")
		case '[':
			end := strings.IndexByte(pattern[i+1:], ']')
			if end <= 0 {
				re.WriteString(`\[`)
				continue
			}
			set := pattern[i+1 : i+1+end]
			if set[0] == '!' {
				set = "^" + set[1:]
			}
			re.WriteString("[" + strings.ReplaceAll(set, `\`, `\\`) + "]")
			i += end + 1
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	re.WriteString("$")
	compiled, err := regexp.Compile(re.String())
	return err == nil && compiled.MatchString(name)
}

func excluded(root, name string, patterns []string) bool {
	for _, p := range patterns {
		if glob(p, root) || glob(p, name) {
			return true
		}
	}
	return false
}

// issueKeys lists the issue keys in the texts, the most frequent first.
func issueKeys(texts []string, cfg config) []string {
	deny := map[string]bool{}
	for _, d := range cfg.IssueDenylist {
		deny[strings.ToUpper(d)] = true
	}
	count, order := map[string]int{}, []string{}
	for _, t := range texts {
		for _, k := range cfg.issues.FindAllString(t, -1) {
			if prefix, _, _ := strings.Cut(k, "-"); deny[strings.ToUpper(prefix)] {
				continue
			}
			if count[k] == 0 {
				order = append(order, k)
			}
			count[k]++
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return count[order[i]] > count[order[j]] })
	if len(order) > 20 {
		order = order[:20]
	}
	return order
}

func orNull(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func head(list []string, n int) []string {
	if n < 0 {
		n = 0
	}
	if len(list) > n {
		list = list[:n]
	}
	return append([]string{}, list...)
}

func unique(list []string) []string {
	sort.Strings(list)
	out := []string{}
	for i, item := range list {
		if i == 0 || item != list[i-1] {
			out = append(out, item)
		}
	}
	return out
}

func build(sessions []*session, start, end time.Time, cfg config, useGit bool, projectFilter string) digest {
	idle, burst := cfg.IdleMinutes, cfg.MinBurstMinutes
	var active []*session
	for _, s := range sessions {
		if len(s.events) > 0 {
			active = append(active, s)
		}
	}
	groups, order := map[string][]*session{}, []string{}
	for _, s := range mergeSubagents(active) {
		if !s.hasWork() || ownQuestion(s.cwd) {
			continue
		}
		root := ""
		if s.cwd != "" {
			if root = findRoot(s.cwd); root == "" {
				root = s.cwd
			}
		}
		if root == "" {
			root = "(unknown)"
		}
		if groups[root] == nil {
			order = append(order, root)
		}
		groups[root] = append(groups[root], s)
	}

	projects, all := []projectOut{}, []time.Time{}
	for _, root := range order {
		items := groups[root]
		name := filepath.Base(strings.TrimRight(root, string(os.PathSeparator)))
		if name == "" || name == "." {
			name = root
		}
		if excluded(root, name, cfg.ExcludeProjects) ||
			(projectFilter != "" && !strings.Contains(strings.ToLower(root), strings.ToLower(projectFilter))) {
			continue
		}
		isGit := root != "(unknown)" && findRoot(root) == root
		var events []time.Time
		for _, s := range items {
			events = append(events, s.events...)
		}
		all = append(all, events...)
		made := []commit{}
		if useGit && isGit {
			made = commits(root, start, end, cfg.GitAuthors)
		}

		gitRoot := ""
		if isGit {
			gitRoot = root
		}
		var tools, branches, texts []string
		sessionsOut := []sessionOut{}
		for _, s := range items {
			files := []string{}
			for _, f := range s.files {
				if !scratch(f, root, s.cwd) {
					files = append(files, rel(f, gitRoot, s.cwd))
				}
			}
			commands := []string{}
			for _, c := range s.commands {
				if notable.MatchString(c) && !strings.Contains(c, "<<") {
					commands = append(commands, cut(redact(c), 200))
				}
			}
			out := sessionOut{
				Tool: s.tool, ID: cut(s.id, 12), Start: minute(s.start()), End: minute(s.end()),
				ActiveMinutes: activeMinutes(s.events, idle, burst), Days: perDay(s.events, idle, burst),
				Branch: orNull(s.branch), Prompts: head(s.prompts, cfg.MaxPrompts),
				PromptsOmitted: max(0, len(s.prompts)-cfg.MaxPrompts),
				Files:          head(files, cfg.MaxFiles), FilesOmitted: max(0, len(files)-cfg.MaxFiles),
				Commands: head(commands, cfg.MaxCommands), Subagents: s.subagents, Subtasks: head(s.subtasks, 10),
			}
			if s.title != "" {
				out.Title = orNull(cleanPrompt(s.title, 120))
			}
			if s.lastReply != "" {
				out.LastReply = orNull(cleanPrompt(s.lastReply, 700))
			}
			sessionsOut = append(sessionsOut, out)
			tools = append(tools, s.tool)
			if s.branch != "" {
				branches = append(branches, s.branch)
			}
		}
		for _, s := range items {
			texts = append(texts, s.branch)
		}
		for _, s := range items {
			texts = append(texts, s.prompts...)
		}
		for _, s := range items {
			texts = append(texts, s.title)
		}
		for _, c := range made {
			texts = append(texts, c.Subject)
		}
		first, last := events[0], events[0]
		for _, e := range events {
			if e.Before(first) {
				first = e
			}
			if e.After(last) {
				last = e
			}
		}
		projects = append(projects, projectOut{
			Name: name, Root: rel(root, "", ""), IsGit: isGit,
			ActiveMinutes: activeMinutes(events, idle, burst), Days: perDay(events, idle, burst),
			First: minute(first), Last: minute(last), Tools: unique(tools), Branches: unique(branches),
			IssueKeys: issueKeys(texts, cfg), Commits: made, Sessions: sessionsOut,
		})
	}

	sort.SliceStable(projects, func(i, j int) bool { return projects[i].ActiveMinutes > projects[j].ActiveMinutes })
	sum := totals{ActiveMinutes: activeMinutes(all, idle, burst), Projects: len(projects), IdleThreshold: idle}
	for _, p := range projects {
		sum.Sessions += len(p.Sessions)
		sum.Commits += len(p.Commits)
	}
	zone, _ := start.Zone()
	return digest{Range: rangeOut{Start: minute(start), End: minute(end), Timezone: zone}, Totals: sum, Projects: projects}
}
