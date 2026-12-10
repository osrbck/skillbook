package worklog

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// OpenCode, and OpenChamber (a GUI on top of OpenCode that shares its storage). Two layouts:
//
//	JSON files  <data>/storage/{session/<project>/<id>.json, message/<sid>/*.json, part/<mid>/*.json}
//	SQLite      <data>/opencode.db with session, message and part tables (JSON in a `data` column)
//
// <data> is $XDG_DATA_HOME/opencode or ~/.local/share/opencode.

var opencodeAdapter = adapter{name: "opencode", label: "OpenCode / OpenChamber", locate: opencodeLocate, collect: opencodeCollect}

var (
	opencodeEdits  = map[string]bool{"edit": true, "write": true, "patch": true, "multiedit": true, "apply_patch": true}
	opencodeShells = map[string]bool{"bash": true, "shell": true}
)

func opencodeLocate(cfg config) string {
	fromXDG := ""
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		fromXDG = filepath.Join(xdg, "opencode")
	}
	base := firstExisting(cfg.Paths["opencode"], fromXDG, filepath.Join(homeDir(), ".local", "share", "opencode"))
	if base == "" {
		return ""
	}
	if dbs, _ := filepath.Glob(filepath.Join(base, "*.db")); len(dbs) > 0 || isDir(filepath.Join(base, "storage", "session")) {
		return base
	}
	return ""
}

// stamp is the first time found among keys like "time.created" (nested) or "time_created".
func stamp(record obj, keys ...string) (time.Time, bool) {
	for _, key := range keys {
		var value any = record
		for _, part := range strings.Split(key, ".") {
			o, _ := value.(obj)
			value = o[part]
		}
		if value != nil {
			return toTime(value)
		}
	}
	return time.Time{}, false
}

// applyPart adds one part of a message to its session; true when it is this skill's own call.
func applyPart(s *session, part obj, role string, limit int) (self bool) {
	switch kind := text(part, "type"); {
	case kind == "text" && role == "user" && !truthy(part["synthetic"]):
		message := text(part, "text")
		if selfCall(message, "/worklog") {
			return true
		}
		if message != "" && !looksInjected(message) {
			s.addPrompt(cleanPrompt(message, limit))
		}
	case kind == "text" && role == "assistant" && text(part, "text") != "":
		s.lastReply = text(part, "text")
	case kind == "tool":
		tool, input := strings.ToLower(text(part, "tool")), child(child(part, "state"), "input")
		if opencodeEdits[tool] {
			s.addFile(firstText(input, "filePath", "file_path", "path"))
			for _, f := range patchFiles(firstText(input, "patchText", "patch")) {
				s.addFile(f)
			}
		} else if opencodeShells[tool] {
			s.addCommand(text(input, "command"))
		}
	}
	return false
}

func opencodeSession(info obj) *session {
	s := &session{tool: "opencode", id: asString(info["id"]), cwd: firstText(info, "directory", "cwd"),
		title: text(info, "title"), parent: firstText(info, "parentID", "parent_id")}
	if s.parent != "" {
		s.agent = s.title
	}
	return s
}

// outside: the session was last touched before the range, or began after it.
func outside(info obj, start, end time.Time) bool {
	updated, hasUpdated := stamp(info, "time.updated", "time_updated")
	created, hasCreated := stamp(info, "time.created", "time_created")
	return (hasUpdated && updated.Before(start)) || (hasCreated && !created.Before(end))
}

func sortedGlob(pattern string) []string {
	found, _ := filepath.Glob(pattern)
	sort.Strings(found)
	return found
}

func opencodeFiles(base string, start, end time.Time, cfg config, st *stats) []*session {
	var out []*session
	storage := filepath.Join(base, "storage")
	for _, path := range sortedGlob(filepath.Join(storage, "session", "*", "*.json")) {
		info := readObject(path, st)
		if len(info) == 0 || outside(info, start, end) {
			continue
		}
		st.files++
		s := opencodeSession(info)
		for _, messagePath := range sortedGlob(filepath.Join(storage, "message", s.id, "*.json")) {
			message := readObject(messagePath, st)
			ts, ok := stamp(message, "time.created", "time_created")
			if len(message) == 0 || !inRange(ts, ok, start, end) {
				continue
			}
			s.events = append(s.events, ts)
			for _, partPath := range sortedGlob(filepath.Join(storage, "part", asString(message["id"]), "*.json")) {
				if part := readObject(partPath, st); len(part) > 0 && applyPart(s, part, text(message, "role"), cfg.PromptChars) {
					s.dropEvent()
					break
				}
			}
		}
		out = append(out, s)
	}
	return out
}

