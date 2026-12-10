package worklog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// An adapter reads one tool's own session store. It only reads, it skips a record whose shape
// it does not know instead of failing, and it reports only activity inside [start, end).
type adapter struct {
	name, label string
	// locate is the tool's data folder, "" when the tool is not on this machine.
	locate  func(cfg config) string
	collect func(root string, start, end time.Time, cfg config, st *stats) []*session
}

type stats struct {
	files    int
	errors   []string
	badLines int
}

func (st *stats) fail(path string, err error) {
	st.errors = append(st.errors, filepath.Base(path)+": "+err.Error())
}

var adapters = []adapter{claudeAdapter, codexAdapter, agyAdapter, kiroAdapter, opencodeAdapter}

func adapterNamed(name string) *adapter {
	for i := range adapters {
		if adapters[i].name == name {
			return &adapters[i]
		}
	}
	return nil
}

// selfCall: the user's message is the call of this skill itself.
func selfCall(text string, commands ...string) bool {
	text = strings.TrimSpace(text)
	for _, c := range commands {
		if strings.HasPrefix(text, c) {
			return true
		}
	}
	return false
}

// -- records as the tools write them: JSON of any shape ---------------------------------------

type obj = map[string]any

func child(m obj, key string) obj {
	o, _ := m[key].(obj)
	return o
}

func text(m obj, key string) string {
	s, _ := m[key].(string)
	return s
}

func list(m obj, key string) []any {
	l, _ := m[key].([]any)
	return l
}

// truthy follows the rule of the tools' own language: empty and zero mean no.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case float64:
		return x != 0
	case []any:
		return len(x) > 0
	case obj:
		return len(x) > 0
	}
	return true
}

func firstText(m obj, keys ...string) string {
	for _, k := range keys {
		if s := text(m, k); s != "" {
			return s
		}
	}
	return ""
}

// -- files and folders -------------------------------------------------------------------------

// firstExisting is the first of the paths that exists; "" entries are skipped.
func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(expand(p)); err == nil {
			return expand(p)
		}
	}
	return ""
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

func modifiedSince(path string, start time.Time) bool {
	info, err := os.Stat(path)
	return err == nil && !info.ModTime().Before(start.Truncate(time.Second))
}

// walk calls fn for every file under root whose name matches the pattern: the files of a
// folder first, then its subfolders, so that a session is read before its subagents.
func walk(root, pattern string, fn func(path string)) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, e := range entries {
		if ok, _ := filepath.Match(pattern, e.Name()); ok && !e.IsDir() {
			fn(filepath.Join(root, e.Name()))
		}
	}
	for _, e := range entries {
		if e.IsDir() {
			walk(filepath.Join(root, e.Name()), pattern, fn)
		}
	}
}

// eachRecord calls fn for every JSON object in a file of one object per line; a line that does
// not parse is counted and skipped.
func eachRecord(path string, st *stats, fn func(obj)) {
	fh, err := os.Open(path)
	if err != nil {
		st.fail(path, err)
		return
	}
	defer fh.Close()
	reader := bufio.NewReaderSize(fh, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if line = bytes.TrimSpace(line); len(line) > 0 && line[0] == '{' {
			var record obj
			if json.Unmarshal(bytes.ToValidUTF8(line, []byte("�")), &record) != nil {
				st.badLines++
			} else if record != nil {
				fn(record)
			}
		}
		if err != nil {
			if err != io.EOF {
				st.fail(path, err)
			}
			return
		}
	}
}

func readObject(path string, st *stats) obj {
	data, err := os.ReadFile(path)
	if err != nil {
		st.fail(path, err)
		return nil
	}
	var value any
	if err := json.Unmarshal(bytes.ToValidUTF8(data, []byte("�")), &value); err != nil {
		st.fail(path, err)
		return nil
	}
	o, _ := value.(obj)
	return o
}

var patchLine = regexp.MustCompile(`\*\*\* (?:Update File|Add File|Delete File|Move to): ([^\r\n"]+)`)

// patchFiles are the files an apply_patch body names. The body is either the patch itself or
// the patch inside a string of code, where a line ends in the two characters \n and a
// backslash of a Windows path is written twice.
func patchFiles(body string) []string {
	if !strings.Contains(body, "*** ") {
		return nil
	}
	var out []string
	for _, m := range patchLine.FindAllStringSubmatchIndex(body, -1) {
		name := body[m[2]:m[3]]
		if inString := m[3] < len(body) && body[m[3]] == '"' || strings.Contains(name, `\n*** `); inString {
			name = unescapedLine(name)
		}
		if name = strings.TrimSpace(name); name != "" {
			out = append(out, name)
		}
	}
	return out
}

// unescapedLine is the first line of a text taken from inside a string literal.
func unescapedLine(text string) string {
	var out strings.Builder
	for i := 0; i < len(text); i++ {
		if text[i] != '\\' || i+1 == len(text) {
			out.WriteByte(text[i])
			continue
		}
		i++
		if text[i] == 'n' || text[i] == 'r' {
			break
		}
		out.WriteByte(text[i])
	}
	return out.String()
}

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return fmt.Sprint(v)
}
