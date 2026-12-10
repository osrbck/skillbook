package gitcommit

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Change is one entry of `git status`: a path that differs from the last commit.
type Change struct {
	Path     string  `json:"path"`
	Staged   bool    `json:"staged"`
	Unstaged bool    `json:"unstaged"`
	From     *string `json:"from,omitempty"` // the old path of a rename or a copy
	Change   string  `json:"change"`
	Files    *int    `json:"files,omitempty"` // an untracked folder: how many files it holds
	Binary   *bool   `json:"binary,omitempty"`
	Added    *int    `json:"added,omitempty"`
	Deleted  *int    `json:"deleted,omitempty"`
}

// Flag marks a path that should not be committed. It carries the kind and the line, never the
// value: a secret is not repeated anywhere.
type Flag struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
	Line   int    `json:"line,omitempty"`
}

var secrets = []struct {
	kind string
	rx   *regexp.Regexp
}{
	{"private key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{"GitHub token", regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b|\bgithub_pat_[A-Za-z0-9_]{40,}`)},
	{"GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_\-]{20,}`)},
	{"Slack token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9\-]{10,}`)},
	{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_\-]{35}\b`)},
	{"API key", regexp.MustCompile(`\bsk-(ant-|proj-|live-)?[A-Za-z0-9_\-]{24,}`)},
	{"Stripe live key", regexp.MustCompile(`\b[sr]k_live_[A-Za-z0-9]{20,}`)},
	{"npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`)},
}

var (
	conflictMarker = regexp.MustCompile(`^(<{7}|>{7}) \S`)
	envFile        = regexp.MustCompile(`(?i)^\.env(\.[^.]+)*$`)
	sensitiveOther = regexp.MustCompile(`(?i)^(id_(rsa|dsa|ecdsa|ed25519)|\.netrc|\.htpasswd|credentials(\.json)?|` +
		`service[-_]?account.*\.json|secrets?\.(json|ya?ml|toml|env)|.*\.(pem|key|p12|pfx|jks|keystore|kdbx))$`)
	hunkStart = regexp.MustCompile(`^@@ -\S+ \+(\d+)`)

	junkNames    = set(".DS_Store", "Thumbs.db", "desktop.ini")
	junkSuffixes = []string{".pyc", ".pyo", ".swp", ".swo", ".orig", ".rej", ".log", "~"}
	junkDirs     = set("node_modules", "__pycache__", ".pytest_cache", ".mypy_cache", ".ruff_cache", ".venv", "venv",
		".next", ".nuxt", ".turbo", ".gradle", ".terraform", ".idea", "coverage", ".parcel-cache")
	envTemplates = set("example", "sample", "template", "dist", "defaults")
)

func set(items ...string) map[string]bool {
	s := make(map[string]bool, len(items))
	for _, i := range items {
		s[i] = true
	}
	return s
}

// sensitiveName: a file name that suggests credentials. `.env.example` and its like are
// templates and are fine.
func sensitiveName(name string) bool {
	if envFile.MatchString(name) {
		last := strings.ToLower(name[strings.LastIndex(name, ".")+1:])
		return !envTemplates[last]
	}
	return sensitiveOther.MatchString(name)
}

func isJunk(p string) bool {
	parts := strings.Split(p, "/")
	name := parts[len(parts)-1]
	for _, part := range parts {
		if junkDirs[part] {
			return true
		}
	}
	if junkNames[name] {
		return true
	}
	for _, s := range junkSuffixes {
		if strings.HasSuffix(name, s) {
			return true
		}
	}
	return false
}

func scanText(text string) string {
	for _, s := range secrets {
		if s.rx.MatchString(text) {
			return s.kind
		}
	}
	return ""
}

func status(repo string) ([]*Change, error) {
	code, raw, stderr := git(repo, "status", "--porcelain=v1", "-z", "--untracked-files=normal")
	if code != 0 {
		return nil, stop("git-failed", "git status failed", "output", tail(strings.TrimSpace(stderr), 500))
	}
	parts := strings.Split(raw, "\x00")
	entries := []*Change{}
	for i := 0; i < len(parts); {
		item := parts[i]
		i++
		if len(item) < 4 {
			continue
		}
		x, y := item[0], item[1]
		e := &Change{Path: item[3:], Staged: x != ' ' && x != '?', Unstaged: y != ' ' && y != '?'}
		if x == 'R' || x == 'C' { // the original path follows as its own field
			if i < len(parts) {
				from := parts[i]
				e.From = &from
			}
			i++
		}
		switch xy := item[:2]; {
		case xy == "??":
			e.Change = "untracked"
		case xy == "DD" || xy == "AU" || xy == "UD" || xy == "UA" || xy == "DU" || xy == "AA" || xy == "UU":
			e.Change = "conflict"
		case x == 'D' || y == 'D':
			e.Change = "deleted"
		case x == 'R':
			e.Change = "renamed"
		case x == 'A':
			e.Change = "added"
		default:
			e.Change = "modified"
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// numstat is {path: [added, deleted]}; nil for a binary file.
func numstat(repo string, hasHead bool) map[string]*[2]int {
	args := []string{"diff", "--numstat", "-z", "--no-renames"}
	if hasHead {
		args = append(args, "HEAD")
	} else {
		args = append(args, "--cached")
	}
	stats := map[string]*[2]int{}
	code, raw, _ := git(repo, args...)
	if code != 0 {
		return stats
	}
	for _, item := range strings.Split(raw, "\x00") {
		cols := strings.SplitN(item, "\t", 3)
		if len(cols) != 3 {
			continue
		}
		if cols[0] == "-" {
			stats[cols[2]] = nil
			continue
		}
		a, _ := strconv.Atoi(cols[0])
		d, _ := strconv.Atoi(cols[1])
		stats[cols[2]] = &[2]int{a, d}
	}
	return stats
}

// walk lists the files under an untracked folder (paths relative to the repository), bounded;
// folders that are never source are not entered and links are not followed.
func walk(repo, base string, limit int) []string {
	found := []string{}
	var visit func(dir string)
	visit = func(dir string) {
		children, err := os.ReadDir(inRepo(repo, dir))
		if err != nil {
			return
		}
		for _, c := range children {
			if len(found) >= limit {
				return
			}
			if c.Type()&os.ModeSymlink != 0 {
				continue
			}
			child := path.Join(dir, c.Name())
			if c.IsDir() {
				if !junkDirs[c.Name()] && c.Name() != ".git" {
					visit(child)
				}
			} else {
				found = append(found, child)
			}
		}
	}
	visit(strings.TrimSuffix(base, "/"))
	return found
}

func diffArgs(rest ...string) []string {
	return append([]string{"-c", "core.quotePath=false", "diff", "-U0", "--no-color", "--no-ext-diff", "--no-renames",
		"--src-prefix=a/", "--dst-prefix=b/"}, rest...)
}

// scanDiff finds secrets and conflict markers on the added lines of a unified diff (-U0).
func scanDiff(diff string) []Flag {
	var flags []Flag
	file, line := "", 0
	for _, raw := range splitLines(diff) {
		if strings.HasPrefix(raw, "+++ ") {
			file = ""
			if strings.HasPrefix(raw, "+++ b/") {
				file = raw[6:]
			}
			continue
		}
		if strings.HasPrefix(raw, "@@") {
			line = 0
			if m := hunkStart.FindStringSubmatch(raw); m != nil {
				line, _ = strconv.Atoi(m[1])
			}
			continue
		}
		if file == "" || !strings.HasPrefix(raw, "+") || strings.HasPrefix(raw, "+++") {
			continue
		}
		text := cut(raw[1:], 20000)
		if kind := scanText(text); kind != "" {
			flags = append(flags, Flag{Path: file, Kind: "secret", Detail: kind, Line: line})
		} else if conflictMarker.MatchString(text) {
			flags = append(flags, Flag{Path: file, Kind: "conflict-marker", Detail: "unresolved merge marker", Line: line})
		}
		line++
	}
	return flags
}

// head reads the first megabyte of a file.
func head(file string) ([]byte, error) {
	fh, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer fh.Close()
	return io.ReadAll(io.LimitReader(fh, 1024*1024))
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0
}

func megabytes(size int64) string { return fmt.Sprintf("%.1f MB", float64(size)/1048576) }

// scanFile checks a file git does not know yet: its name, its size, its content.
func scanFile(repo, p string) []Flag {
	if isJunk(p) {
		return []Flag{{Path: p, Kind: "junk", Detail: "editor, cache or dependency file that belongs in .gitignore"}}
	}
	var flags []Flag
	if sensitiveName(path.Base(p)) {
		flags = append(flags, Flag{Path: p, Kind: "sensitive-file", Detail: "file name suggests credentials"})
	}
	st, err := os.Stat(inRepo(repo, p))
	if err != nil {
		return flags
	}
	if st.Size() > largeBytes {
		return append(flags, Flag{Path: p, Kind: "large", Detail: megabytes(st.Size())})
	}
	data, err := head(inRepo(repo, p))
	if err != nil || isBinary(data) {
		return flags
	}
	for n, text := range splitLines(strings.ToValidUTF8(string(data), "�")) {
		if kind := scanText(cut(text, 20000)); kind != "" {
			return append(flags, Flag{Path: p, Kind: "secret", Detail: kind, Line: n + 1})
		}
	}
	return flags
}

func dedupe(flags []Flag) []Flag {
	seen, result := map[[2]string]bool{}, []Flag{}
	for _, f := range flags {
		key := [2]string{f.Path, f.Kind}
		if !seen[key] && len(result) < maxFlags {
			seen[key] = true
			result = append(result, f)
		}
	}
	return result
}

// changes returns the entries and the flags for everything that differs from the last commit.
func changes(repo string, hasHead bool) ([]*Change, []Flag, error) {
	entries, err := status(repo)
	if err != nil {
		return nil, nil, err
	}
	stats := numstat(repo, hasHead)
	var flags []Flag
	for _, e := range entries {
		if e.Change == "untracked" {
			if strings.HasSuffix(e.Path, "/") {
				files := walk(repo, e.Path, 2000)
				count := len(files)
				e.Files = &count
				if isJunk(strings.TrimSuffix(e.Path, "/")) {
					flags = append(flags, Flag{Path: e.Path, Kind: "junk",
						Detail: "cache or dependency folder that belongs in .gitignore"})
					continue
				}
				for _, f := range files {
					flags = append(flags, scanFile(repo, f)...)
				}
				continue
			}
			found := scanFile(repo, e.Path)
			flags = append(flags, found...)
			skip := false
			for _, f := range found {
				skip = skip || f.Kind == "junk" || f.Kind == "large"
			}
			if data, err := head(inRepo(repo, e.Path)); err == nil && !skip {
				binary := isBinary(data)
				e.Binary = &binary
				if !binary {
					added, deleted := bytes.Count(data, []byte("\n")), 0
					if len(data) > 0 && data[len(data)-1] != '\n' {
						added++
					}
					e.Added, e.Deleted = &added, &deleted
				}
			}
			continue
		}
		if stat, known := stats[e.Path]; known && stat == nil {
			binary := true
			e.Binary = &binary
		} else {
			added, deleted := 0, 0
			if stat != nil {
				added, deleted = stat[0], stat[1]
			}
			e.Added, e.Deleted = &added, &deleted
		}
		if e.Change == "added" || e.Change == "renamed" { // a new file that was staged by hand
			if sensitiveName(path.Base(e.Path)) {
				flags = append(flags, Flag{Path: e.Path, Kind: "sensitive-file", Detail: "file name suggests credentials"})
			}
			if st, err := os.Stat(inRepo(repo, e.Path)); err == nil && st.Size() > largeBytes {
				flags = append(flags, Flag{Path: e.Path, Kind: "large", Detail: megabytes(st.Size())})
			}
		}
	}
	against := "--cached"
	if hasHead {
		against = "HEAD"
	}
	if code, diff, _ := gitWith(repo, gitOpt{timeout: 120 * time.Second}, diffArgs(against)...); code == 0 {
		flags = append(flags, scanDiff(diff)...)
	}
	return entries, dedupe(flags), nil
}
