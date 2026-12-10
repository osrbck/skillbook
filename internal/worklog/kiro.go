package worklog

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Kiro IDE and CLI: ~/.kiro/sessions/<workspace-hash>/sess_<uuid>/ with session.json and
// messages.jsonl.

var kiroAdapter = adapter{name: "kiro", label: "Kiro", locate: kiroLocate, collect: kiroCollect}

var (
	kiroEdits = map[string]bool{"fs_write": true, "fs_append": true, "fs_create": true, "str_replace": true,
		"strReplace": true, "create_file": true, "write_file": true, "edit_file": true, "delete_file": true,
		"fs_delete": true, "apply_patch": true}
	kiroShells = map[string]bool{"execute_bash": true, "executeBash": true, "run_command": true, "shell": true}
	kiroNoise  = map[string]bool{"session_metadata": true, "usage_summary": true, "context_snapshot": true}
)

func kiroLocate(cfg config) string {
	base := firstExisting(cfg.Paths["kiro"], os.Getenv("KIRO_HOME"), filepath.Join(homeDir(), ".kiro"))
	if base != "" && isDir(filepath.Join(base, "sessions")) {
		return filepath.Join(base, "sessions")
	}
	return ""
}

func kiroCollect(root string, start, end time.Time, cfg config, st *stats) []*session {
	var out []*session
	found, _ := filepath.Glob(filepath.Join(root, "*", "sess_*", "session.json"))
	for _, metaPath := range found {
		meta := readObject(metaPath, st)
		if len(meta) == 0 {
			continue
		}
		created, hasCreated := toTime(meta["createdAt"])
		modified, hasModified := toTime(meta["lastModifiedAt"])
		if (hasModified && modified.Before(start)) || (hasCreated && !created.Before(end)) {
			continue
		}
		dir := filepath.Dir(metaPath)
		messages := filepath.Join(dir, "messages.jsonl")
		if !isFile(messages) {
			continue
		}
		st.files++
		paths := list(meta, "workspacePaths")
		if len(paths) == 0 {
			paths = list(meta, "rootPaths")
		}
		title := text(meta, "title")
		s := &session{tool: "kiro", id: text(meta, "id")}
		if s.id == "" {
			s.id = filepath.Base(dir)
		}
		if len(paths) > 0 {
			s.cwd, _ = paths[0].(string)
		}
		if title != "New Session" {
			s.title = title
		}
		if rootID := text(meta, "rootConversationId"); rootID != "" && rootID != s.id {
			s.parent = rootID
			workflow := child(child(child(meta, "_meta"), "kiro"), "workflow")
			if s.agent = text(workflow, "workflowName"); s.agent == "" {
				s.agent, _, _ = strings.Cut(title, " · ")
			}
			if s.agent == "" {
				s.agent = text(meta, "agentMode")
			}
		}
		eachRecord(messages, st, func(r obj) {
			ts, ok := toTime(r["timestamp"])
			if !inRange(ts, ok, start, end) {
				return
			}
			p := child(r, "payload")
			kind := text(p, "type")
			if kiroNoise[kind] {
				return
			}
			s.events = append(s.events, ts)
			switch kind {
			case "user":
				tags := child(child(p, "_meta"), "kiro")
				if _, typed := tags["userMessageTag"]; !typed || tags["notification"] != nil ||
					truthy(tags["syntheticUserMessageReason"]) {
					return
				}
				message := text(p, "content")
				if message == "" || looksInjected(message) {
					return
				}
				if selfCall(message, "/worklog") {
					s.dropEvent()
					return
				}
				s.addPrompt(cleanPrompt(message, cfg.PromptChars))
			case "tool_call":
				name, args := text(p, "toolName"), child(p, "args")
				if text(p, "kind") == "edit" || kiroEdits[name] {
					s.addFile(firstText(args, "path", "filePath", "file_path"))
					for _, extra := range list(args, "paths") {
						if path, isText := extra.(string); isText {
							s.addFile(path)
						}
					}
				} else if text(p, "kind") == "execute" || kiroShells[name] {
					s.addCommand(text(args, "command"))
				}
			case "assistant":
				if reply := text(p, "content"); text(p, "operationType") != "Reasoning" && strings.TrimSpace(reply) != "" {
					s.lastReply = reply
				}
			}
		})
		out = append(out, s)
	}
	return out
}
