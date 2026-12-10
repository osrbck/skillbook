package worklog

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/osrbck/skillbook/internal/provider"
)

// Git, read-only: where a project's root is and which commits are yours in a time range.

type commit struct {
	SHA     string  `json:"sha"`
	Time    string  `json:"time"`
	Subject string  `json:"subject"`
	Refs    *string `json:"refs"`
}

var roots = map[string]string{}

// realPath resolves symlinks, also for a path whose last parts do not exist.
func realPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	dir, base := filepath.Split(filepath.Clean(path))
	if dir == "" || dir == path || filepath.Clean(dir) == filepath.Clean(path) {
		return path
	}
	return filepath.Join(realPath(filepath.Clean(dir)), base)
}

func expand(path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return filepath.Join(homeDir(), path[1:])
	}
	return path
}

// findRoot is the closest folder at or above path that holds .git (a folder, or the file of a
// worktree); "" when there is none.
func findRoot(path string) string {
	if root, seen := roots[path]; seen {
		return root
	}
	root := ""
	if abs, err := filepath.Abs(expand(path)); err == nil {
		for dir := realPath(abs); ; dir = filepath.Dir(dir) {
			if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
				root = dir
				break
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
	}
	roots[path] = root
	return root
}

func git(root string, timeout time.Duration, args ...string) (string, bool) {
	code, out, _ := provider.Run(append([]string{"git", "-C", root}, args...), "", os.Environ(), nil, timeout)
	return out, code == 0
}

// commits are your commits in [start, end) on any branch, merges left out.
func commits(root string, start, end time.Time, authors []string) []commit {
	emails := map[string]bool{}
	for _, a := range authors {
		emails[strings.ToLower(a)] = true
	}
	if len(emails) == 0 {
		if out, ok := git(root, 15*time.Second, "config", "user.email"); ok && strings.TrimSpace(out) != "" {
			emails[strings.ToLower(strings.TrimSpace(out))] = true
		}
	}
	out, ok := git(root, 30*time.Second, "log", "--all", "--no-merges", "--since="+start.Format(time.RFC3339),
		"--until="+end.Format(time.RFC3339), "--date=iso-strict", "--format=%H%x1f%aI%x1f%ae%x1f%D%x1f%s")
	found := []commit{}
	if !ok {
		return found
	}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(out, "\r\n", "\n"), "\n") {
		parts := strings.Split(line, "\x1f")
		if len(parts) != 5 || seen[parts[0]] || (len(emails) > 0 && !emails[strings.ToLower(parts[2])]) {
			continue
		}
		seen[parts[0]] = true
		when, ok := toTime(parts[1])
		if !inRange(when, ok, start, end) {
			continue
		}
		c := commit{SHA: cut(parts[0], 8), Time: minute(when), Subject: strings.TrimSpace(parts[4])}
		if refs := strings.TrimSpace(parts[3]); refs != "" {
			c.Refs = &refs
		}
		found = append(found, c)
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].Time < found[j].Time })
	return found
}

// cut returns the first n characters of s.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
