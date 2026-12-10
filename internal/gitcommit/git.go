// Package gitcommit reads a working tree, makes clean commits under the user's own name and
// pushes them.
//
//	run [--in H]                  the whole job in one call: scan, let the provider's small model
//	                              write the commit plan, commit, push, print a short report
//	apply --plan FILE             the same with a plan somebody else wrote (the fallback of `run`)
//
//	inspect                       what changed, how this repository writes commits, what blocks a commit
//	init                          turn the current folder into a git repository (no commit is made)
//	commit --subject S -- PATH…   stage exactly these paths and commit them
//	commit --subject S --staged   commit what is staged, as it is
//	check [--since REV]           verify the commits made since REV (author, message, attribution)
//	push [--since REV]            check, then push the current branch to its remote (never forced)
//
// `run` and `apply` print the report as plain text (`--json` for the details); the rest print
// JSON. The helper never rewrites history, never forces a push, never skips git hooks and never
// changes git configuration.
package gitcommit

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Version of the gitcommit helper.
const Version = "0.3.0"

const (
	subjectMax   = 72 // hard limit; the skill aims for 50
	bodyMaxLines = 5
	bodyLineMax  = 100 // lines holding a URL are exempt
	largeBytes   = 5 * 1024 * 1024
	maxChanges   = 400 // entries listed by `inspect`
	maxFlags     = 60
	historyRead  = 50  // commits read to learn the repository's style
	maxCommits   = 6   // a plan with more is sent back once: it is almost always one job cut up
	sameWork     = 0.6 // share of words two descriptions have in common to count as the same work
	maxScopes    = 4
)

// Files and changed lines up to which the work is expected to be one commit, and up to which
// it is medium.
var (
	smallWork  = [2]int{15, 400}
	mediumWork = [2]int{60, 2000}
)

// M is a JSON object on its way out.
type M = map[string]any

// Stop is an expected failure: printed as JSON and returned as exit code 2.
type Stop struct{ Payload M }

func (s *Stop) Error() string { return s.Payload["text"].(string) }

// stop builds a Stop; extra holds key, value pairs.
func stop(code, text string, extra ...any) *Stop {
	p := M{"ok": false, "error": code, "text": text}
	for i := 0; i+1 < len(extra); i += 2 {
		p[extra[i].(string)] = extra[i+1]
	}
	return &Stop{p}
}

// -- text ------------------------------------------------------------------------------------
//
// Subjects are not always ASCII, so every length and every cut counts characters, not bytes.

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// cut returns the first n characters of s.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// tail returns the last n characters of s.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// splitLines splits on \n, \r\n and \r; a trailing line break adds no empty line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// oneLine collapses every run of whitespace to one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// orNil is nil for an empty string, so that it is printed as null.
func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func plural(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

// -- git -------------------------------------------------------------------------------------

var identityVar = regexp.MustCompile(`^GIT_(AUTHOR|COMMITTER)_(NAME|EMAIL|DATE)$`)

type gitOpt struct {
	timeout time.Duration
	english bool
	stdin   *string
	env     map[string]string
}

// gitEnv is the environment git runs in. Identity variables set by a host or a CI are removed,
// so the author and the committer always come from the user's own git configuration.
func gitEnv(english bool, extra map[string]string) []string {
	env, editor := []string{}, false
	for _, kv := range os.Environ() {
		key, _, _ := strings.Cut(kv, "=")
		if identityVar.MatchString(key) || key == "GIT_TERMINAL_PROMPT" || (english && key == "LANGUAGE") {
			continue
		}
		if _, replaced := extra[key]; replaced {
			continue
		}
		editor = editor || key == "GIT_EDITOR"
		env = append(env, kv)
	}
	env = append(env, "GIT_TERMINAL_PROMPT=0") // fail instead of waiting for a password nobody can type
	if !editor {
		if _, set := extra["GIT_EDITOR"]; !set {
			env = append(env, "GIT_EDITOR=true")
		}
	}
	if english {
		env = append(env, "LANGUAGE=en") // messages we have to read
	}
	for k, v := range extra {
		env = append(env, k+"="+v)
	}
	return env
}

// execute runs a program and returns its exit code and output: 124 when it ran out of time,
// 127 when it could not be started.
func execute(argv []string, dir string, env []string, stdin *string, timeout time.Duration) (int, string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = dir, env
	cmd.WaitDelay = 2 * time.Second // a grandchild holding the pipes must not hold us
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	so, se := strings.ToValidUTF8(stdout.String(), "�"), strings.ToValidUTF8(stderr.String(), "�")
	if ctx.Err() == context.DeadlineExceeded {
		return 124, "", "timed out after " + strconv.Itoa(int(timeout.Seconds())) + " seconds"
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), so, se
	}
	if err != nil {
		return 127, "", err.Error()
	}
	return 0, so, se
}

