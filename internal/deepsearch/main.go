package deepsearch

import (
	"errors"
	"flag"
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"strings"
)

const usage = `usage: skillbook deepsearch <command> [flags]

  detect                              which agent CLIs are installed, and the models they list
  setup [--providers a,b] [...]       save the roster: providers, models per tier, team size per degree
  roster [--md]                       who would do what, per degree
  verify [--no-web] [--timeout S]     ping every model in the roster and check web search; drop what fails
  init [--set key=value]              settings of this project (.deepsearch.json): folder, language, focus
  start --degree D --topic T          open a run: a folder, the team and a plan to fill in
  advance [--run DIR]                 start the next stage, or say what is left to do
  wait [--run DIR] [--timeout 540]    block until the running agents of the stage have finished
  reflect --direction D --reason R    after a cycle: conclude, or open another one (deepen | broaden | pivot)
  check [--run DIR]                   is every source of the final document one the team cited?
  status [--run DIR] | runs           bookkeeping

flags of setup:   --providers a,b   comma separated, in order of preference: claude,codex,agy,kiro
                  --model <provider>:<fast|deep|top>=<model>[@effort]   (model none empties the tier)
                  --role <researcher|reviewer|writer>=<provider,…>
                  --degree <low|medium|hard>:researchers=N,reviewers=N,panel=N,cycles=N,calls=N,words=N,
                           tier=fast|deep|top,writer=none|fast|deep|top
                  --timeout <fast|deep|top>=<minutes>   --output FOLDER   --language L|auto
                  --links on|off   --reset
flags of start:   --topic-file FILE   --slug S   --researchers N   --builds-on RUN   --lang L
flags of reflect: --run DIR   --researchers N

Everything prints JSON (roster --md prints Markdown); the next field says what to do next.
Exit code 2 = refused, text says why.
`

type many []string

func (m *many) String() string     { return strings.Join(*m, ",") }
func (m *many) Set(v string) error { *m = append(*m, v); return nil }

// given: was this flag on the command line?
func given(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

// Main runs the deepsearch helper and returns its exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) (code int) {
	fail := func(msg string) int {
		fmt.Fprintf(stderr, "deepsearch: %s\n\n%s", msg, usage)
		return 2
	}
	defer func() {
		if r := recover(); r != nil {
			broken, ok := r.(failure)
			if !ok {
				panic(r)
			}
			fmt.Fprintln(stderr, "deepsearch:", broken.err)
			code = 1
		}
	}()
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "-help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	if args[0] == "--version" || args[0] == "-version" {
		fmt.Fprintln(stdout, "deepsearch "+buildinfo.Version())
		return 0
	}
	name, args := args[0], args[1:]
	if name == "_exec" { // this program, started by `advance` to run one agent in the background
		if len(args) != 3 {
			return fail("_exec wants a run, an agent and a stage")
		}
		execute(args[0], args[1], args[2])
		return 0
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var run func(cfg *config) (*dict, error)
	var check func() string
	discover, markdown := false, false
	switch name {
	case "detect":
		run = cmdDetect
	case "setup":
		discover = true
		var a setupArgs
		fs.StringVar(&a.providers, "providers", "", "")
		fs.Var((*many)(&a.model), "model", "")
		fs.Var((*many)(&a.role), "role", "")
		fs.Var((*many)(&a.degree), "degree", "")
		fs.Var((*many)(&a.timeout), "timeout", "")
		fs.StringVar(&a.output, "output", "", "")
		fs.StringVar(&a.language, "language", "", "")
		fs.StringVar(&a.links, "links", "", "")
		fs.BoolVar(&a.reset, "reset", false, "")
		check = func() string {
			if given(fs, "links") && a.links != "on" && a.links != "off" {
				return "--links takes on or off"
			}
			return ""
		}
		run = func(cfg *config) (*dict, error) { return cmdSetup(a, cfg) }
	case "roster":
		discover = true
		fs.BoolVar(&markdown, "md", false, "")
		run = cmdRoster
	case "verify":
		discover = true
		var a verifyArgs
		fs.BoolVar(&a.noWeb, "no-web", false, "")
		fs.IntVar(&a.timeout, "timeout", 120, "")
		run = func(cfg *config) (*dict, error) { return cmdVerify(a, cfg) }
	case "init":
		var set many
		fs.Var(&set, "set", "")
		run = func(cfg *config) (*dict, error) { return cmdInit(set, cfg) }
	case "start":
		discover = true
		var a startArgs
		fs.StringVar(&a.degree, "degree", "", "")
		fs.StringVar(&a.topic, "topic", "", "")
		fs.StringVar(&a.topicFile, "topic-file", "", "")
		fs.StringVar(&a.slug, "slug", "", "")
		fs.IntVar(&a.researchers, "researchers", 0, "")
		fs.StringVar(&a.buildsOn, "builds-on", "", "")
		fs.StringVar(&a.lang, "lang", "", "")
		check = func() string {
			a.sized = given(fs, "researchers")
			return ""
		}
		run = func(cfg *config) (*dict, error) { return cmdStart(a, cfg) }
	case "advance", "status", "check":
		dir := fs.String("run", "", "")
		command := map[string]func(string, *config) (*dict, error){"advance": cmdAdvance, "status": cmdStatus, "check": cmdCheck}[name]
		run = func(cfg *config) (*dict, error) { return command(*dir, cfg) }
	case "reflect":
		var a reflectArgs
		fs.StringVar(&a.run, "run", "", "")
		fs.StringVar(&a.direction, "direction", "", "")
		fs.StringVar(&a.reason, "reason", "", "")
		fs.IntVar(&a.researchers, "researchers", 0, "")
		run = func(cfg *config) (*dict, error) { return cmdReflect(a, cfg) }
	case "wait":
		dir := fs.String("run", "", "")
		seconds := fs.Int("timeout", 540, "")
		run = func(cfg *config) (*dict, error) { return cmdWait(*dir, *seconds, cfg) }
	case "runs":
		run = cmdRuns
	default:
		return fail("unknown command: " + name)
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return 0
		}
		return fail(err.Error())
	}
	if fs.NArg() > 0 {
		return fail("unexpected argument: " + fs.Arg(0))
	}
	if check != nil {
		if msg := check(); msg != "" {
			return fail(msg)
		}
	}
	result, err := run(loadConfig(discover))
	var refused *stopError
	switch {
	case errors.As(err, &refused):
		result, code = refused.payload, 2
	case err != nil:
		panic(failure{err})
	case name == "check" && !result.is("ok"):
		code = 1
	}
	if markdown {
		fmt.Fprintln(stdout, rosterTable(result))
	} else {
		fmt.Fprintln(stdout, toJSON(result))
	}
	return code
}
