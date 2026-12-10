package agentack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Obj is a JSON object that keeps its keys in the order they were added. The config, the
// project file and every answer are read and written by people and by other tools, so the
// order they see must not change from one run to the next.
type Obj struct {
	keys []string
	vals map[string]any
}

// obj builds an object from key, value pairs.
func obj(kv ...any) *Obj {
	o := &Obj{vals: map[string]any{}}
	for i := 0; i+1 < len(kv); i += 2 {
		o.set(kv[i].(string), kv[i+1])
	}
	return o
}

// set adds a key or replaces its value; a key that exists keeps its place.
func (o *Obj) set(key string, value any) *Obj {
	if _, ok := o.vals[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.vals[key] = value
	return o
}

// get returns nil for a missing key and for a missing object, so lookups can be chained.
func (o *Obj) get(key string) any {
	if o == nil {
		return nil
	}
	return o.vals[key]
}

func (o *Obj) has(key string) bool {
	if o == nil {
		return false
	}
	_, ok := o.vals[key]
	return ok
}

func (o *Obj) del(key string) {
	if !o.has(key) {
		return
	}
	delete(o.vals, key)
	for i, k := range o.keys {
		if k == key {
			o.keys = append(o.keys[:i:i], o.keys[i+1:]...)
			return
		}
	}
}

func (o *Obj) names() []string {
	if o == nil {
		return nil
	}
	return o.keys
}

func (o *Obj) size() int { return len(o.names()) }

func (o *Obj) str(key string) string { return text(o.get(key)) }
func (o *Obj) obj(key string) *Obj   { return asObj(o.get(key)) }
func (o *Obj) list(key string) []any { return asList(o.get(key)) }
func (o *Obj) truthy(key string) bool {
	return truthy(o.get(key))
}

// child returns the object under key, adding an empty one when there is none.
func (o *Obj) child(key string) *Obj {
	if c := o.obj(key); c != nil {
		return c
	}
	c := obj()
	o.set(key, c)
	return c
}

// first returns the value of the first of these keys the object has, even when it is null.
func (o *Obj) first(keys ...string) any {
	for _, k := range keys {
		if o.has(k) {
			return o.get(k)
		}
	}
	return nil
}

// clone copies the object one level deep.
func (o *Obj) clone() *Obj {
	c := obj()
	for _, k := range o.names() {
		c.set(k, o.vals[k])
	}
	return c
}

// with returns a copy with these keys set.
func (o *Obj) with(kv ...any) *Obj {
	c := o.clone()
	for i := 0; i+1 < len(kv); i += 2 {
		c.set(kv[i].(string), kv[i+1])
	}
	return c
}

// plus returns a copy with another object's keys laid over it.
func (o *Obj) plus(other *Obj) *Obj {
	c := o.clone()
	for _, k := range other.names() {
		c.set(k, other.vals[k])
	}
	return c
}

// -- loose values --------------------------------------------------------------------------

func asObj(v any) *Obj {
	o, _ := v.(*Obj)
	return o
}

func asList(v any) []any {
	switch l := v.(type) {
	case []any:
		return l
	case []string:
		out := make([]any, len(l))
		for i, s := range l {
			out[i] = s
		}
		return out
	case []*Obj:
		out := make([]any, len(l))
		for i, o := range l {
			out[i] = o
		}
		return out
	}
	return nil
}

// text is the value when it is a string, else "".
func text(v any) string {
	s, _ := v.(string)
	return s
}

// strs keeps the strings of a list.
func strs(v any) []string {
	out := []string{}
	for _, item := range asList(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func objs(v any) []*Obj {
	out := []*Obj{}
	for _, item := range asList(v) {
		if o := asObj(item); o != nil {
			out = append(out, o)
		}
	}
	return out
}

// number reads a JSON number, or a string that holds one.
func number(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

func integer(v any) int {
	f, _ := number(v)
	return int(f)
}

// truthy: null, false, zero and anything empty count as "not there".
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
	case *Obj:
		return x.size() > 0
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case []*Obj:
		return len(x) > 0
	}
	return true
}

// show writes a value the way it reads inside a sentence.
func show(v any) string {
	switch x := v.(type) {
	case nil:
		return "None"
	case string:
		return x
	case bool:
		if x {
			return "True"
		}
		return "False"
	case int:
		return strconv.Itoa(x)
	case float64:
		return floatText(x)
	}
	return dumps(v)
}

// same compares two JSON values; the order of an object's keys does not count.
func same(a, b any) bool { return fingerprint(a) == fingerprint(b) }

func fingerprint(v any) string {
	var b strings.Builder
	switch x := v.(type) {
	case *Obj:
		if x == nil {
			return "null"
		}
		keys := append([]string{}, x.keys...)
		sort.Strings(keys)
		b.WriteString("{")
		for _, k := range keys {
			b.WriteString(quote(k) + ":" + fingerprint(x.vals[k]) + ",")
		}
		b.WriteString("}")
	case []any, []string, []*Obj:
		b.WriteString("[")
		for _, item := range asList(x) {
			b.WriteString(fingerprint(item) + ",")
		}
		b.WriteString("]")
	default:
		return dumps(v)
	}
	return b.String()
}

// -- reading -------------------------------------------------------------------------------

// parseJSON reads one JSON value, keeping the key order of its objects.
func parseJSON(data string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(data))
	dec.UseNumber()
	v, err := readValue(dec)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("more than one JSON value")
	}
	return v, nil
}

