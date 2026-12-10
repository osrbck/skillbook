package installer

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// What older versions of agentack left on a machine, cleaned up when the current one is
// installed.

// retireAgentackV1: 0.1 kept its ten roles as global Claude Code subagents. Later versions do
// not use them, and left in place they could be picked up in unrelated projects. Only files
// that are recognizably agentack's are moved, and they are moved to a backup, not deleted.
func (e Env) retireAgentackV1() {
	claude := e.env("CLAUDE_CONFIG_DIR", filepath.Join(e.Home, ".claude"))
	backup := filepath.Join(claude, "backups", "agentack-0.1-agents-"+time.Now().Format("20060102-150405"))
	moved := 0
	for _, role := range []string{"scout", "architect", "contract-guard", "be-go", "be-node", "fe-next", "fe-angular",
		"qa", "reviewer", "decider"} {
		file := filepath.Join(claude, "agents", role+".md")
		data, err := os.ReadFile(file)
		if err != nil || !(bytes.Contains(data, []byte("agentack")) || bytes.Contains(data, []byte("fullstack-workflow"))) {
			continue
		}
		if os.MkdirAll(backup, 0o755) == nil && os.Rename(file, filepath.Join(backup, role+".md")) == nil {
			moved++
		}
	}
	if moved > 0 {
		fmt.Fprintf(e.Stdout, "  moved %d agentack 0.1 subagents to: %s\n", moved, backup)
	}
}

// retireAgentackPreview: previews of 2.0 were installed as "agentack2". Their skill folders
// are removed and the roster they held is kept under the current name.
func (e Env) retireAgentackPreview() {
	for _, t := range e.Targets() {
		old := filepath.Join(t.Dir, "agentack2")
		if _, err := os.Stat(old); err == nil && os.RemoveAll(old) == nil {
			fmt.Fprintf(e.Stdout, "  removed preview: %s\n", old)
		}
	}
	for _, kept := range []struct{ base, file string }{
		{e.env("XDG_CONFIG_HOME", filepath.Join(e.Home, ".config")), "config.json"},
		{e.env("XDG_STATE_HOME", filepath.Join(e.Home, ".local", "state")), "limits.json"},
	} {
		old, now := filepath.Join(kept.base, "agentack2"), filepath.Join(kept.base, "agentack", kept.file)
		data, err := os.ReadFile(filepath.Join(old, kept.file))
		if _, exists := os.Stat(now); err == nil && exists != nil {
			if os.MkdirAll(filepath.Dir(now), 0o755) == nil && os.WriteFile(now, data, 0o644) == nil && kept.file == "config.json" {
				fmt.Fprintf(e.Stdout, "  kept your roster: %s\n", now)
			}
		}
		os.RemoveAll(old)
	}
}

// noteOldStatusLine: a Claude Code status line set up by agentack's Python helper points at a
// script this install has just removed. Changing the user's settings is `hook install`'s job,
// so say how to run it.
func (e Env) noteOldStatusLine() {
	settings := filepath.Join(e.env("CLAUDE_CONFIG_DIR", filepath.Join(e.Home, ".claude")), "settings.json")
	data, err := os.ReadFile(settings)
	if err != nil || !strings.Contains(string(data), "agentack.py statusline") {
		return
	}
	fmt.Fprintf(e.Stdout, "  note: your Claude Code status line still calls the old agentack.py, which is gone.\n"+
		"        Point it at this program:  \"%s\" agentack hook install\n", filepath.ToSlash(e.BinPath()))
}
