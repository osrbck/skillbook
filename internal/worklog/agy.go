package worklog

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Antigravity (app, IDE and CLI): ~/.gemini/antigravity*/conversations/<id>.db.
//
// Each conversation is an SQLite file. Its `steps` table holds one protobuf message per step in
// `step_payload` and the step's metadata in `metadata`. There is no published schema, so this
// adapter reads only what has been verified and skips everything else:
//
//	metadata  1.1   time of the step (seconds)
//	          4     the tool call of the step: 4.2 its name, 4.3 its arguments as JSON
//	payload   19.2  the user's request          (step_type 14)
//	          20.1  the agent's visible answer  (step_type 15)
//	trajectory_metadata_blob.data  1.1  the workspace as a file:// URI

var agyAdapter = adapter{name: "agy", label: "Antigravity", locate: agyLocate, collect: agyCollect}

const agyUserStep, agyAnswerStep = 14, 15

var driveSlash = regexp.MustCompile(`^/[A-Za-z]:/`)

func agyConversations(base string) []string {
	found, _ := filepath.Glob(filepath.Join(base, "antigravity*", "conversations"))
	return found
}

func agyLocate(cfg config) string {
	base := firstExisting(cfg.Paths["agy"], filepath.Join(homeDir(), ".gemini"))
	for _, dir := range agyConversations(base) {
		if base != "" && isDir(dir) {
			return base
		}
	}
	return ""
}

// field is one field of a protobuf message: a number, or bytes that may be a message, a text
// or anything else.
type field struct {
	number int
	isInt  bool
	n      uint64
	bytes  []byte
}

// fields reads one protobuf message; nil when the bytes are not one.
func fields(buf []byte) []field {
	var out []field
	i := 0
	varint := func() (uint64, bool) {
		var value uint64
		for shift := uint(0); i < len(buf); shift += 7 {
			b := buf[i]
			i++
			value |= uint64(b&0x7f) << shift
			if b&0x80 == 0 {
				return value, true
			}
		}
		return 0, false
	}
	take := func(size uint64) ([]byte, bool) {
		if size > uint64(len(buf)-i) {
			return nil, false
		}
		part := buf[i : i+int(size)]
		i += int(size)
		return part, true
	}
	for i < len(buf) {
		key, ok := varint()
		if !ok {
			return nil
		}
		f := field{number: int(key >> 3)}
		switch key & 7 {
		case 0:
			f.n, ok = varint()
			f.isInt = true
		case 2:
			var size uint64
			if size, ok = varint(); ok {
				f.bytes, ok = take(size)
			}
		case 1:
			f.bytes, ok = take(8)
		case 5:
			f.bytes, ok = take(4)
		default:
			ok = false
		}
		if !ok {
			return nil
		}
		out = append(out, f)
	}
	return out
}

// at returns every value at a path of field numbers: at(meta, 4, 2).
func at(buf []byte, path ...int) []field {
	level := []field{{bytes: buf}}
	for _, number := range path {
		var next []field
		for _, parent := range level {
			if parent.isInt {
				continue
			}
			for _, f := range fields(parent.bytes) {
				if f.number == number {
					next = append(next, f)
				}
			}
		}
		level = next
	}
	return level
}

func textAt(buf []byte, path ...int) string {
	for _, f := range at(buf, path...) {
		if !f.isInt && len(f.bytes) > 0 {
			return strings.ToValidUTF8(string(f.bytes), "\ufffd")
		}
	}
	return ""
}

func blob(v any) []byte {
	switch b := v.(type) {
	case []byte:
		return b
	case string:
		return []byte(b)
	}
	return nil
}

func number(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case float64:
		return int64(n), true
	}
	return 0, false
}

// agyWorkspace is the folder the conversation worked in.
func agyWorkspace(rows []map[string]any) string {
	if len(rows) == 0 {
		return ""
	}
	uri := textAt(blob(rows[0]["data"]), 1, 1)
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return ""
	}
	if path := parsed.Path; driveSlash.MatchString(path) {
		return filepath.FromSlash(path[1:]) // /C:/work → C:\work
	}
	return filepath.FromSlash(parsed.Path)
}

func agyCollect(base string, start, end time.Time, cfg config, st *stats) []*session {
	var out []*session
	var files []string
	for _, dir := range agyConversations(base) {
		found, _ := filepath.Glob(filepath.Join(dir, "*.db"))
		files = append(files, found...)
	}
	for _, path := range files {
		if !modifiedSince(path, start) {
			continue
		}
		st.files++
		db, err := openReadOnly(path)
		if err != nil {
			st.fail(path, err)
			continue
		}
		workspace, _ := tableRows(db, "SELECT data FROM trajectory_metadata_blob LIMIT 1")
		steps, err := tableRows(db, "SELECT step_type, metadata, step_payload FROM steps ORDER BY idx")
		db.Close()
		if err != nil {
			st.fail(path, err)
			continue
		}
		s := &session{tool: "agy", id: strings.TrimSuffix(filepath.Base(path), ".db"), cwd: agyWorkspace(workspace)}
		for _, step := range steps {
			meta, payload := blob(step["metadata"]), blob(step["step_payload"])
			var ts time.Time
			ok := false
			for _, f := range at(meta, 1, 1) {
				if f.isInt {
					if f.n != 0 {
						ts, ok = toTime(float64(f.n))
					}
					break
				}
			}
			if !inRange(ts, ok, start, end) {
				continue
			}
			s.events = append(s.events, ts)
			switch kind, _ := number(step["step_type"]); kind {
			case agyUserStep:
				message := textAt(payload, 19, 2)
				if message == "" || looksInjected(message) {
					continue
				}
				if selfCall(message, "/worklog") {
					s.dropEvent()
					continue
				}
				s.addPrompt(cleanPrompt(message, cfg.PromptChars))
			case agyAnswerStep:
				if answer := textAt(payload, 20, 1); strings.TrimSpace(answer) != "" {
					s.lastReply = answer
				}
			}
			for _, call := range at(meta, 4) {
				if call.isInt {
					continue
				}
				var args obj
				if raw := textAt(call.bytes, 3); raw == "" || json.Unmarshal([]byte(raw), &args) != nil {
					continue
				}
				s.addFile(text(args, "TargetFile"))     // write_to_file, replace_file_content …
				s.addCommand(text(args, "CommandLine")) // run_command
				if s.cwd == "" {
					s.cwd = text(args, "Cwd")
				}
			}
		}
		out = append(out, s)
	}
	return out
}
