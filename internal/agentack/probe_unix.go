//go:build linux || darwin

package agentack

import (
	"bytes"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const quotaRPC = "exa.language_server_pb.LanguageServerService/RetrieveUserQuotaSummary"

var (
	lsofPort = regexp.MustCompile(`:(\d+) \(LISTEN\)`)
	ssPort   = regexp.MustCompile(`:(\d+)\s`)
)

// agyQuota starts `agy` briefly in a pseudo-terminal and asks its own local server for the
// quota summary (5-hour and weekly buckets per model group). Nothing is typed into the session.
func agyQuota(binary string) *Obj {
	master, slave, err := openPty()
	if err != nil {
		return nil
	}
	defer master.Close()
	cmd := exec.Command(binary)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	slave.Close()
	if err != nil {
		return nil
	}
	go io.Copy(io.Discard, master) // keep the TUI from blocking on a full terminal buffer
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	windows := obj()
	deadline := time.Now().Add(12 * time.Second)
	running := true
	for running && windows.size() == 0 && time.Now().Before(deadline) {
		select {
		case <-done:
			running = false
		case <-time.After(800 * time.Millisecond):
			windows = askQuota(listeningPorts(groupPids(cmd.Process.Pid)))
		}
	}
	if running {
		stopSession(cmd.Process.Pid, done)
	}
	return measured(windows)
}

// askQuota tries each port the CLI listens on, with both shapes of the request it has used.
func askQuota(ports []int) *Obj {
	meta := obj("ideName", "antigravity", "extensionName", "antigravity", "locale", "en", "ideVersion", "1.0.0")
	for _, port := range ports {
		for _, body := range []*Obj{obj("metadata", meta), meta} {
			if data := localRPC(port, quotaRPC, body); data != nil {
				if windows := quotaWindows(data); windows.size() > 0 {
					return windows
				}
			}
		}
	}
	return obj()
}

// stopSession ends the process group: politely first, then not.
func stopSession(leader int, done <-chan error) {
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGKILL} {
		if syscall.Kill(-leader, sig) != nil {
			continue
		}
		select {
		case <-done:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func groupPids(leader int) []int {
	_, out := run(5*time.Second, "ps", "-A", "-o", "pid=,pgid=")
	var pids []int
	for _, line := range lines(out) {
		if f := strings.Fields(line); len(f) >= 2 && f[1] == strconv.Itoa(leader) {
			if pid, err := strconv.Atoi(f[0]); err == nil {
				pids = append(pids, pid)
			}
		}
	}
	if len(pids) == 0 {
		return []int{leader}
	}
	return pids
}

func listeningPorts(pids []int) []int {
	seen := map[int]bool{}
	for _, pid := range pids {
		_, out := run(5*time.Second, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-a", "-p", strconv.Itoa(pid))
		for _, m := range lsofPort.FindAllStringSubmatch(out, -1) {
			port, _ := strconv.Atoi(m[1])
			seen[port] = true
		}
	}
	if len(seen) == 0 {
		_, out := run(5*time.Second, "ss", "-ltnpH")
		for _, line := range lines(out) {
			for _, pid := range pids {
				if m := ssPort.FindStringSubmatch(line); m != nil && strings.Contains(line, fmt.Sprintf("pid=%d,", pid)) {
					port, _ := strconv.Atoi(m[1])
					seen[port] = true
				}
			}
		}
	}
	var ports []int
	for port := range seen {
		ports = append(ports, port)
	}
	sort.Ints(ports)
	return ports
}

// localRPC posts JSON to a CLI's own server on 127.0.0.1 (never leaves the machine, no proxy).
func localRPC(port int, path string, body *Obj) *Obj {
	client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{
		Proxy:           nil,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, // self-signed loopback certificate
	}}
	for _, scheme := range []string{"https", "http"} {
		req, err := http.NewRequest("POST", fmt.Sprintf("%s://127.0.0.1:%d/%s", scheme, port, path), bytes.NewReader([]byte(dumps(body))))
		if err != nil {
			continue
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode < 400 {
			if answer := parseObject(string(data)); answer != nil {
				return answer
			}
		}
	}
	return nil
}
