//go:build windows

package deepsearch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

const (
	createNoWindow = 0x08000000
	breakAway      = 0x01000000 // CREATE_BREAKAWAY_FROM_JOB
)

// ownGroup keeps a Ctrl+C meant for the caller away from the CLI, and its window off the screen.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}

// startApart starts a command that outlives this process. It gets a console of its own that
// nobody sees: it stays alive when the caller's terminal closes, and the CLIs it starts open
// no window either. A host that runs its commands in a job ends the whole job with the
// command, so the child leaves the job where the job lets it.
func startApart(command func() *exec.Cmd) (*os.Process, error) {
	var err error
	for _, extra := range []uint32{breakAway, 0} {
		cmd := command()
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createNoWindow | extra, HideWindow: true}
		if err = cmd.Start(); err == nil {
			return cmd.Process, nil
		}
	}
	return nil, err
}

// stopTree ends the CLI and everything it started. Windows has no signal for a whole tree;
// taskkill, which is part of the system, walks it.
func stopTree(cmd *exec.Cmd, gone <-chan struct{}) {
	taskkill := "taskkill"
	if root := os.Getenv("SystemRoot"); root != "" {
		taskkill = filepath.Join(root, "System32", "taskkill.exe")
	}
	kill := exec.Command(taskkill, "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if kill.Run() != nil {
		cmd.Process.Kill()
	}
	select {
	case <-gone:
	case <-time.After(10 * time.Second):
	}
}
