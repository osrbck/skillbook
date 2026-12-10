package deepsearch

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"time"
)

// runCLI runs a provider CLI and returns its exit code and what it printed. A CLI that does
// not finish in time is stopped together with everything it started (code 124, timedOut); one
// that cannot be started gives 127.
func runCLI(argv []string, stdin *string, dir string, timeout time.Duration) (code int, stdout, stderr string, timedOut bool) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = dir, childEnv()
	cmd.WaitDelay = 10 * time.Second // a helper the CLI left behind must not hold us once it has answered
	ownGroup(cmd)
	if stdin != nil {
		cmd.Stdin = strings.NewReader(*stdin)
	}
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Start(); err != nil {
		return 127, "", err.Error(), false
	}
	gone := make(chan struct{})
	go func() { cmd.Wait(); close(gone) }()
	select {
	case <-gone:
		return cmd.ProcessState.ExitCode(), clean(out.Bytes()), clean(errs.Bytes()), false
	case <-time.After(timeout):
		stopTree(cmd, gone)
		return 124, "", "", true
	}
}

// startDetached starts this program again for one agent of a run. The child outlives the
// command that started it and writes what it has to say to logFile.
func startDetached(args []string, dir, logFile string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	log, err := os.Create(logFile)
	if err != nil {
		return err
	}
	defer log.Close()
	child, err := startApart(func() *exec.Cmd {
		cmd := exec.Command(self, args...)
		cmd.Dir, cmd.Stdout, cmd.Stderr = dir, log, log
		return cmd
	})
	if err != nil {
		return err
	}
	return child.Release()
}
