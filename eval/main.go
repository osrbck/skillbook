// Command eval is a small, reproducible evaluation of the gitcommit and agentack skills. It is
// not part of the shipped binary. See eval/README.md.
//
//	go run ./eval select      apply the case rule to public repositories (no models)
//	go run ./eval run         run the cases against real models (--plan: only count the calls)
//	go run ./eval report      recompute the README tables from results/*.json
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const usage = `usage: go run ./eval <command> [flags]

  select [--work DIR]                      clone the repositories, apply the case rule
  run [--part all|gitcommit|sizing|review] [--max-calls N] [--plan] [--work DIR] [--skillbook PATH]
  report [--check]                         recompute the tables in eval/README.md from the results
`

func main() {
	if isShim() {
		os.Exit(runShim())
	}
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "select":
		err = cmdSelect(os.Args[2:])
	case "run":
		err = cmdRun(os.Args[2:])
	case "report":
		err = cmdReport(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}

// evalDir is the folder of this program in the repository (eval/), found from the working
// directory so that `go run ./eval` works from the repository root.
func evalDir() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for d := wd; ; d = filepath.Dir(d) {
		if st, err := os.Stat(filepath.Join(d, "eval", "README.md")); err == nil && !st.IsDir() {
			return filepath.Join(d, "eval"), nil
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("run this from the skillbook repository (no eval/README.md above %s)", wd)
		}
	}
}

// git runs git in dir and returns what it printed; an error carries stderr.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_LFS_SKIP_SMUDGE=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func readJSON(file string, v any) error {
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func writeJSON(file string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(sanitize(buf.String())), 0o644)
}

var emailRx = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)

// sanitize removes what would identify the machine or the person who ran the evaluation:
// the home folder, the temporary folder, the user name and e-mail addresses.
func sanitize(s string) string {
	if home, err := os.UserHomeDir(); err == nil && len(home) > 1 {
		s = strings.ReplaceAll(s, home, "~")
	}
	if tmp := os.TempDir(); len(tmp) > 1 {
		s = strings.ReplaceAll(s, tmp, "<tmp>")
	}
	if u, err := user.Current(); err == nil && len(u.Username) > 2 {
		s = regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(u.Username)+`\b`).ReplaceAllString(s, "<user>")
	}
	return emailRx.ReplaceAllString(s, "<email>")
}

// programCommit says which commit of this repository the evaluation ran from, and whether the
// Go sources outside eval/ differed from it.
func programCommit(root string) string {
	head, err := git(root, "rev-parse", "--short=7", "HEAD")
	if err != nil {
		return "unknown"
	}
	head = strings.TrimSpace(head)
	if dirty, _ := git(root, "status", "--porcelain", "--", "*.go", "go.mod", "go.sum", ":!eval"); strings.TrimSpace(dirty) != "" {
		head += " (Go sources modified)"
	}
	return head
}

func today() string { return time.Now().UTC().Format("2006-01-02") }

func platform() string { return runtime.GOOS + "/" + runtime.GOARCH }
