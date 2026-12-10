package agentack

import (
	"os/exec"
	"path/filepath"
	"strings"
)

// Isolated working copies for writers that may touch the same files.

func gitCommand(cwd string, args ...string) *exec.Cmd {
	return exec.Command("git", append([]string{"-C", cwd}, args...)...)
}

func git(cwd string, stdin *string, args ...string) result {
	return runCmd(gitCommand(cwd, args...), stdin, 0)
}

func worktreePath(project, name string) string {
	return filepath.Join(workDir(project), "wt", name)
}

func worktreeAdd(project, name string) *Obj {
	path := worktreePath(project, name)
	if r := git(project, nil, "worktree", "add", "-b", "agentack/"+name, path, "HEAD"); r.code != 0 {
		return obj("ok", false, "error", strings.TrimSpace(r.stderr+r.failed))
	}
	return obj("ok", true, "path", path, "note", "starts from HEAD: uncommitted changes in the main "+
		"tree are not included; install dependencies if the project needs them to run tests")
}

// worktreeApply brings a worktree's changes into the main tree as uncommitted changes (no
// commits are made).
func worktreeApply(project, name string, remove bool) *Obj {
	path := worktreePath(project, name)
	if !isDir(path) {
		return obj("ok", false, "error", "no such worktree: "+name)
	}
	git(path, nil, "add", "-A")
	diff := git(path, nil, "diff", "--cached", "--binary", "HEAD")
	if diff.code != 0 {
		return obj("ok", false, "error", strings.TrimSpace(diff.stderr+diff.failed))
	}
	out := obj("ok", true, "changed", false)
	if strings.TrimSpace(diff.stdout) != "" {
		applied := git(project, &diff.raw, "apply", "--whitespace=nowarn", "-")
		if applied.code != 0 && git(project, nil, "diff", "--cached", "--quiet").code == 0 {
			// plain apply failed and nothing is staged: a 3-way merge is safe to try, then unstage it
			applied = git(project, &diff.raw, "apply", "--3way", "--whitespace=nowarn", "-")
			git(project, nil, "reset", "-q")
		}
		if applied.code != 0 {
			return obj("ok", false, "error", "patch did not apply cleanly", "details", tail(strings.TrimSpace(applied.stderr), 1500),
				"worktree", path)
		}
		files := git(path, nil, "diff", "--cached", "--name-only", "HEAD")
		out.set("changed", true).set("files", strings.Fields(files.stdout))
	}
	if remove {
		out.set("removed", worktreeRemove(project, name).get("ok"))
	}
	return out
}

func worktreeRemove(project, name string) *Obj {
	r := git(project, nil, "worktree", "remove", "--force", worktreePath(project, name))
	git(project, nil, "branch", "-D", "agentack/"+name)
	return obj("ok", r.code == 0, "error", orNull(strings.TrimSpace(r.stderr+r.failed)))
}
