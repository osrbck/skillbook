package deepsearch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Everything this helper prints and stores is JSON that a person or an agent reads: the config,
// a run's crew and state, every answer. A dict keeps its keys in the order they were set, so a
// file read and written back does not get shuffled and an answer always starts with `ok`.
// Values are nil, bool, int, float64, string, lists ([]any, []string, []*dict) and *dict.
type dict struct {
	keys []string
	vals map[string]any
}

// obj builds a dict from key, value pairs.
func obj(pairs ...any) *dict {
	d := &dict{vals: map[string]any{}}
	for i := 0; i+1 < len(pairs); i += 2 {
		d.set(pairs[i].(string), pairs[i+1])
	}
	return d
}

func (d *dict) set(key string, value any) *dict {
	if sub, ok := value.(*dict); ok && sub == nil {
		value = nil // a missing object is null, not a typed nothing
	}
	if _, known := d.vals[key]; !known {
		d.keys = append(d.keys, key)
	}
	d.vals[key] = value
	return d
}

// get is nil for a missing key, and for every key of a dict that is not there.
func (d *dict) get(key string) any {
	if d == nil {
		return nil
	}
	return d.vals[key]
}

func (d *dict) has(key string) bool {
	if d == nil {
		return false
	}
	_, known := d.vals[key]
	return known
}

func (d *dict) del(key string) {
	if !d.has(key) {
		return
	}
	delete(d.vals, key)
	for i, k := range d.keys {
		if k == key {
			d.keys = append(d.keys[:i:i], d.keys[i+1:]...)
			return
		}
	}
}

func (d *dict) names() []string {
	if d == nil {
		return nil
	}
	return d.keys
}

func (d *dict) str(key string) string {
	s, _ := d.get(key).(string)
	return s
}

func (d *dict) sub(key string) *dict {
	s, _ := d.get(key).(*dict)
	return s
}

func (d *dict) num(key string, fallback int) int {
	switch n := d.get(key).(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return fallback
}

func (d *dict) float(key string) float64 {
	switch n := d.get(key).(type) {
	case int:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

func (d *dict) is(key string) bool { return truthy(d.get(key)) }

// update sets every key of extra, like a later setting that overrides an earlier one.
func (d *dict) update(extra *dict) *dict {
	for _, k := range extra.names() {
		d.set(k, extra.vals[k])
	}
	return d
}

func (d *dict) copy() *dict { return obj().update(d) }

// truthy: nothing, false, zero and empty count as no.
func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x != ""
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case []*dict:
		return len(x) > 0
	case *dict:
		return len(x.names()) > 0
	}
	return true
}

// strs reads a list of strings, whether it was just built or came out of a file.
func strs(v any) []string {
	switch list := v.(type) {
	case []string:
		return list
	case []any:
		found := []string{}
		for _, item := range list {
			if s, ok := item.(string); ok {
				found = append(found, s)
			}
		}
		return found
	}
	return nil
}

// dicts reads a list of objects, whether it was just built or came out of a file.
func dicts(v any) []*dict {
	switch list := v.(type) {
	case []*dict:
		return list
	case []any:
		found := []*dict{}
		for _, item := range list {
			if d, ok := item.(*dict); ok {
				found = append(found, d)
			}
		}
		return found
	}
	return nil
}

// clone copies a value all the way down.
func clone(v any) any {
	switch x := v.(type) {
	case *dict:
		c := obj()
		for _, k := range x.names() {
			c.set(k, clone(x.vals[k]))
		}
		return c
	case []any:
		c := make([]any, len(x))
		for i, item := range x {
			c[i] = clone(item)
		}
		return c
	}
	return v
}

// merged lays extra over base, object by object.
func merged(base, extra *dict) *dict {
	out := base.copy()
	for _, k := range extra.names() {
		v := extra.vals[k]
		if sub, ok := v.(*dict); ok && out.sub(k) != nil {
			v = merged(out.sub(k), sub)
		}
		out.set(k, v)
	}
	return out
}

// -- reading ----------------------------------------------------------------------------------

func parseValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '[' {
			list := []any{}
			for dec.More() {
				item, err := parseValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			_, err = dec.Token()
			return list, err
		}
		d := obj()
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			value, err := parseValue(dec)
			if err != nil {
				return nil, err
			}
			d.set(key.(string), value)
		}
		_, err = dec.Token()
		return d, err
	case json.Number:
		if n, err := strconv.Atoi(t.String()); err == nil {
			return n, nil
		}
		f, err := t.Float64()
		return f, err
	}
	return tok, nil
}

