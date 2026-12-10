package worklog

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Claude Code: ~/.claude/projects/<encoded-cwd>/<session>.jsonl, with the transcripts of its
// subagents in <session>/subagents/*.jsonl.

var claudeAdapter = adapter{name: "claude", label: "Claude Code", locate: claudeLocate, collect: claudeCollect}

var (
	claudeEdits  = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "str_replace_based_edit_tool": true}
	claudeShells = map[string]bool{"Bash": true, "PowerShell": true}
	commandName  = regexp.MustCompile(`<command-name>\s*(/?[^<\s]+)\s*</command-name>`)
	commandArgs  = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
)

func claudeLocate(cfg config) string {
	base := firstExisting(cfg.Paths["claude"], os.Getenv("CLAUDE_CONFIG_DIR"), filepath.Join(homeDir(), ".claude"))
	if base != "" && isDir(filepath.Join(base, "projects")) {
		return filepath.Join(base, "projects")
	}
	return ""
}

// claudeUserText is what the user typed; a message that only carries a tool's result is not
// one.
func claudeUserText(content any) string {
	switch c := content.(type) {
	case string:
		return c
	case []any:
		var parts []string
		for _, item := range c {
			part, _ := item.(obj)
			if text(part, "type") == "tool_result" {
				return ""
			}
			if text(part, "type") == "text" {
				parts = append(parts, text(part, "text"))
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

// claudePrompt writes a slash command as "/name args" and says whether it is this skill's own.
func claudePrompt(message string) (prompt string, self bool) {
	if m := commandName.FindStringSubmatch(message); m != nil {
		name := m[1]
		if !strings.HasPrefix(name, "/") {
			name = "/" + name
		}
		args := ""
		if a := commandArgs.FindStringSubmatch(message); a != nil {
			args = strings.TrimSpace(a[1])
		}
		return strings.TrimSpace(name + " " + args), name == "/worklog"
	}
	if strings.Contains(message, "<local-command-stdout>") || strings.HasPrefix(message, "Caveat: The messages below") {
		return "", false
	}
	return message, selfCall(message, "/worklog")
}

func claudeCollect(root string, start, end time.Time, cfg config, st *stats) []*session {
	sessions, order := map[string]*session{}, []*session{}
	walk(root, "*.jsonl", func(path string) {
		if !modifiedSince(path, start) {
			return
		}
		st.files++
		eachRecord(path, st, func(r obj) {
			kind, id := text(r, "type"), text(r, "sessionId")
			if (kind != "user" && kind != "assistant") || id == "" {
				return
			}
			ts, ok := toTime(r["timestamp"])
			if !inRange(ts, ok, start, end) {
				return
			}
			s := sessions[id]
			if s == nil {
				s = &session{tool: "claude", id: id}
				sessions[id] = s
				order = append(order, s)
			}
			if s.cwd == "" {
				s.cwd = text(r, "cwd")
			}
			if branch := text(r, "gitBranch"); branch != "" && branch != "HEAD" {
				s.branch = branch
			}
			s.events = append(s.events, ts)
			content := child(r, "message")["content"]

			if kind == "user" {
				if truthy(r["isMeta"]) || truthy(r["isSidechain"]) || truthy(r["isCompactSummary"]) {
					return
				}
				message := claudeUserText(content)
				if message == "" || looksInjected(message) {
					return
				}
				prompt, self := claudePrompt(message)
				if self {
					s.dropEvent()
					return
				}
				s.addPrompt(cleanPrompt(prompt, cfg.PromptChars))
				return
			}

			parts, _ := content.([]any)
			for _, item := range parts {
				part, _ := item.(obj)
				switch text(part, "type") {
				case "tool_use":
					name, input := text(part, "name"), child(part, "input")
					if claudeEdits[name] {
						s.addFile(firstText(input, "file_path", "notebook_path", "path"))
					} else if claudeShells[name] {
						s.addCommand(text(input, "command"))
					}
				case "text":
					if reply := text(part, "text"); reply != "" && !truthy(r["isSidechain"]) {
						s.lastReply = reply
					}
				}
			}
		})
	})
	return order
}
