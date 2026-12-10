package agentack

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// A small command line reader in the shape the helper has always had: `--name value` or
// `--name=value`, options and arguments in any order, and a long option cut short as far as it
// stays unambiguous.

type kind int

const (
	word    kind = iota // one value
	toggle              // no value: on when given
	whole               // a whole number
	decimal             // a number
	many                // may be given several times
)

type option struct {
	name    string // "--in"
	alias   string // "--host"
	kind    kind
	choices []string
	need    bool
}

type argument struct {
	name    string
	choices []string
	rest    bool // takes every argument that is left (at least one)
}

type command struct {
	name    string
	options []option
	args    []argument
	run     func(c *call) int
}

// values holds what was given, under the option's name without its dashes.
type values map[string]any

func (v values) text(name string) string {
	s, _ := v[name].(string)
	return s
}

func (v values) on(name string) bool { return v[name] == true }

func (v values) list(name string) []string {
	l, _ := v[name].([]string)
	return l
}

func (v values) int(name string, fallback int) int {
	if n, ok := v[name].(int); ok {
		return n
	}
	return fallback
}

func (v values) float(name string) float64 {
	f, _ := v[name].(float64)
	return f
}

var errHelp = errors.New("help")

func (c *command) find(name string) (*option, error) {
	var hits []*option
	for i := range c.options {
		o := &c.options[i]
		if o.name == name || o.alias == name {
			return o, nil
		}
		if strings.HasPrefix(o.name, name) || (o.alias != "" && strings.HasPrefix(o.alias, name)) {
			hits = append(hits, o)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return nil, fmt.Errorf("unrecognized arguments: %s", name)
	}
	return nil, fmt.Errorf("ambiguous option: %s could match %s, %s", name, hits[0].name, hits[1].name)
}

func choose(what, value string, choices []string) error {
	if len(choices) > 0 && !contains(choices, value) {
		return fmt.Errorf("argument %s: invalid choice: %s (choose from %s)", what, quoted(value), strings.Join(choices, ", "))
	}
	return nil
}

func (o *option) read(value string, into values) error {
	key := strings.TrimLeft(o.name, "-")
	if err := choose(o.name, value, o.choices); err != nil {
		return err
	}
	switch o.kind {
	case whole:
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("argument %s: invalid int value: %s", o.name, quoted(value))
		}
		into[key] = n
	case decimal:
		f, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		if err != nil {
			return fmt.Errorf("argument %s: invalid float value: %s", o.name, quoted(value))
		}
		into[key] = f
	case many:
		into[key] = append(into.list(key), value)
	default:
		into[key] = value
	}
	return nil
}

func (c *command) parse(argv []string) (values, error) {
	got := values{}
	var loose []string
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case arg == "-h" || arg == "--help":
			return nil, errHelp
		case arg == "--":
			loose = append(loose, argv[i+1:]...)
			i = len(argv)
		case strings.HasPrefix(arg, "--"):
			name, value, inline := strings.Cut(arg, "=")
			o, err := c.find(name)
			if err != nil {
				return nil, err
			}
			if o.kind == toggle {
				if inline {
					return nil, fmt.Errorf("argument %s: takes no value", o.name)
				}
				got[strings.TrimLeft(o.name, "-")] = true
				continue
			}
			if !inline {
				if i++; i >= len(argv) {
					return nil, fmt.Errorf("argument %s: expected one argument", o.name)
				}
				value = argv[i]
			}
			if err := o.read(value, got); err != nil {
				return nil, err
			}
		default:
			loose = append(loose, arg)
		}
	}
	var missing []string
	for _, a := range c.args {
		switch {
		case len(loose) == 0:
			missing = append(missing, a.name)
		case a.rest:
			got[a.name], loose = loose, nil
		default:
			if err := choose(a.name, loose[0], a.choices); err != nil {
				return nil, err
			}
			got[a.name], loose = loose[0], loose[1:]
		}
	}
	for _, o := range c.options {
		if _, given := got[strings.TrimLeft(o.name, "-")]; o.need && !given {
			missing = append(missing, o.name)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("the following arguments are required: %s", strings.Join(missing, ", "))
	}
	if len(loose) > 0 {
		return nil, fmt.Errorf("unrecognized arguments: %s", strings.Join(loose, " "))
	}
	return got, nil
}
