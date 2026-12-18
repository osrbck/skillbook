// Package agentack is the helper behind the agentack skill: it detects agent CLIs, reads the
// project, keeps the roster, dispatches roles to providers and tracks their usage limits.
package agentack

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"strings"
)

const usage = `agentack helper: detect agent CLIs, read the project, keep the roster, dispatch roles, track limits.

  detect                          which agent CLIs are installed (JSON)
  setup --providers a,b [...]     save the roster for the chosen providers
  init [--set key=value]          scan this project (stack, units, architecture, contracts, commands)
  project [--md]                  the saved project profile, and whether the repository moved on since
  roster [--md]                   who does what (configured, ignoring live limits)
  strengths [--md]                what each provider is rated at, per kind of work
  check-conductor --in H --model M
  new-brief ROLE                  create the next brief, in the style of the model that role runs on
  dispatch --role R --brief FILE  start a worker (prints a run id, or a native-subagent instruction)
  wait ID... [--timeout 540]      block until runs finish
  result ID [--full]              a run's final message (bounded)
  runs | report | limits          bookkeeping
  verify                          ping every model in the roster; drop the ones your account lacks
  doctor [--ping]                 show the setup (ping spends a few tokens per provider)
  image --prompt TEXT --out FILE  generate one raster image through a provider that can (experimental)
  worktree add|apply|remove NAME  isolated working copies for overlapping writers
  hook install|remove             optional Claude Code status line hook that records usage

Everything prints JSON unless noted. --project PATH before the command names the project root
(default: the git repository of the current directory).
`

var (
	onOff     = []string{"on", "off"}
	hosts     = []string{"claude", "codex", "agy", "kiro"}
	styleList = []string{"goal", "structured", "explicit", "rules", "peer"}
)

func commands() []command {
	md := option{name: "--md", kind: toggle}
	role := option{name: "--role", need: true}
	avoid := option{name: "--avoid"} // provider(s) that wrote the work, for an independent reviewer
	specialty := option{name: "--skill", choices: skills}
	pingTimeout := option{name: "--ping-timeout", kind: whole}
	return []command{
		{name: "detect", run: cmdDetect},
		{name: "setup", run: cmdSetup, options: []option{
			{name: "--providers"}, // comma separated, in priority order
			{name: "--model", kind: many}, {name: "--role", kind: many}, {name: "--style", kind: many}, {name: "--rate", kind: many},
			{name: "--fallback", choices: onOff}, {name: "--threshold", kind: whole}, {name: "--drop-tier", choices: onOff},
			{name: "--second-opinion", choices: onOff}, {name: "--native", choices: onOff},
			{name: "--reset", kind: toggle}, {name: "--brief", kind: toggle}, {name: "--force", kind: toggle}}},
		{name: "init", run: cmdInit, options: []option{{name: "--set", kind: many}, {name: "--dry-run", kind: toggle}, md}},
		{name: "project", run: cmdProject, options: []option{md}},
		{name: "roster", run: cmdRoster, options: []option{md}},
		{name: "strengths", run: cmdStrengths, options: []option{md}},
		{name: "check-conductor", run: cmdCheckConductor, options: []option{
			{name: "--in", alias: "--host", choices: hosts, need: true}, {name: "--model", need: true}}},
		{name: "dispatch", run: cmdDispatch, options: []option{role, avoid, specialty,
			{name: "--brief", need: true}, {name: "--cwd"}, {name: "--mode", choices: []string{"read", "write"}},
			{name: "--in", alias: "--host", choices: hosts}, {name: "--timeout", kind: decimal}, // minutes
			{name: "--unit"}}},
		{name: "resolve", run: cmdResolve, options: []option{role, avoid, specialty}},
		{name: "new-brief", run: cmdNewBrief, args: []argument{{name: "role"}}, options: []option{{name: "--style", choices: styleList}}},
		{name: "wait", run: cmdWait, args: []argument{{name: "ids", rest: true}}, options: []option{{name: "--timeout", kind: whole}}}, // seconds
		{name: "result", run: cmdResult, args: []argument{{name: "id"}}, options: []option{{name: "--full", kind: toggle}}},
		{name: "runs", run: cmdRuns},
		{name: "report", run: cmdReport},
		{name: "limits", run: cmdLimits, options: []option{{name: "--refresh", kind: toggle}, {name: "--clear"}}},
		{name: "doctor", run: cmdDoctor, options: []option{{name: "--ping", kind: toggle}, pingTimeout}},
		{name: "verify", run: cmdVerify, options: []option{pingTimeout}},
		{name: "image", run: cmdImage, options: []option{{name: "--prompt"}, {name: "--prompt-file"}, {name: "--out", need: true},
			{name: "--aspect"}, {name: "--timeout", kind: whole}}}, // seconds per provider
		{name: "worktree", run: cmdWorktree, args: []argument{{name: "action", choices: []string{"add", "apply", "remove"}}, {name: "name"}},
			options: []option{{name: "--remove", kind: toggle}}},
		{name: "hook", run: cmdHook, args: []argument{{name: "action", choices: []string{"install", "remove"}}}},
		{name: "statusline", run: cmdStatusline},
		{name: "_exec", run: cmdExec, args: []argument{{name: "run_dir"}}}, // the detached half of dispatch
	}
}

// globals reads what may come before the command: --project, --version, --help. It returns
// the project root given ("" for none), the rest of the line, and whether to stop here.
func globals(argv []string, stdout io.Writer) (project string, rest []string, stop bool) {
	for len(argv) > 0 && strings.HasPrefix(argv[0], "-") {
		name, value, inline := strings.Cut(argv[0], "=")
		switch {
		case name == "--version":
			fmt.Fprintln(stdout, "agentack "+buildinfo.Version())
			return "", nil, true
		case name == "-h" || name == "--help":
			fmt.Fprint(stdout, usage)
			return "", nil, true
		case name == "--project" && inline:
			project, argv = value, argv[1:]
		case name == "--project" && len(argv) > 1:
			project, argv = argv[1], argv[2:]
		default:
			return "", argv, false
		}
	}
	return project, argv, false
}

// Main runs one agentack command and returns its exit code: 0 done, 2 a wrong call, 3 not set
// up (or no model for the job), 4 the project was never initialised.
func Main(argv []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			f, ours := r.(failure)
			if !ours {
				panic(r)
			}
			fmt.Fprintln(stderr, "agentack:", f.err)
			code = 1
		}
	}()
	project, rest, stop := globals(argv, stdout)
	if stop {
		return 0
	}
	if len(rest) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	for _, cmd := range commands() {
		if cmd.name != rest[0] {
			continue
		}
		given, err := cmd.parse(rest[1:])
		if err == errHelp {
			fmt.Fprint(stdout, usage)
			return 0
		}
		if err != nil {
			fmt.Fprintf(stderr, "agentack %s: error: %s\n", cmd.name, err)
			return 2
		}
		if project == "" {
			project = projectRoot()
		} else {
			project = resolve(project)
		}
		return cmd.run(&call{values: given, stdin: stdin, stdout: stdout, project: project, cfg: loadConfig(project)})
	}
	fmt.Fprintf(stderr, "agentack: unknown command: %s\n\n%s", rest[0], usage)
	return 2
}
