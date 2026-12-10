package agentack

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
)

const createNoWindow = 0x08000000

// detach gives the program a console of its own that shows no window, outside this process
// group: it keeps running when the terminal that started it goes away, and the agent CLIs it
// starts open no windows either.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: createNoWindow | syscall.CREATE_NEW_PROCESS_GROUP}
}

// ownGroup keeps a Ctrl+C meant for this program away from the one it starts.
func ownGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// stopGroup ends the program and everything it started. Windows has no signal for a process
// tree, so taskkill (part of Windows) walks it; killing the program alone is the fallback.
// done reports the program's end.
func stopGroup(cmd *exec.Cmd, done <-chan error) {
	if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() != nil {
		cmd.Process.Kill()
	}
	<-done
}

func exitCode(state *os.ProcessState) int { return state.ExitCode() }

// shell prepares a command line for cmd.exe, passed on as it is written: Go's own quoting of
// arguments would change it.
func shell(command string) *exec.Cmd {
	comspec := os.Getenv("COMSPEC")
	if comspec == "" {
		comspec = "cmd.exe"
	}
	cmd := exec.Command(comspec)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: comspec + ` /c "` + command + `"`}
	return cmd
}
