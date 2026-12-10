//go:build !windows

package deepsearch

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// ownGroup gives the CLI a session of its own, so that it can be stopped with its children.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// startApart starts a command that outlives this process: a session of its own keeps it alive
// when the caller's terminal goes away.
func startApart(command func() *exec.Cmd) (*os.Process, error) {
	cmd := command()
	ownGroup(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd.Process, nil
}

// stopTree asks the CLI and everything it started to end, and insists after ten seconds.
func stopTree(cmd *exec.Cmd, gone <-chan struct{}) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if syscall.Kill(-cmd.Process.Pid, sig) != nil {
			continue
		}
		select {
		case <-gone:
			return
		case <-time.After(10 * time.Second):
		}
	}
}
