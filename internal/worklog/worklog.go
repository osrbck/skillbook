// Package worklog turns the local sessions of AI coding agents (Claude Code, Codex,
// Antigravity, Kiro, OpenCode) into a digest of the work done in a time range, and has the
// provider's smallest model write the report from it. It only reads.
package worklog

import (
	"encoding/json"
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"strconv"
	"strings"
	"time"
)

const usage = `worklog: what you worked on with your AI coding agents

  worklog report [range] --in claude|codex|agy|kiro [--lang L] [--format standup|table|short] [--note TEXT]
        collect, let the provider's small model write the report, print it
  worklog [range]         print the digest as JSON
  worklog --doctor        show which session sources were found

  range: today (default) | yesterday | this-week | last-week | this-month | last-month |
         Nh | Nd | Nw | YYYY-MM-DD | A..B
  --since T, --until T    a date, a date and time, or a duration back from now
  --project TEXT          only projects whose path contains this text
  --sources a,b           only these tools (claude, codex, agy, kiro, opencode)
  --idle N                a gap of more than N minutes is idle time (default 30)
  --no-git                skip the commit lookup
  --pretty                indent the JSON
  --timeout N             seconds to wait for the model per question (default 180)
`

type options struct {
	spec, since, until, project, sources string
	idle, timeout                        int
	noGit, doctor, pretty, report        bool
	host, lang, format, note             string
}

// parse reads the command line; flags and the range may come in any order.
func parse(args []string) (options, string) {
	o := options{timeout: 180}
	if len(args) > 0 && args[0] == "report" {
		o.report, args = true, args[1:]
	}
	texts := map[string]*string{"--since": &o.since, "--until": &o.until, "--project": &o.project, "--sources": &o.sources,
		"--in": &o.host, "--lang": &o.lang, "--format": &o.format, "--note": &o.note}
	numbers := map[string]*int{"--idle": &o.idle, "--timeout": &o.timeout}
	flags := map[string]*bool{"--no-git": &o.noGit, "--doctor": &o.doctor, "--pretty": &o.pretty}
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		if !strings.HasPrefix(name, "--") {
			if o.spec != "" {
				return o, "one range at a time, got: " + o.spec + " and " + args[i]
			}
			o.spec = args[i]
			continue
		}
		if flag := flags[name]; flag != nil && !inline {
			*flag = true
			continue
		}
		if texts[name] == nil && numbers[name] == nil {
			return o, "unknown option: " + name
		}
		if !inline {
			if i+1 >= len(args) {
				return o, name + " needs a value"
			}
			i++
			value = args[i]
		}
		if target := texts[name]; target != nil {
			*target = value
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return o, name + " takes a number, got: " + value
		}
		*numbers[name] = n
	}
	return o, ""
}

type sourceOut struct {
	Tool         string   `json:"tool"`
	Label        string   `json:"label,omitempty"`
	Path         *string  `json:"path"`
	Status       string   `json:"status"`
	FilesScanned *int     `json:"files_scanned,omitempty"`
	Sessions     *int     `json:"sessions,omitempty"`
	Errors       []string `json:"errors,omitempty"`
	BadLines     int      `json:"bad_lines,omitempty"`
}

// read runs one adapter. A bug in it must never break the whole report.
func read(a *adapter, root string, start, end time.Time, cfg config, st *stats) (found []*session) {
	defer func() {
		if r := recover(); r != nil {
			found = nil
			st.errors = append(st.errors, fmt.Sprint("panic: ", r))
		}
	}()
	for _, s := range a.collect(root, start, end, cfg, st) {
		if len(s.events) > 0 {
			found = append(found, s)
		}
	}
	return found
}

// collect reads every wanted source and builds the digest.
func collect(o options, cfg config, start, end time.Time) digest {
	wanted := cfg.Sources
	if o.sources != "" {
		wanted = strings.Split(o.sources, ",")
	}
	var sessions []*session
	sources := []any{}
	for _, name := range wanted {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		a := adapterNamed(name)
		if a == nil {
			sources = append(sources, map[string]string{"tool": name, "status": "unknown adapter"})
			continue
		}
		info := sourceOut{Tool: name, Label: a.label, Status: "not installed"}
		if root := a.locate(cfg); root != "" {
			info.Path, info.Status = &root, "found"
			if !o.doctor {
				st := &stats{}
				found := read(a, root, start, end, cfg, st)
				sessions = append(sessions, found...)
				count := len(found)
				info.FilesScanned, info.Sessions, info.BadLines = &st.files, &count, st.badLines
				info.Errors = head(st.errors, 5)
				if len(info.Errors) == 0 {
					info.Errors = nil
				}
			}
		}
		sources = append(sources, info)
	}
	out := digest{}
	if !o.doctor {
		out = build(sessions, start, end, cfg, !o.noGit, o.project)
	}
	out.Sources, out.Version, out.ConfigError = sources, buildinfo.Version(), cfg.fault
	return out
}

func printJSON(w io.Writer, value any, pretty bool) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if pretty {
		enc.SetIndent("", "  ")
	}
	enc.Encode(value)
}

// Main runs the worklog helper and returns its exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	for _, a := range args {
		switch a {
		case "--version":
			fmt.Fprintln(stdout, "worklog", buildinfo.Version())
			return 0
		case "-h", "--help", "help":
			fmt.Fprint(stdout, usage)
			return 0
		}
	}
	o, problem := parse(args)
	if problem != "" {
		fmt.Fprintf(stderr, "worklog: %s\n\n%s", problem, usage)
		return 2
	}
	cfg := loadConfig()
	if o.idle > 0 {
		cfg.IdleMinutes = o.idle
	}
	spec := o.spec
	if o.since != "" || o.until != "" {
		spec = ""
	} else if spec == "" {
		spec = "today"
	}
	start, end, err := parseRange(spec, o.since, o.until)
	if err != nil {
		printJSON(stderr, map[string]string{"error": err.Error()}, false)
		return 2
	}
	data := collect(o, cfg, start, end)
	switch {
	case o.doctor:
		out := map[string]any{"version": buildinfo.Version(), "config": configPath(), "sources": data.Sources}
		if cfg.fault != "" {
			out["config_error"] = cfg.fault
		}
		printJSON(stdout, out, o.pretty)
		return 0
	case o.report:
		return report(o, data, start, end, stdout)
	}
	printJSON(stdout, data, o.pretty)
	return 0
}