// parseJSON reads one JSON value and nothing after it.
func parseJSON(text string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	value, err := parseValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("text after the JSON value")
	}
	return value, nil
}

// parseObject is the JSON object in text, or nil when text is anything else.
func parseObject(text string) *dict {
	value, err := parseJSON(text)
	if err != nil {
		return nil
	}
	d, _ := value.(*dict)
	return d
}

// readJSON is the object a file holds, or nil when there is no such file or it holds
// something else.
func readJSON(path string) *dict {
	var data []byte
	if patiently(func() (err error) { data, err = os.ReadFile(path); return }) != nil {
		return nil
	}
	return parseObject(string(data))
}

// patiently does something to a file that another process of this helper may be reading or
// replacing right now. Windows refuses that for the moment it lasts (an agent's record is
// written by its own process and read by `wait`), so there it is tried again for half a second.
func patiently(do func() error) error {
	err := do()
	for i := 0; i < 20 && err != nil && runtime.GOOS == "windows" && !errors.Is(err, fs.ErrNotExist); i++ {
		time.Sleep(25 * time.Millisecond)
		err = do()
	}
	return err
}

// -- writing ----------------------------------------------------------------------------------

func quote(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r) // text in any language stays readable
			}
		}
	}
	b.WriteByte('"')
}

// number writes a float so that it reads back as a float: 0.0, not 0.
func number(f float64) string {
	if abs := math.Abs(f); abs != 0 && (abs < 1e-4 || abs >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

func write(b *strings.Builder, v any, indent string) {
	inner := indent + "  "
	list := func(count int, item func(i int)) {
		if count == 0 {
			b.WriteString("[]")
			return
		}
		b.WriteString("[\n")
		for i := 0; i < count; i++ {
			b.WriteString(inner)
			item(i)
			if i+1 < count {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "]")
	}
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(number(x))
	case string:
		quote(b, x)
	case []any:
		list(len(x), func(i int) { write(b, x[i], inner) })
	case []string:
		list(len(x), func(i int) { quote(b, x[i]) })
	case []*dict:
		list(len(x), func(i int) { write(b, x[i], inner) })
	case *dict:
		if len(x.names()) == 0 {
			b.WriteString("{}")
			return
		}
		b.WriteString("{\n")
		for i, k := range x.keys {
			b.WriteString(inner)
			quote(b, k)
			b.WriteString(": ")
			write(b, x.vals[k], inner)
			if i+1 < len(x.keys) {
				b.WriteByte(',')
			}
			b.WriteByte('\n')
		}
		b.WriteString(indent + "}")
	default:
		panic(fmt.Sprintf("deepsearch: no JSON for %T", v))
	}
}

// toJSON prints a value over several lines, two spaces a level.
func toJSON(v any) string {
	var b strings.Builder
	write(&b, v, "")
	return b.String()
}

// inline prints a value as it was read or built from obj, on one line: for a line protocol, and
// for quoting what a CLI said.
func inline(v any) string {
	switch x := v.(type) {
	case []any:
		parts := []string{}
		for _, item := range x {
			parts = append(parts, inline(item))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case *dict:
		parts := []string{}
		for _, k := range x.names() {
			parts = append(parts, toJSON(k)+": "+inline(x.vals[k]))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	return toJSON(v)
}

// writeJSON replaces a file in one step, so that a reader never sees half of it.
func writeJSON(path string, data *dict) {
	must(os.MkdirAll(filepath.Dir(path), 0o777))
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".")
	must(err)
	_, err = tmp.WriteString(toJSON(data) + "\n")
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = patiently(func() error { return os.Rename(tmp.Name(), path) })
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	must(err)
}
