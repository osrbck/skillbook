package worklog

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Codex CLI and IDE: ~/.codex/sessions/YYYY/MM/DD/rollout-<time>-<id>.jsonl.

var codexAdapter = adapter{name: "codex", label: "Codex", locate: codexLocate, collect: codexCollect}

var (
	rolloutTime = regexp.MustCompile(`rollout-(\d{4}-\d{2}-\d{2}T\d{2}-\d{2}-\d{2})`)
	jsCommand   = regexp.MustCompile(`(?s)exec_command\(\s*\{\s*"?cmd"?\s*:\s*("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|` + "`[^`]*`)")
)

func codexLocate(cfg config) string {
	base := firstExisting(cfg.Paths["codex"], os.Getenv("CODEX_HOME"), filepath.Join(homeDir(), ".codex"))
	if base != "" && isDir(filepath.Join(base, "sessions")) {
		return base
	}
	return ""
}

func codexTitles(root string, st *stats) map[string]string {
	titles := map[string]string{}
	if index := filepath.Join(root, "session_index.jsonl"); isFile(index) {
		eachRecord(index, st, func(r obj) {
			if id, name := text(r, "id"), text(r, "thread_name"); id != "" && name != "" {
				titles[id] = name
			}
		})
	}
	return titles
}

// unquote reads a JavaScript string literal.
func unquote(literal string) string {
	inner := literal[1 : len(literal)-1]
	if literal[0] == '`' {
		return inner
	}
	quoted := literal
	if literal[0] == '\'' {
		quoted = `"` + strings.ReplaceAll(inner, `"`, `\"`) + `"`
	}
	var s string
	if json.Unmarshal([]byte(quoted), &s) != nil {
		return inner
	}
	return s
}

// codexCommands are the shell commands a tool call ran.
func codexCommands(body string) []string {
	var commands []string
	for _, m := range jsCommand.FindAllStringSubmatch(body, -1) {
		commands = append(commands, unquote(m[1]))
	}
	if len(commands) > 0 || !strings.HasPrefix(strings.TrimLeft(body, " \t\r\n"), "{") {
		return commands
	}
	var args obj // the older `shell` tool: {"command": ["bash", "-lc", "..."]}
	if json.Unmarshal([]byte(body), &args) != nil {
		return nil
	}
	command := args["command"]
	if !truthy(command) {
		command = args["cmd"]
	}
	switch c := command.(type) {
	case string:
		commands = append(commands, c)
	case []any:
		if len(c) == 0 {
			break
		}
		if len(c) > 2 && (c[1] == "-lc" || c[1] == "-c") {
			commands = append(commands, asString(c[len(c)-1]))
			break
		}
		words := make([]string, len(c))
		for i, w := range c {
			words[i] = asString(w)
		}
		commands = append(commands, strings.Join(words, " "))
	}
	return commands
}

func codexCollect(root string, start, end time.Time, cfg config, st *stats) []*session {
	titles := codexTitles(root, st)
	sessions, order := map[string]*session{}, []*session{}
	read := func(path string) {
		if m := rolloutTime.FindStringSubmatch(filepath.Base(path)); m != nil {
			if began, err := time.ParseInLocation("2006-01-02T15-04-05", m[1], time.Local); err == nil && !began.Before(end) {
				return
			}
		}
		if !modifiedSince(path, start) {
			return
		}
		st.files++
		var s *session
		eachRecord(path, st, func(r obj) {
			kind, p := text(r, "type"), child(r, "payload")
			if kind == "session_meta" {
				if s != nil {
					return // a later one describes the thread this one was forked from
				}
				id := text(p, "id")
				if id == "" {
					id = strings.TrimSuffix(filepath.Base(path), ".jsonl")
				}
				if s = sessions[id]; s == nil {
					s = &session{tool: "codex", id: id}
					sessions[id] = s
					order = append(order, s)
				}
				if cwd := text(p, "cwd"); cwd != "" {
					s.cwd = cwd
				}
				if branch := text(child(p, "git"), "branch"); branch != "" {
					s.branch = branch
				}
				if title := titles[id]; title != "" {
					s.title = title
				}
				if text(p, "thread_source") == "subagent" || truthy(p["agent_path"]) {
					s.parent = firstText(p, "session_id", "parent_thread_id")
					agentPath := text(p, "agent_path")
					if s.agent = agentPath[strings.LastIndex(agentPath, "/")+1:]; s.agent == "" {
						s.agent = text(p, "agent_nickname")
					}
					if s.parent == s.id {
						s.parent = ""
					}
					if s.title == "" {
						s.title = titles[s.parent]
					}
				}
				return
			}
			if s == nil || (kind != "response_item" && kind != "event_msg") {
				return
			}
			ts, ok := toTime(r["timestamp"])
			if !inRange(ts, ok, start, end) {
				return
			}
			what := text(p, "type")
			if what == "token_count" {
				return
			}
			s.events = append(s.events, ts)

			switch {
			case what == "message" && text(p, "role") == "user":
				if truthy(child(r, "metadata")["inherited_user_message"]) || s.parent != "" {
					return
				}
				if kinds, given := child(p, "internal_chat_message_metadata_passthrough")["content_item_kinds"]; given && kinds != nil {
					typed := false
					items, _ := kinds.([]any)
					for _, k := range items {
						typed = typed || k == "user.text"
					}
					if !typed {
						return
					}
				}
				var parts []string
				for _, item := range list(p, "content") {
					if part, _ := item.(obj); text(part, "type") == "input_text" {
						parts = append(parts, text(part, "text"))
					}
				}
				message := strings.Join(parts, "\n")
				if message == "" || looksInjected(message) {
					return
				}
				if selfCall(message, "/worklog", "$worklog") {
					s.dropEvent()
					return
				}
				s.addPrompt(cleanPrompt(message, cfg.PromptChars))
			case what == "custom_tool_call" || what == "function_call" || what == "local_shell_call":
				body := ""
				for _, key := range []string{"input", "arguments"} {
					if v := p[key]; truthy(v) {
						if s, isText := v.(string); isText {
							body = s
						} else if encoded, err := json.Marshal(v); err == nil {
							body = string(encoded)
						}
						break
					}
				}
				for _, f := range patchFiles(body) {
					s.addFile(f)
				}
				if command := list(child(p, "action"), "command"); len(command) > 0 {
					s.addCommand(asString(command[len(command)-1]))
				}
				if text(p, "name") != "apply_patch" {
					for _, c := range codexCommands(body) {
						s.addCommand(c)
					}
				}
			case what == "task_complete" && text(p, "last_agent_message") != "":
				s.lastReply = text(p, "last_agent_message")
			case what == "message" && text(p, "role") == "assistant" && text(p, "phase") == "final_answer":
				var parts []string
				for _, item := range list(p, "content") {
					if part, isObject := item.(obj); isObject {
						parts = append(parts, text(part, "text"))
					}
				}
				if reply := strings.Join(parts, "\n"); reply != "" {
					s.lastReply = reply
				}
			}
		})
	}
	for _, sub := range []string{"sessions", "archived_sessions"} {
		if dir := filepath.Join(root, sub); isDir(dir) {
			walk(dir, "rollout-*.jsonl", read)
		}
	}
	return order
}