// parseObject is parseJSON for text that must be an object; nil when it is anything else.
func parseObject(data string) *Obj {
	v, err := parseJSON(data)
	if err != nil {
		return nil
	}
	return asObj(v)
}

func readValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		if t == '{' {
			return readObject(dec)
		}
		return readList(dec)
	case json.Number:
		if n, err := strconv.Atoi(t.String()); err == nil {
			return n, nil
		}
		f, err := t.Float64()
		return f, err
	}
	return tok, nil
}

func readObject(dec *json.Decoder) (any, error) {
	o := obj()
	for dec.More() {
		key, err := dec.Token()
		if err != nil {
			return nil, err
		}
		value, err := readValue(dec)
		if err != nil {
			return nil, err
		}
		o.set(key.(string), value)
	}
	_, err := dec.Token()
	return o, err
}

func readList(dec *json.Decoder) (any, error) {
	list := []any{}
	for dec.More() {
		value, err := readValue(dec)
		if err != nil {
			return nil, err
		}
		list = append(list, value)
	}
	_, err := dec.Token()
	return list, err
}

// -- writing -------------------------------------------------------------------------------

// The two layouts match what the Python helper wrote, so files and answers look the same as
// before: two-space indent for files and command output, one line with ", " and ": " for log
// lines. Text outside ASCII is written as it is.

func pretty(v any) string {
	var b bytes.Buffer
	write(&b, v, 0, true)
	return b.String()
}

func dumps(v any) string {
	var b bytes.Buffer
	write(&b, v, 0, false)
	return b.String()
}

func write(b *bytes.Buffer, v any, depth int, indent bool) {
	switch x := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(x))
	case int:
		b.WriteString(strconv.Itoa(x))
	case float64:
		b.WriteString(floatText(x))
	case string:
		b.WriteString(quote(x))
	case *Obj:
		if x == nil {
			b.WriteString("null")
			return
		}
		writeItems(b, '{', '}', len(x.keys), depth, indent, func(i int) {
			b.WriteString(quote(x.keys[i]) + ": ")
			write(b, x.vals[x.keys[i]], depth+1, indent)
		})
	case []any, []string, []*Obj:
		list := asList(v)
		writeItems(b, '[', ']', len(list), depth, indent, func(i int) { write(b, list[i], depth+1, indent) })
	default:
		panic(fmt.Sprintf("agentack: %T is not a JSON value", v))
	}
}

func writeItems(b *bytes.Buffer, open, shut byte, n, depth int, indent bool, item func(int)) {
	b.WriteByte(open)
	for i := 0; i < n; i++ {
		switch {
		case indent:
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString("\n" + strings.Repeat("  ", depth+1))
		case i > 0:
			b.WriteString(", ")
		}
		item(i)
	}
	if indent && n > 0 {
		b.WriteString("\n" + strings.Repeat("  ", depth))
	}
	b.WriteByte(shut)
}

func quote(s string) string {
	var b strings.Builder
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
				b.WriteString(`\u00` + string("0123456789abcdef"[r>>4]) + string("0123456789abcdef"[r&15]))
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
	return b.String()
}

// floatText always shows that a number is a float: 5.0, 0.02, 1e+16.
func floatText(f float64) string {
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return "null"
	}
	if a := math.Abs(f); a != 0 && (a < 1e-4 || a >= 1e16) {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}
