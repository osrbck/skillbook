package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The helper finds a provider CLI on PATH. To count its model calls, and to stop them at the
// limit, this program puts a link to itself named like the CLI in front of PATH. Started under
// that name, it counts the call in the ledger, refuses it past the limit, and otherwise runs the
// real CLI with the same arguments, input and output. It records no content, only that a call
// was made, to which provider, how long it took and whether it failed.

var shimNames = map[string]string{"claude": "claude", "agy": "agy", "kiro-cli": "kiro"}

const (
	envLedger = "SKILLBOOK_EVAL_LEDGER"
	envLimit  = "SKILLBOOK_EVAL_MAX_CALLS"
	envReal   = "SKILLBOOK_EVAL_REAL_" // + provider
)

func isShim() bool {
	_, named := shimNames[filepath.Base(os.Args[0])]
	return named && os.Getenv(envLedger) != ""
}

// isAsk: is this invocation a model call (not a listing of models or a version check)?
func isAsk(provider string, args []string) bool {
	for _, a := range args {
		if (provider == "kiro" && a == "--no-interactive") || (provider != "kiro" && a == "-p") {
			return true
		}
	}
	return false
}

func runShim() int {
	provider := shimNames[filepath.Base(os.Args[0])]
	real := os.Getenv(envReal + provider)
	if real == "" {
		fmt.Fprintln(os.Stderr, "eval shim: the real", provider, "CLI is unknown")
		return 127
	}
	args := os.Args[1:]
	ask := isAsk(provider, args)
	led := ledger{file: os.Getenv(envLedger)}
	if ask {
		limit := 0
		fmt.Sscan(os.Getenv(envLimit), &limit)
		if n := led.count(); n >= limit {
			fmt.Fprintf(os.Stderr, "eval: the limit of %d model calls is reached\n", limit)
			led.add(provider, "refused", 0)
			return 1
		}
	}
	cmd := exec.Command(real, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	start := time.Now()
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if x, ok := err.(*exec.ExitError); ok {
			code = x.ExitCode()
		}
	}
	if ask {
		status := "ok"
		if code != 0 {
			status = fmt.Sprintf("exit %d", code)
		}
		led.add(provider, status, time.Since(start))
	}
	return code
}

// ledger is the list of model calls made in one `run`, one line per call:
// provider, status, seconds. A refused call is listed but not counted.
type ledger struct {
	file string
	mu   sync.Mutex
}

func (l *ledger) add(provider, status string, took time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f, err := os.OpenFile(l.file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s\t%s\t%.1f\n", provider, status, took.Seconds())
}

type call struct {
	Provider, Status string
	Seconds          float64
}

func (l *ledger) calls() []call {
	f, err := os.Open(l.file)
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []call
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		parts := strings.Split(sc.Text(), "\t")
		if len(parts) != 3 {
			continue
		}
		c := call{Provider: parts[0], Status: parts[1]}
		fmt.Sscan(parts[2], &c.Seconds)
		out = append(out, c)
	}
	return out
}

// count is the number of calls made (refused ones are not made).
func (l *ledger) count() int {
	n := 0
	for _, c := range l.calls() {
		if c.Status != "refused" {
			n++
		}
	}
	return n
}

// installShims makes the links in dir and returns the environment that puts them first on PATH.
func installShims(dir, ledgerFile string, limit int) ([]string, error) {
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	env := []string{}
	for name, provider := range shimNames {
		real, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		real, _ = filepath.Abs(real)
		link := filepath.Join(dir, name)
		os.Remove(link)
		if err := os.Symlink(self, link); err != nil {
			return nil, err
		}
		env = append(env, envReal+provider+"="+real)
	}
	for _, kv := range os.Environ() {
		key, value, _ := strings.Cut(kv, "=")
		switch {
		case key == "PATH":
			env = append(env, "PATH="+dir+string(os.PathListSeparator)+value)
		case key == "GITCOMMIT_MODEL" || key == "GITCOMMIT_DIFF_CHARS" || key == "TMPDIR":
		case strings.HasPrefix(key, "SKILLBOOK_EVAL_"):
		default:
			env = append(env, kv)
		}
	}
	return append(env, envLedger+"="+ledgerFile, fmt.Sprintf("%s=%d", envLimit, limit)), nil
}
