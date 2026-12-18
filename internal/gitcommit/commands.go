package gitcommit

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

func workDir(repo string) string {
	if repo == "" {
		repo, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(repo); err == nil {
		repo = abs
	}
	if real, err := filepath.EvalSymlinks(repo); err == nil {
		repo = real
	}
	return repo
}

const identityFix = `git config --global user.name "Your Name" && git config --global user.email you@example.com`

func cmdInspect(dir string) (M, error) {
	start := workDir(dir)
	repo := findRepo(start)
	if repo == "" {
		blocker := M{"code": "not-a-repository", "text": "this folder is not a git repository",
			"fix": "run `init`, then `inspect` again"}
		if out(start, "rev-parse", "--is-bare-repository") == "true" {
			blocker = M{"code": "bare-repository", "text": "this is a bare repository: nothing to commit here"}
		}
		return M{"version": buildinfo.Version(), "repository": nil, "folder": start, "blockers": []M{blocker}}, nil
	}
	headRev := out(repo, "rev-parse", "-q", "--verify", "HEAD")
	branch := out(repo, "symbolic-ref", "-q", "--short", "HEAD")
	w := identity(repo)
	entries, flags, err := changes(repo, headRev != "")
	if err != nil {
		return nil, err
	}
	blockers := []M{}
	if w == nil {
		blockers = append(blockers, M{"code": "no-identity", "fix": identityFix,
			"text": "git does not know who you are (user.name / user.email)"})
	}
	op := inProgress(repo)
	if op != "" {
		blockers = append(blockers, M{"code": "in-progress", "text": "a " + op + " is in progress",
			"fix": "finish or abort the " + op + " first"})
	}
	var conflicts []string
	staged, added, deleted := 0, 0, 0
	for _, e := range entries {
		if e.Change == "conflict" {
			conflicts = append(conflicts, e.Path)
		}
		if e.Staged {
			staged++
		}
		if e.Added != nil {
			added += *e.Added
		}
		if e.Deleted != nil {
			deleted += *e.Deleted
		}
	}
	if len(conflicts) > 0 {
		blockers = append(blockers, M{"code": "conflicts", "text": "there are unresolved merge conflicts",
			"fix": "resolve them: " + cut(strings.Join(conflicts, ", "), 300)})
	}
	if headRev != "" && branch == "" && op == "" {
		blockers = append(blockers, M{"code": "detached-head", "text": "HEAD is detached: commits made here belong to no branch",
			"fix": "git switch <branch>, or git switch -c <new-branch>"})
	}
	remote := remoteOf(repo, branch)
	flagged := map[string]bool{}
	for _, f := range flags {
		flagged[f.Path] = true
	}
	recentCommits := []Recent{}
	if headRev != "" {
		recentCommits = recent(repo, 8)
	}
	shown := entries[:min(len(entries), maxChanges)]
	return M{
		"version": buildinfo.Version(), "repository": repo, "branch": orNil(branch), "head": orRoot(headRev),
		"first_commit": headRev == "", "identity": w.json(),
		"remotes": remote.Remotes, "remote": orNil(remote.Remote), "upstream": orNil(remote.Upstream),
		"url": orNil(remote.URL), "ahead": remote.Ahead, "behind": remote.Behind,
		"can_push":          remote.Remote != "" && branch != "",
		"nothing_to_commit": len(entries) == 0,
		"staged":            staged,
		"totals":            M{"paths": len(entries), "added": added, "deleted": deleted, "flagged": len(flagged)},
		"changes":           shown, "changes_omitted": len(entries) - len(shown),
		"flags": flags, "style": studyStyle(repo, branch).json(), "recent": recentCommits,
		"tooling": tooling(repo), "blockers": blockers,
	}, nil
}

func orRoot(rev string) string {
	if rev == "" {
		return "root"
	}
	return rev
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func cmdInit(dir string) (M, error) {
	start := workDir(dir)
	if repo := findRepo(start); repo != "" {
		return nil, stop("already-a-repository", "this folder is already inside a git repository: "+repo)
	}
	if st, err := os.Stat(start); err != nil || !st.IsDir() {
		return nil, stop("no-folder", "no such folder: "+start)
	}
	if home, _ := os.UserHomeDir(); (home != "" && samePath(start, home)) || filepath.Dir(start) == start {
		return nil, stop("refused", "refusing to turn "+start+" into a repository: run this inside a project folder")
	}
	args := []string{"init", "-q"}
	if out(start, "config", "init.defaultBranch") == "" {
		args = append(args, "-b", "main")
	}
	code, _, stderr := git(start, args...)
	if code != 0 && len(args) > 2 { // git older than 2.28 has no -b
		code, _, stderr = git(start, "init", "-q")
	}
	if code != 0 {
		return nil, stop("git-failed", "git init failed", "output", tail(strings.TrimSpace(stderr), 500))
	}
	return M{"ok": true, "repository": start, "branch": orNil(out(start, "symbolic-ref", "-q", "--short", "HEAD")),
		"gitignore": isFile(filepath.Join(start, ".gitignore")), "next": "run `inspect`"}, nil
}

// stage runs `git add -A` for exactly these paths, in pieces so that no command line gets too
// long (Windows allows about 32 000 characters).
func stage(repo string, paths []string, env map[string]string) (int, string) {
	for len(paths) > 0 {
		n, size := 0, 0
		for n < len(paths) && n < 200 && (n == 0 || size+len(paths[n]) < 20000) {
			size += len(paths[n]) + 1
			n++
		}
		code, _, stderr := gitWith(repo, gitOpt{env: env, timeout: 300 * time.Second},
			append([]string{"add", "-A", "--"}, paths[:n]...)...)
		if code != 0 {
			return code, stderr
		}
		paths = paths[n:]
	}
	return 0, ""
}

func remaining(repo string) int {
	entries, _ := status(repo)
	return len(entries)
}

// zList is the output of a git command that ends every path with a NUL.
func zList(repo string, args ...string) []string {
	list := []string{}
	for _, p := range strings.Split(out(repo, args...), "\x00") {
		if p != "" {
			list = append(list, p)
		}
	}
	return list
}

type commitArgs struct {
	Repo, Subject                   string
	Body, Paths                     []string
	Staged, Signoff, IncludeFlagged bool
}

func cmdCommit(a commitArgs) (M, error) {
	repo, err := needRepo(workDir(a.Repo))
	if err != nil {
		return nil, err
	}
	w := identity(repo)
	if w == nil {
		return nil, stop("no-identity", "git does not know who you are (user.name / user.email)")
	}
	if op := inProgress(repo); op != "" {
		return nil, stop("in-progress", "a "+op+" is in progress: finish or abort it first")
	}
	if out(repo, "rev-parse", "-q", "--verify", "HEAD") != "" && out(repo, "symbolic-ref", "-q", "--short", "HEAD") == "" {
		return nil, stop("detached-head", "HEAD is detached: switch to a branch first")
	}
	subject := strings.TrimSpace(a.Subject)
	var bodyLines []string
	for _, part := range a.Body {
		for _, line := range splitLines(part) {
			bodyLines = append(bodyLines, strings.TrimRight(line, " \t"))
		}
	}
	body := strings.TrimSpace(strings.Join(bodyLines, "\n"))
	if problems := messageProblems(subject, body, w); len(problems) > 0 {
		return nil, stop("bad-message", "the commit message does not meet the rules; nothing was committed",
			"problems", problems)
	}
	if a.Staged && len(a.Paths) > 0 {
		return nil, stop("usage", "give either --staged or paths, not both")
	}
	if !a.Staged {
		if len(a.Paths) == 0 {
			return nil, stop("usage", "name the paths this commit holds after `--`, or pass --staged")
		}
		git(repo, "reset", "-q") // the index holds this commit and nothing else
		if code, stderr := stage(repo, a.Paths, nil); code != 0 {
			return nil, stop("bad-path", "git could not stage these paths", "output", tail(strings.TrimSpace(stderr), 500))
		}
	}
	staged := zList(repo, "diff", "--cached", "--name-only", "--no-renames", "-z")
	if len(staged) == 0 {
		return nil, stop("nothing-staged", "nothing to commit for these paths: they have no changes")
	}
	if !a.IncludeFlagged {
		var flags []Flag
		if code, diff, _ := gitWith(repo, gitOpt{timeout: 120 * time.Second}, diffArgs("--cached")...); code == 0 {
			flags = scanDiff(diff)
		}
		// name and size rules: new files only
		for _, p := range zList(repo, "diff", "--cached", "--name-only", "--no-renames", "-z", "--diff-filter=A") {
			if isJunk(p) {
				flags = append(flags, Flag{Path: p, Kind: "junk", Detail: "belongs in .gitignore"})
			} else if sensitiveName(path.Base(p)) {
				flags = append(flags, Flag{Path: p, Kind: "sensitive-file", Detail: "file name suggests credentials"})
			}
			if st, err := os.Stat(inRepo(repo, p)); err == nil && st.Mode().IsRegular() && st.Size() > largeBytes {
				flags = append(flags, Flag{Path: p, Kind: "large", Detail: megabytes(st.Size())})
			}
		}
		if flags = dedupe(flags); len(flags) > 0 {
			if !a.Staged {
				git(repo, "reset", "-q")
			}
			return nil, stop("flagged", "these paths hold something that should not be committed; nothing was committed",
				"flags", flags, "fix", "leave them out, or pass --include-flagged when the user said to include them")
		}
	}
	args := []string{"commit", "-q", "-m", subject}
	if body != "" {
		args = append(args, "-m", body)
	}
	if a.Signoff {
		args = append(args, "--signoff")
	}
	code, stdout, stderr := gitWith(repo, gitOpt{timeout: 300 * time.Second}, args...)
	if code != 0 {
		return nil, stop("commit-failed", "git commit failed (a hook, a signing problem or a commit-msg rule); "+
			"nothing was bypassed", "output", tail(joinNonEmpty(stdout, stderr), 1500), "staged", len(staged))
	}
	made, err := readCommits(repo, "-1", "HEAD")
	if err != nil {
		return nil, err
	}
	result := M{"ok": true, "sha": cut(made[0].Sha, 8), "subject": made[0].Subject, "files": len(staged),
		"author": fmt.Sprintf("%s <%s>", made[0].AuthorName, made[0].AuthorEmail), "remaining": remaining(repo)}
	if after := commitProblems(made[0], w); len(after) > 0 {
		result["problems"] = after // a hook rewrote the message or the identity
	}
	return result, nil
}

func joinNonEmpty(parts ...string) string {
	var kept []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, "\n")
}

func cmdCheck(dir, since string) (M, error) {
	repo, err := needRepo(workDir(dir))
	if err != nil {
		return nil, err
	}
	return runCheck(repo, since)
}

// -- signing in ------------------------------------------------------------------------------

var (
	httpURL  = regexp.MustCompile(`^(https?)://(?:[^/@]+@)?([^/:]+)(?::\d+)?/(.+?)/?$`)
	sshURL   = regexp.MustCompile(`^ssh://(?:[^/@]+@)?([^/:]+)(?::\d+)?/(.+?)/?$`)
	scpURL   = regexp.MustCompile(`^(?:[^/@]+@)?([^/:]+):(.+?)/?$`)
	sshYes   = regexp.MustCompile(`successfully authenticated|welcome to gitlab|authenticated via|logged in as|hi there`)
	sshNo    = regexp.MustCompile(`permission denied|publickey`)
	loopback = regexp.MustCompile(`^(127\.|\[)`)
)

// transport reads a remote URL: https://host/owner/repo.git, git@host:owner/repo.git …
func transport(url string) (kind, host, repoPath string) {
	if m := httpURL.FindStringSubmatch(url); m != nil {
		return m[1], m[2], m[3]
	}
	if m := sshURL.FindStringSubmatch(url); m != nil {
		return "ssh", m[1], m[2]
	}
	if m := scpURL.FindStringSubmatch(url); m != nil && !strings.Contains(url, "://") && !strings.HasPrefix(m[2], "//") &&
		!(runtime.GOOS == "windows" && len(m[1]) == 1) { // C:\repo is a folder, not a host called C
		return "ssh", m[1], m[2]
	}
	if strings.HasPrefix(url, "/") || strings.HasPrefix(url, ".") || strings.HasPrefix(url, "file://") {
		return "file", "", ""
	}
	return "other", "", ""
}

// AskpassEnv marks a call of this program as git's password program. Such a call answers
// nothing, so the push fails cleanly instead of opening a window.
const AskpassEnv = "SKILLBOOK_SILENT_ASKPASS"

// promptGuard returns the environment for the push and the password program git would have
// fallen back to.
//
// A push must never open a password dialog nobody asked for. Whatever was set up for git on
// purpose is left alone: credential helpers, GIT_ASKPASS, core.askPass, SSH keys and the SSH
// agent. What is switched off is the accident: with nothing else to ask, git borrows the
// desktop's SSH passphrase program (SSH_ASKPASS) and a username and password window appears in
// the middle of an agent run. `ask` lets it appear, because then the user asked for it.
func promptGuard(repo string, ask bool) (map[string]string, string) {
	explicit := os.Getenv("GIT_ASKPASS")
	if explicit == "" {
		explicit = out(repo, "config", "core.askPass")
	}
	borrowed := ""
	if explicit == "" {
		borrowed = os.Getenv("SSH_ASKPASS")
	}
	if ask {
		return nil, borrowed
	}
	env := map[string]string{"GCM_INTERACTIVE": "never"} // Git Credential Manager: no browser, no window
	if self, err := os.Executable(); err == nil && explicit == "" {
		env["GIT_ASKPASS"], env[AskpassEnv] = self, "1"
	}
	return env, borrowed
}

// sshAccepted: does this machine already hold an SSH key that host accepts? nil when it cannot
// be told.
func sshAccepted(host string) *bool {
	if _, err := exec.LookPath("ssh"); err != nil || host == "localhost" || host == "::1" || loopback.MatchString(host) {
		return nil
	}
	_, stdout, stderr := execute([]string{"ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=6", "-T", "git@" + host},
		"", os.Environ(), nil, 12*time.Second)
	text := strings.ToLower(stdout + stderr)
	yes, no := true, false
	if sshYes.MatchString(text) {
		return &yes
	}
	if sshNo.MatchString(text) {
		return &no
	}
	return nil
}

// signInHelp says why the server said no, as far as this machine shows it, and what the user
// can do about it.
func signInHelp(repo, remote, url, borrowed string, asked bool) (M, []M) {
	kind, host, repoPath := transport(url)
	seen := map[string]bool{}
	helpers := []string{}
	for _, h := range append(splitLines(out(repo, "config", "--get-all", "credential.helper")),
		out(repo, "config", "--get-urlmatch", "credential.helper", url)) {
		if h != "" && !seen[h] {
			seen[h] = true
			helpers = append(helpers, h)
		}
	}
	sort.Strings(helpers)
	program := ""
	if borrowed != "" {
		program = filepath.Base(borrowed)
	}
	facts := M{"transport": kind, "host": orNil(host), "credential_helpers": helpers,
		"password_program": orNil(program), "asked": asked}
	options := []M{}
	where := host
	if where == "" {
		where = "the server"
	}
	switch kind {
	case "http", "https":
		if len(helpers) == 0 {
			facts["why"] = "git has no saved sign-in for " + where + " here: no credential helper is configured"
		} else {
			facts["why"] = fmt.Sprintf("the credential helper (%s) had nothing the server accepts for %s",
				strings.Join(helpers, ", "), where)
		}
		var accepted *bool
		if host != "" {
			accepted = sshAccepted(host)
		}
		facts["ssh_key_accepted"] = accepted
		if accepted != nil && *accepted && repoPath != "" {
			options = append(options, M{"what": "use the SSH key this machine already has for " + where,
				"run": fmt.Sprintf("git remote set-url %s git@%s:%s", remote, host, repoPath), "then": "call the skill again"})
		}
		cli, login := "", ""
		if strings.Contains(host, "github") {
			cli, login = "gh", "gh auth login && gh auth setup-git"
		} else if strings.Contains(host, "gitlab") {
			cli, login = "glab", "glab auth login"
		}
		if cli != "" {
			if _, err := exec.LookPath(cli); err == nil {
				options = append(options, M{"what": "sign git in through the " + cli + " CLI", "run": login,
					"then": "call the skill again"})
			}
		}
		if borrowed != "" && !asked {
			options = append(options, M{
				"what": "let your desktop's password window (" + program + ") ask you, and remember the answer",
				"run":  "call the skill again with `ask`",
				"then": "enter your user name and a personal access token, not your account password"})
		}
		what, how := "refresh the saved sign-in", "run `git push` once in your own terminal"
		if len(helpers) == 0 {
			what, how = "save a sign-in for git yourself", how+" after setting up a credential helper (git help credentials)"
		}
		options = append(options, M{"what": what, "run": how, "then": "call the skill again"})
	case "ssh":
		facts["why"] = where + " did not accept an SSH key from this machine"
		try := "ssh-add"
		if host != "" {
			try += "  &&  ssh -T git@" + host
		}
		options = append(options, M{"what": "load your key into the SSH agent, or add its public key to your account on " + where,
			"run": try, "then": "call the skill again"})
	default:
		facts["why"] = "the remote refused the push"
	}
	return facts, options
}

// -- push ------------------------------------------------------------------------------------

var pushFailures = []struct {
	rx           *regexp.Regexp
	status, text string
}{
	{regexp.MustCompile(`fetch first|non-fast-forward|tip of your current branch is behind|updates were rejected because the remote`),
		"rejected", "the remote has commits you do not have; nothing was pushed and nothing was forced. " +
			"Bring them in (git pull --rebase), then call the skill again"},
	{regexp.MustCompile(`protected branch|gh006|pre-receive hook declined|you are not allowed to push|remote rejected`),
		"refused", "the server refused the push (protected branch or a server rule); push a branch and open a request"},
	{regexp.MustCompile(`authentication failed|could not read username|could not read password|permission denied|` +
		`terminal prompts disabled|invalid username or (token|password)|access denied|not authorized|` +
		`\b40[13]\b|repository not found`),
		"auth", "the server did not accept a sign-in from this machine"},
	{regexp.MustCompile(`could not resolve host|unable to access|connection (timed out|refused|reset)|network is unreachable|` +
		`timed out|failed to connect|could not read from remote`),
		"offline", "the server could not be reached; the commits are safe locally, push again when you are online"},
}

func classify(text string) (status, hint string) {
	low := strings.ToLower(text)
	for _, f := range pushFailures {
		if f.rx.MatchString(low) {
			return f.status, f.text
		}
	}
	return "error", "git push failed"
}

var linkInOutput = regexp.MustCompile(`https?://\S+`)

type pushArgs struct {
	Repo, Since, Remote string
	Check               bool // verify the commits made since Since before pushing
	Ask                 bool
	Timeout             int
}

func cmdPush(a pushArgs) (M, error) {
	repo, err := needRepo(workDir(a.Repo))
	if err != nil {
		return nil, err
	}
	branch := out(repo, "symbolic-ref", "-q", "--short", "HEAD")
	if out(repo, "rev-parse", "-q", "--verify", "HEAD") == "" {
		return nil, stop("no-commits", "there is nothing to push: this repository has no commits yet")
	}
	if branch == "" {
		return nil, stop("detached-head", "HEAD is detached: switch to a branch first")
	}
	info := remoteOf(repo, branch)
	left := remaining(repo)
	remote := a.Remote
	if remote == "" {
		remote = info.Remote
	}
	if remote == "" {
		if len(info.Remotes) == 0 {
			return M{"ok": true, "status": "no-remote", "pushed": false, "branch": branch, "remotes": info.Remotes,
				"text": "this repository has no remote; the commits stay local", "remaining": left,
				"fix": "git remote add origin <url>, then call the skill again"}, nil
		}
		return M{"ok": true, "status": "which-remote", "pushed": false, "branch": branch, "remotes": info.Remotes,
			"text":      "this repository has several remotes and none is called origin: say which one to use (--remote)",
			"remaining": left, "fix": "push --remote <name>"}, nil
	}
	known := false
	for _, r := range info.Remotes {
		known = known || r == remote
	}
	if !known {
		return nil, stop("no-such-remote", fmt.Sprintf("no remote named %s (remotes: %s)", remote, strings.Join(info.Remotes, ", ")))
	}
	if a.Check {
		checked, err := runCheck(repo, a.Since)
		if err != nil {
			return nil, err
		}
		if checked["ok"] != true {
			bad := []M{}
			for _, c := range checked["commits"].([]M) {
				if len(c["problems"].([]string)) > 0 {
					bad = append(bad, c)
				}
			}
			return nil, stop("check-failed", "nothing was pushed: the new commits do not meet the rules", "commits", bad)
		}
	}
	elsewhere := a.Remote != "" && a.Remote != info.Remote
	if elsewhere {
		info.URL = pushURL(repo, remote)
	}
	var count int
	args := []string{"push", "--porcelain"}
	if info.Upstream != "" && !elsewhere {
		if count = info.Ahead; count == 0 {
			return M{"ok": true, "status": "up-to-date", "pushed": false, "branch": branch, "remote": remote,
				"upstream": info.Upstream, "url": orNil(info.URL), "remaining": left}, nil
		}
	} else {
		count, _ = strconv.Atoi(out(repo, "rev-list", "--count", "HEAD", "--not", "--remotes="+remote))
		if info.Upstream == "" {
			args = append(args, "--set-upstream")
		}
		args = append(args, remote, branch)
	}
	guard, borrowed := promptGuard(repo, a.Ask)
	code, stdout, stderr := gitWith(repo, gitOpt{timeout: time.Duration(a.Timeout) * time.Second, english: true, env: guard}, args...)
	text := joinNonEmpty(stdout, stderr)
	if code != 0 {
		status, hint := "offline", "the push timed out; the commits are safe locally"
		if code != 124 {
			status, hint = classify(text)
		}
		failed := M{"ok": false, "status": status, "pushed": false, "text": hint, "branch": branch, "remote": remote,
			"url": orNil(info.URL), "unpushed": count, "output": tail(text, 1200), "remaining": left}
		if status == "auth" {
			facts, options := signInHelp(repo, remote, info.URL, borrowed, a.Ask)
			failed["sign_in"], failed["options"] = facts, options
			failed["text"] = facts["why"].(string) + "; nothing was pushed and the commits are safe locally"
		}
		return failed, nil
	}
	now := remoteOf(repo, branch)
	pushed := M{"ok": true, "status": "pushed", "pushed": true, "branch": branch, "remote": remote,
		"upstream": orNil(now.Upstream), "url": orNil(info.URL), "commits": count,
		"set_upstream": info.Upstream == "", "remaining": left}
	var fromServer []string
	for _, ln := range splitLines(stderr) {
		if strings.HasPrefix(ln, "remote:") {
			fromServer = append(fromServer, ln)
		}
	}
	if link := linkInOutput.FindString(strings.Join(fromServer, "\n")); link != "" {
		pushed["link"] = link
	}
	return pushed, nil
}
