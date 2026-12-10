package agentack

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// result is how a program ended. failed says why there is no answer at all: the program could
// not be started, or it ran out of time.
type result struct {
	code           int
	stdout, stderr string
	raw            string // stdout byte for byte: a patch must keep its line ends
	failed         string
}

// runCmd runs a prepared command to its end, or to the timeout (0 for none), and collects what
// it printed. With no input given the program reads from nowhere.
func runCmd(cmd *exec.Cmd, stdin *string, timeout time.Duration) result {
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	cmd.WaitDelay = 2 * time.Second // a grandchild holding the pipes must not hold us
	if err := cmd.Start(); err != nil {
		return result{code: 127, failed: err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var late <-chan time.Time
	if timeout > 0 {
		late = time.After(timeout)
	}
	select {
	case <-done:
	case <-late:
		cmd.Process.Kill()
		<-done
		return result{code: 1, failed: fmt.Sprintf("%s timed out after %d seconds", cmd.Args[0], int(timeout.Seconds()))}
	}
	return result{code: exitCode(cmd.ProcessState), stdout: printed(stdout.Bytes()), stderr: printed(stderr.Bytes()), raw: stdout.String()}
}

// printed is a program's output as text with "\n" line ends, whatever the program wrote.
func printed(data []byte) string {
	return unixLines(strings.ToValidUTF8(string(data), "�"))
}

// run asks a program a quick question: its exit code and everything it printed (stdout, then
// stderr). 1 and nothing when it cannot be started or does not answer in time.
func run(timeout time.Duration, argv ...string) (int, string) {
	r := runCmd(exec.Command(argv[0], argv[1:]...), nil, timeout)
	if r.failed != "" {
		return 1, ""
	}
	return r.code, r.stdout + r.stderr
}

// runWorker runs an agent CLI in its own process group, with its output going to two log files
// in the run's folder, and stops the whole group when the time is up. It returns the exit
// code, both outputs and whether it ran out of time.
func runWorker(argv []string, stdin *string, cwd string, timeout time.Duration, runDir string, n int) (int, string, string, bool) {
	outPath := filepath.Join(runDir, fmt.Sprintf("stdout.%d.log", n))
	errPath := filepath.Join(runDir, fmt.Sprintf("stderr.%d.log", n))
	outFile, err := os.Create(outPath)
	check(err)
	defer outFile.Close()
	errFile, err := os.Create(errPath)
	check(err)
	defer errFile.Close()

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = cwd, outFile, errFile
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	cmd.WaitDelay = 2 * time.Second // a grandchild holding the pipes must not hold us
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return 127, "", err.Error(), false
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timedOut := false
	select {
	case <-done:
	case <-time.After(timeout):
		timedOut = true
		stopGroup(cmd, done)
	}
	stdout, _ := readText(outPath)
	stderr, _ := readText(errPath)
	return exitCode(cmd.ProcessState), stdout, stderr, timedOut
}

// startDetached starts a program that outlives this one, with its output in a log file.
func startDetached(argv []string, dir, logPath string, env []string) error {
	log, err := os.Create(logPath)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Stdout, cmd.Stderr, cmd.Env = dir, log, log, env
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