// opencodeRows reads a table; the JSON in its `data` column is spread into the row, and a
// column that has a value wins over the same key in the JSON.
func opencodeRows(db *sql.DB, table, filter string, ids []string) ([]obj, error) {
	query, args := "SELECT * FROM "+table, []any{}
	if filter != "" && len(ids) > 0 && len(ids) < 900 {
		if columns, err := tableRows(db, "SELECT name FROM pragma_table_info('"+table+"')"); err == nil {
			for _, c := range columns {
				if c["name"] == filter {
					query += " WHERE " + filter + " IN (?" + strings.Repeat(",?", len(ids)-1) + ")"
					for _, id := range ids {
						args = append(args, id)
					}
				}
			}
		}
	}
	rows, err := tableRows(db, query, args...)
	var out []obj
	for _, row := range rows {
		record := obj{}
		if data := blob(row["data"]); data != nil {
			json.Unmarshal(data, &record)
			if record == nil {
				record = obj{}
			}
		}
		for column, value := range row {
			if column == "data" || value == nil {
				continue
			}
			switch v := value.(type) {
			case int64:
				record[column] = float64(v)
			case []byte:
				record[column] = string(v)
			default:
				record[column] = v
			}
		}
		out = append(out, record)
	}
	return out, err
}

func opencodeDatabase(path string, start, end time.Time, cfg config, st *stats) []*session {
	db, err := openReadOnly(path)
	if err != nil {
		st.fail(path, err)
		return nil
	}
	defer db.Close()
	tables, err := tableRows(db, "SELECT name FROM sqlite_master WHERE type='table'")
	if err != nil {
		st.fail(path, err)
		return nil
	}
	present := map[any]bool{}
	for _, t := range tables {
		present[t["name"]] = true
	}
	if !present["session"] || !present["message"] || !present["part"] {
		return nil
	}
	st.files++
	sessions, ids, order := map[string]*session{}, []string{}, []*session{}
	infos, err := opencodeRows(db, "session", "", nil)
	if err != nil {
		st.fail(path, err)
		return nil
	}
	for _, info := range infos {
		if outside(info, start, end) {
			continue
		}
		s := opencodeSession(info)
		sessions[s.id] = s
		ids, order = append(ids, s.id), append(order, s)
	}
	if len(sessions) == 0 {
		return nil
	}
	type message struct {
		s    *session
		role string
	}
	messages := map[string]message{}
	rows, err := opencodeRows(db, "message", "session_id", ids)
	if err != nil {
		st.fail(path, err)
	}
	for _, m := range rows {
		s := sessions[asString(firstNonNil(m["sessionID"], m["session_id"]))]
		ts, ok := stamp(m, "time.created", "time_created")
		if s != nil && inRange(ts, ok, start, end) {
			messages[asString(m["id"])] = message{s, text(m, "role")}
			s.events = append(s.events, ts)
		}
	}
	parts, err := opencodeRows(db, "part", "session_id", ids)
	if err != nil {
		st.fail(path, err)
	}
	for _, part := range parts {
		if m, known := messages[asString(firstNonNil(part["messageID"], part["message_id"]))]; known {
			applyPart(m.s, part, m.role, cfg.PromptChars)
		}
	}
	return order
}

func firstNonNil(values ...any) any {
	for _, v := range values {
		if truthy(v) {
			return v
		}
	}
	return nil
}

func opencodeCollect(base string, start, end time.Time, cfg config, st *stats) []*session {
	var out []*session
	if isDir(filepath.Join(base, "storage", "session")) {
		out = append(out, opencodeFiles(base, start, end, cfg, st)...)
	}
	for _, db := range sortedGlob(filepath.Join(base, "*.db")) {
		out = append(out, opencodeDatabase(db, start, end, cfg, st)...)
	}
	return out
}
