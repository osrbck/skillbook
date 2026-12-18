package gitcommit

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"os"
	"runtime"
	"strings"
	"time"
)

type runArgs struct {
	Repo, Host, Model, Plan, Lang, Hint, Remote string
	Include                                     []string
	Timeout, PushTimeout                        int
	NoPush, Single, Staged, DryRun, Ask, JSON   bool
}

func report(lines []string, left []LeftOut) string {
	if len(left) > 0 {
		var parts []string
		for _, x := range left[:min(len(left), 12)] {
			parts = append(parts, fmt.Sprintf("%s (%s)", x.Path, x.Why))
		}
		line := "Left out: " + strings.Join(parts, " · ")
		if len(left) > 12 {
			line += fmt.Sprintf(" · and %d more", len(left)-12)
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func nCommits(count int) string { return fmt.Sprintf("%d commit%s", count, plural(count)) }

// payload is what a Stop carries, or a plain error dressed the same way.
func payload(err error) M {
	var s *Stop
	if errors.As(err, &s) {
		return s.Payload
	}
	return M{"ok": false, "error": "error", "text": err.Error()}
}

// carryOut makes the commits, pushes them, and says what happened in a few lines.
func carryOut(repo string, commits []PlanCommit, left []LeftOut, since string, st Style, a runArgs) M {
	made, log := []M{}, []string{}
	var failure M
	for _, c := range commits {
		args := commitArgs{Repo: repo, Subject: c.Subject, Staged: a.Staged, Signoff: st.Signoff, IncludeFlagged: len(a.Include) > 0}
		if c.Body != "" {
			args.Body = []string{c.Body}
		}
		if !a.Staged {
			args.Paths = c.Paths
		}
		m, err := cmdCommit(args)
		if err != nil {
			failure = payload(err)
			break
		}
		made = append(made, m)
		log = append(log, cut(m["sha"].(string), 7)+" "+m["subject"].(string))
	}
	result := M{"ok": failure == nil, "commits": made, "left_out": left}
	if failure != nil {
		said := text(failure["output"])
		if said == "" {
			said = text(failure["text"])
		}
		said = tail(oneLine(said), 300)
		lines := append([]string{fmt.Sprintf("Committed %s, then stopped: %s", nCommits(len(made)), failure["text"])}, log...)
		if said != "" && !strings.Contains(lines[0], said) {
			lines = append(lines, "git said: "+said)
		}
		if flags, ok := failure["flags"].([]Flag); ok && len(flags) > 0 {
			var parts []string
			for _, f := range flags[:min(len(flags), 8)] {
				parts = append(parts, fmt.Sprintf("%s (%s)", f.Path, f.Kind))
			}
			lines = append(lines, "Flagged: "+strings.Join(parts, ", "))
		}
		result["status"], result["code"], result["report"] = failure["error"], 2, report(lines, left)
		return result
	}
	if a.NoPush {
		lines := append([]string{fmt.Sprintf("Committed %s (not pushed)", nCommits(len(made)))}, log...)
		result["status"], result["code"], result["report"] = "committed", 0, report(lines, left)
		return result
	}
	return pushAndReport(repo, since, len(made), log, left, a, result)
}

func pushAndReport(repo, since string, made int, log []string, left []LeftOut, a runArgs, result M) M {
	did := "Nothing to commit"
	if made > 0 {
		did = "Committed " + nCommits(made)
	}
	p, err := cmdPush(pushArgs{Repo: repo, Since: since, Check: true, Remote: a.Remote, Ask: a.Ask, Timeout: a.PushTimeout})
	if err != nil {
		p = payload(err)
		p["status"] = p["error"]
	}
	result["push"] = p
	status := text(p["status"])
	done := func(status string, code int, lines []string) M {
		result["status"], result["code"], result["report"] = status, code, report(lines, left)
		return result
	}
	switch status {
	case "pushed":
		where := text(p["upstream"])
		if where == "" {
			where = text(p["remote"]) + "/" + text(p["branch"])
		}
		count := p["commits"].(int)
		first := fmt.Sprintf("Pushed %s to %s", nCommits(count), where)
		if extra := count - made; extra > 0 && made > 0 {
			first += fmt.Sprintf(" (%d made earlier)", extra)
		}
		lines := append([]string{first}, log...)
		if link := text(p["link"]); link != "" {
			lines = append(lines, link)
		}
		return done("pushed", 0, lines)
	case "up-to-date":
		first := "Nothing to commit, nothing to push"
		if made > 0 {
			first = did + "; nothing to push"
		}
		return done("up-to-date", 0, append([]string{first}, log...))
	case "no-remote":
		return done("no-remote", 0, append(append([]string{did + " locally (no remote)"}, log...), "To publish: "+text(p["fix"])))
	case "which-remote":
		first := fmt.Sprintf("%s; not pushed: several remotes (%s) and none is called origin", did,
			strings.Join(p["remotes"].([]string), ", "))
		return done(status, 1, append(append([]string{first}, log...), "Say which remote to use."))
	}
	why := text(p["text"])
	if why == "" {
		why = status
	}
	lines := append([]string{did + "; push stopped: " + why}, log...)
	if options, ok := p["options"].([]M); ok {
		for i, o := range options {
			what := text(o["what"])
			lines = append(lines, fmt.Sprintf("%d. %s%s: %s", i+1, strings.ToUpper(cut(what, 1)), what[len(cut(what, 1)):], o["run"]))
		}
	}
	if status == "check-failed" {
		if bad, ok := p["commits"].([]M); ok {
			for _, c := range bad {
				lines = append(lines, fmt.Sprintf("%s: %s", c["sha"], strings.Join(c["problems"].([]string), "; ")))
			}
		}
	}
	return done(status, 1, lines)
}

// cmdRun scans, plans (with the provider's small model, or a plan that was handed in), commits
// and pushes.
func cmdRun(a runArgs, stdin io.Reader) (M, error) {
	start := workDir(a.Repo)
	var note []string
	repo := findRepo(start)
	if repo == "" {
		if out(start, "rev-parse", "--is-bare-repository") == "true" {
			return M{"ok": false, "status": "bare-repository", "code": 2,
				"report": "Blocked: this is a bare repository, there is nothing to commit here"}, nil
		}
		made, err := cmdInit(start)
		if err != nil {
			return nil, err
		}
		repo = findRepo(start)
		if repo == "" {
			repo = start
		}
		note = append(note, fmt.Sprintf("Initialised a git repository (%s)", text(made["branch"])))
	}
	headRev := out(repo, "rev-parse", "-q", "--verify", "HEAD")
	branch := out(repo, "symbolic-ref", "-q", "--short", "HEAD")
	w := identity(repo)
	var blockers []string
	if w == nil {
		blockers = append(blockers, "git does not know who you are. Set it once: "+identityFix)
	}
	op := inProgress(repo)
	if op != "" {
		blockers = append(blockers, "a "+op+" is in progress. Finish or abort it first")
	}
	if headRev != "" && branch == "" && op == "" {
		blockers = append(blockers, "HEAD is detached. Switch to a branch first: git switch <branch>")
	}
	entries, err := status(repo)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Change == "conflict" {
			blockers = append(blockers, "there are unresolved merge conflicts. Resolve them first")
			break
		}
	}
	if len(blockers) > 0 {
		lines := note
		for _, b := range blockers {
			lines = append(lines, "Blocked: "+b)
		}
		return M{"ok": false, "status": "blocked", "code": 2, "report": strings.Join(lines, "\n")}, nil
	}
	found, left, diff, err := units(repo, headRev, a.Staged, a.Include)
	if err != nil {
		return nil, err
	}
	if a.Staged {
		left = []LeftOut{} // the user chose what is staged; nothing was left out
	}
	since := orRoot(headRev)
	withNote := func(r M) M {
		r["report"] = strings.Join(append(note, text(r["report"])), "\n")
		return r
	}
	if len(found) == 0 {
		if a.NoPush || a.DryRun || headRev == "" {
			return M{"ok": true, "status": "clean", "code": 0, "report": report(append(note, "Nothing to commit"), left)}, nil
		}
		return withNote(pushAndReport(repo, since, 0, nil, left, a, M{"ok": true, "commits": []M{}, "left_out": left})), nil
	}
	st := studyStyle(repo, branch)
	var history []Recent
	if headRev != "" {
		history = recent(repo, 8)
	}
	host := ""
	if a.Plan == "" {
		if host = a.Host; host == "" {
			host = detectHost()
		}
	}
	// a prompt that travels as a command-line argument has to stay well under the system's limit
	budget := diffChars
	if host == "agy" {
		if budget = 30000; runtime.GOOS == "windows" {
			budget = 18000 // a Windows command line holds about 32 000 characters
		}
	}
	prompt := buildPrompt(found, diff, st, history, promptOpts{a.Lang, a.Hint, a.Single, a.Staged}, budget)
	one := a.Single || a.Staged
	var commits []PlanCommit
	var used any
	if a.Plan != "" {
		var data []byte
		if a.Plan == "-" {
			data, err = io.ReadAll(stdin)
		} else {
			data, err = os.ReadFile(a.Plan)
		}
		if err != nil {
			return nil, stop("no-plan", "cannot read the plan: "+err.Error())
		}
		var problems []string
		if commits, problems = resolvePlan(parsePlan(string(data)), found, w, one); len(problems) > 0 {
			return M{"ok": false, "status": "bad-plan", "code": 2, "problems": problems,
				"report": "The plan was not applied:\n- " + strings.Join(problems, "\n- ")}, nil
		}
	} else {
		binary := ""
		if isHost(host) {
			binary = findCLI(host)
		}
		var problems []string
		if host == "" {
			problems = []string{"no provider was named (--in)"}
		} else if binary == "" {
			problems = []string{"the " + host + " CLI is not on PATH"}
		}
		var spare []PlanCommit
		if binary != "" {
			model := a.Model
			if model == "" {
				model = os.Getenv("GITCOMMIT_MODEL")
			}
			if model == "" {
				model = pickModel(host, listModels(host, binary))
			}
			name := host + ":default"
			if model != "" {
				name = host + ":" + model
			}
			used = name
			ask := prompt
			for attempt := 1; attempt <= 2; attempt++ {
				answer, why := askModel(host, binary, model, ask, time.Duration(a.Timeout)*time.Second)
				if answer == "" {
					problems = []string{name + " gave no answer: " + why}
					break
				}
				commits, problems = resolvePlan(parsePlan(answer), found, w, one)
				if len(problems) == 0 && len(commits) > maxCommits && attempt == 1 {
					// Too many is not wrong enough to refuse, so it is sent back once and the
					// second answer is taken as it comes (this one, if the second is unusable).
					spare = commits
					problems = []string{fmt.Sprintf("%d commits is too many for this work: merge the ones that serve the same "+
						"purpose, whatever module they touch; at most %d", len(commits), maxCommits)}
				}
				if len(problems) == 0 {
					break
				}
				ask = prompt + "\nYour previous answer was rejected:\n- " + strings.Join(problems[:min(len(problems), 12)], "\n- ") +
					"\nAnswer again with the corrected JSON object.\n"
			}
		}
		if len(problems) > 0 && spare != nil {
			commits, problems = spare, nil
		}
		if len(problems) > 0 {
			brief, err := os.CreateTemp("", "gitcommit-plan-*.md")
			if err != nil {
				return nil, stop("no-brief", "cannot write the brief: "+err.Error())
			}
			brief.WriteString(prompt)
			brief.Close()
			return M{"ok": false, "status": "need-plan", "code": 3, "model": used, "problems": problems, "brief": brief.Name(),
				"report": fmt.Sprintf("NEED-PLAN: %s\nRead %s (it holds the rules and the changes), write the JSON it asks for "+
					"to a file, and run the same command with `apply --plan <file>` in place of `run`.",
					cut(strings.Join(problems, "; "), 300), brief.Name())}, nil
		}
	}
	if a.DryRun {
		lines := append(note, "Plan: "+nCommits(len(commits)))
		for _, c := range commits {
			line := fmt.Sprintf("%s  [%s", c.Subject, strings.Join(c.Paths[:min(len(c.Paths), 6)], ", "))
			if len(c.Paths) > 6 {
				line += " …"
			}
			line += "]"
			if c.Merged > 0 {
				line += fmt.Sprintf("  (%d parts merged)", c.Merged)
			}
			lines = append(lines, line)
		}
		return M{"ok": true, "status": "plan", "code": 0, "model": used, "plan": commits, "report": report(lines, left)}, nil
	}
	r := withNote(carryOut(repo, commits, left, since, st, a))
	r["model"] = used
	return r, nil
}

// -- the command line --------------------------------------------------------------------------

const usage = `usage: skillbook gitcommit [--repo DIR] <command> [flags]

  run [--in claude|codex|agy|kiro]   scan, let the provider's small model plan, commit, push, report
  apply --plan FILE                  the same with a plan somebody else wrote (- reads stdin)
  inspect                            what changed, the repository's style, what blocks a commit (JSON)
  init                               turn this folder into a git repository
  commit --subject S [--body B] -- PATH…   stage exactly these paths and commit them
  commit --subject S --staged        commit what is staged, as it is
  check [--since REV]                verify the commits made since REV
  push [--since REV] [--remote R]    check, then push the current branch (never forced)

flags of run and apply: --no-push --single --staged --dry-run --include PATH --lang L --hint TEXT
                        --ask --remote R --json   (run only: --model M --timeout SECONDS)
`

type many []string

func (m *many) String() string     { return strings.Join(*m, ",") }
func (m *many) Set(v string) error { *m = append(*m, v); return nil }

// Main runs the gitcommit helper and returns its exit code.
func Main(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(msg string) int {
		fmt.Fprintf(stderr, "gitcommit: %s\n\n%s", msg, usage)
		return 2
	}
	global := flag.NewFlagSet("gitcommit", flag.ContinueOnError)
	global.SetOutput(io.Discard)
	repo := global.String("repo", "", "")
	version := global.Bool("version", false, "")
	if err := global.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return 0
		}
		return fail(err.Error())
	}
	if *version {
		fmt.Fprintln(stdout, "gitcommit "+buildinfo.Version())
		return 0
	}
	if global.NArg() == 0 {
		return fail("name a command")
	}
	name, args := global.Arg(0), global.Args()[1:]
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var run func() (M, error)
	plain := false // print the report, not JSON
	var check func() string
	switch name {
	case "inspect":
		run = func() (M, error) { return cmdInspect(*repo) }
	case "init":
		run = func() (M, error) { return cmdInit(*repo) }
	case "commit":
		a := commitArgs{Repo: *repo}
		fs.StringVar(&a.Subject, "subject", "", "")
		fs.Var((*many)(&a.Body), "body", "")
		fs.BoolVar(&a.Staged, "staged", false, "")
		fs.BoolVar(&a.Signoff, "signoff", false, "")
		fs.BoolVar(&a.IncludeFlagged, "include-flagged", false, "")
		given := false
		check = func() string {
			fs.Visit(func(f *flag.Flag) { given = given || f.Name == "subject" })
			if !given {
				return "commit needs --subject"
			}
			a.Paths = fs.Args()
			return ""
		}
		run = func() (M, error) { return cmdCommit(a) }
	case "check":
		since := fs.String("since", "", "")
		run = func() (M, error) { return cmdCheck(*repo, *since) }
	case "push":
		a := pushArgs{Repo: *repo}
		fs.StringVar(&a.Since, "since", "", "")
		fs.StringVar(&a.Remote, "remote", "", "")
		fs.BoolVar(&a.Ask, "ask", false, "")
		fs.IntVar(&a.Timeout, "timeout", 180, "")
		check = func() string {
			fs.Visit(func(f *flag.Flag) { a.Check = a.Check || f.Name == "since" })
			return ""
		}
		run = func() (M, error) { return cmdPush(a) }
	case "run", "apply":
		a := runArgs{Repo: *repo, Timeout: 150}
		if name == "run" {
			fs.StringVar(&a.Host, "in", "", "")
			fs.StringVar(&a.Host, "host", "", "") // the older spelling; Kiro's terminal guard refuses it
			fs.StringVar(&a.Model, "model", "", "")
			fs.IntVar(&a.Timeout, "timeout", 150, "")
		}
		fs.StringVar(&a.Plan, "plan", "", "")
		fs.BoolVar(&a.NoPush, "no-push", false, "")
		fs.BoolVar(&a.Single, "single", false, "")
		fs.BoolVar(&a.Staged, "staged", false, "")
		fs.BoolVar(&a.DryRun, "dry-run", false, "")
		fs.Var((*many)(&a.Include), "include", "")
		fs.StringVar(&a.Lang, "lang", "", "")
		fs.StringVar(&a.Hint, "hint", "", "")
		fs.BoolVar(&a.Ask, "ask", false, "")
		fs.StringVar(&a.Remote, "remote", "", "")
		fs.IntVar(&a.PushTimeout, "push-timeout", 180, "")
		fs.BoolVar(&a.JSON, "json", false, "")
		check = func() string {
			if a.Host != "" && !isHost(a.Host) {
				return "--in takes one of: " + strings.Join(hosts, ", ")
			}
			if name == "apply" && a.Plan == "" {
				return "apply needs --plan FILE"
			}
			if fs.NArg() > 0 {
				return "unexpected argument: " + fs.Arg(0)
			}
			plain = !a.JSON
			return ""
		}
		run = func() (M, error) { return cmdRun(a, stdin) }
	default:
		return fail("unknown command: " + name)
	}
	if err := fs.Parse(interleave(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return 0
		}
		return fail(err.Error())
	}
	if check != nil {
		if msg := check(); msg != "" {
			return fail(msg)
		}
	} else if fs.NArg() > 0 {
		return fail("unexpected argument: " + fs.Arg(0))
	}

	var data M
	code := 2
	if !haveGit() {
		data = M{"ok": false, "error": "no-git", "text": "git is not installed or not on PATH"}
	} else if result, err := run(); err != nil {
		data = payload(err)
	} else {
		data = result
		if c, has := data["code"].(int); has {
			code = c
			delete(data, "code")
		} else if ok, has := data["ok"].(bool); has && !ok {
			code = 1
		} else {
			code = 0
		}
	}
	if plain {
		said := text(data["report"])
		if said == "" {
			said = text(data["text"])
		}
		fmt.Fprintln(stdout, said)
		return code
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false) // "Ada <ada@example.com>" stays readable
	enc.SetIndent("", "  ")
	enc.Encode(data)
	return code
}

// interleave moves the flags in front of the paths, so that `commit a.txt --subject S` works
// like `commit --subject S a.txt`. Everything after `--` is a path whatever it looks like.
func interleave(fs *flag.FlagSet, args []string) []string {
	var flags, paths []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			paths = append(paths, a)
			continue
		}
		flags = append(flags, a)
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			continue
		}
		if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
			continue
		}
		if i+1 < len(args) { // the value of this flag, even when it starts with a dash
			i++
			flags = append(flags, args[i])
		}
	}
	return append(append(flags, "--"), paths...)
}
