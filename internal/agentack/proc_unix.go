//go:build !windows

package agentack

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

// detach puts the program in a session of its own, so it keeps running when the terminal that
// started it goes away.
func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// ownGroup makes the program the leader of a new process group, so that it and everything it
// starts can be stopped together.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// stopGroup asks the program's whole group to stop, and kills it when it has not within ten
// seconds. done reports the program's end.
func stopGroup(cmd *exec.Cmd, done <-chan error) {
	if syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) == nil {
		select {
		case <-done:
			return
		case <-time.After(10 * time.Second):
		}
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	<-done
}

// exitCode is the program's exit code, or minus the signal that ended it.
func exitCode(state *os.ProcessState) int {
	if ws, ok := state.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return -int(ws.Signal())
	}
	return state.ExitCode()
}

// shell prepares a command line for the user's shell.
func shell(command string) *exec.Cmd { return exec.Command("/bin/sh", "-c", command) }