func gitWith(dir string, o gitOpt, args ...string) (int, string, string) {
	if o.timeout == 0 {
		o.timeout = 60 * time.Second
	}
	return execute(append([]string{"git"}, args...), dir, gitEnv(o.english, o.env), o.stdin, o.timeout)
}

func git(dir string, args ...string) (int, string, string) { return gitWith(dir, gitOpt{}, args...) }

// out is the trimmed output of a git command, or "" when it failed or said nothing.
func out(dir string, args ...string) string {
	code, stdout, _ := git(dir, args...)
	if code != 0 {
		return ""
	}
	return strings.TrimSpace(stdout)
}

func haveGit() bool {
	return exec.Command("git", "--version").Run() == nil
}

func findRepo(start string) string { return out(start, "rev-parse", "--show-toplevel") }

func needRepo(start string) (string, error) {
	repo := findRepo(start)
	if repo == "" {
		if out(start, "rev-parse", "--is-bare-repository") == "true" {
			return "", stop("bare-repository", "this is a bare repository: there is no working tree to commit")
		}
		return "", stop("not-a-repository", "this folder is not a git repository", "fix", "run `init` first")
	}
	return repo, nil
}

type who struct{ Name, Email string }

func (w *who) json() any {
	if w == nil {
		return nil
	}
	return M{"name": w.Name, "email": w.Email}
}

func identity(repo string) *who {
	name, email := out(repo, "config", "user.name"), out(repo, "config", "user.email")
	if name == "" || email == "" {
		return nil
	}
	return &who{name, email}
}

func inProgress(repo string) string {
	gitdir := out(repo, "rev-parse", "--absolute-git-dir")
	if gitdir == "" {
		return ""
	}
	for _, m := range [][2]string{{"MERGE_HEAD", "merge"}, {"rebase-merge", "rebase"}, {"rebase-apply", "rebase"},
		{"CHERRY_PICK_HEAD", "cherry-pick"}, {"REVERT_HEAD", "revert"}, {"BISECT_LOG", "bisect"}} {
		if _, err := os.Stat(filepath.Join(gitdir, m[0])); err == nil {
			return m[1]
		}
	}
	return ""
}

type remoteInfo struct {
	Remotes               []string
	Remote, Upstream, URL string
	Ahead, Behind         int
}

var urlLogin = regexp.MustCompile(`(://)[^/@\s]+@`)

// pushURL is where a remote pushes to, without a user name or token that the URL may carry.
func pushURL(repo, remote string) string {
	return urlLogin.ReplaceAllString(out(repo, "remote", "get-url", "--push", remote), "$1")
}

// remoteOf says where this branch pushes: its upstream when it has one, else `origin` or the
// only remote.
func remoteOf(repo, branch string) remoteInfo {
	info := remoteInfo{Remotes: strings.Fields(out(repo, "remote"))}
	if branch != "" {
		info.Upstream = out(repo, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	}
	if branch != "" && info.Upstream != "" {
		info.Remote = out(repo, "config", "branch."+branch+".remote")
	}
	if info.Remote == "" || info.Remote == "." {
		info.Remote = ""
		for _, r := range info.Remotes {
			if r == "origin" {
				info.Remote = r
			}
		}
		if info.Remote == "" && len(info.Remotes) == 1 {
			info.Remote = info.Remotes[0]
		}
	}
	if info.Remote != "" {
		info.URL = pushURL(repo, info.Remote)
	}
	if info.Upstream != "" {
		counts := strings.Fields(out(repo, "rev-list", "--left-right", "--count", info.Upstream+"...HEAD"))
		if len(counts) == 2 {
			info.Behind, _ = strconv.Atoi(counts[0])
			info.Ahead, _ = strconv.Atoi(counts[1])
		}
	} else if out(repo, "rev-parse", "-q", "--verify", "HEAD") != "" {
		info.Ahead, _ = strconv.Atoi(out(repo, "rev-list", "--count", "HEAD", "--not", "--remotes"))
	}
	return info
}

// isExecutable: Windows has no executable bit, so a hook that exists counts there.
func isExecutable(path string) bool {
	st, err := os.Stat(path)
	if err != nil || st.IsDir() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode()&0o111 != 0
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

// inRepo turns a path as git prints it (always with /) into one the system can open.
func inRepo(repo, path string) string { return filepath.Join(repo, filepath.FromSlash(path)) }
