package agentack

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Dispatch a role to a provider's headless CLI, detached, and collect a bounded result.

var terminal = []string{"done", "error", "limit", "timeout", "no_model"}

// localStamp is the time now, to the second, with this machine's offset.
func localStamp() string { return time.Now().Format(stampLayout) }

// runStamp starts the name of a run, a prompt or an image folder.
func runStamp() string { return time.Now().Format("0102-150405") }

func shortID() string {
	b := make([]byte, 2)
	_, err := rand.Read(b)
	check(err)
	return hex.EncodeToString(b)
}

// workDir is the project's .agentack folder, made on first use.
func workDir(project string) string {
	d := filepath.Join(project, ".agentack")
	check(os.MkdirAll(d, 0o755))
	if ignore := filepath.Join(d, ".gitignore"); !exists(ignore) {
		writeText(ignore, "*\n") // runtime data never reaches the repo
	}
	return d
}

// subDir is a folder inside .agentack, made on first use.
func subDir(project string, name string) string {
	d := filepath.Join(workDir(project), name)
	check(os.MkdirAll(d, 0o755))
	return d
}

// logEvent adds one line to the project's log; `report` reads it back.
func logEvent(project string, kv ...any) {
	line := dumps(obj("time", localStamp()).with(kv...)) + "\n"
	fh, err := os.OpenFile(filepath.Join(workDir(project), "log.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	check(err)
	defer fh.Close()
	_, err = fh.WriteString(line)
	check(err)
}

func loadMeta(runDir string) *Obj { return readOrEmpty(filepath.Join(runDir, "meta.json")) }

func saveMeta(runDir string, meta *Obj) { writeJSON(filepath.Join(runDir, "meta.json"), meta) }

// runDirs lists the folders of the project's runs, oldest first.
func runDirs(project string) []string {
	base := filepath.Join(workDir(project), "runs")
	var out []string
	for _, name := range subdirs(base) {
		out = append(out, filepath.Join(base, name))
	}
	return out
}

// findRun takes a run id, or a part of one that fits a single run.
func findRun(project, id string) (string, error) {
	var hits []string
	for _, dir := range runDirs(project) {
		if filepath.Base(dir) == id {
			return dir, nil
		}
		if strings.Contains(filepath.Base(dir), id) {
			hits = append(hits, dir)
		}
	}
	if len(hits) != 1 {
		return "", fmt.Errorf("run not found: %s", id)
	}
	return hits[0], nil
}

// -- dispatch ------------------------------------------------------------------------------

// unclear: the project does not say which unit a run is for; the message lists the choices.
type unclear struct{ msg string }

func (e *unclear) Error() string { return e.msg }

type dispatchArgs struct {
	role, brief, cwd, mode, host, specialty, unit string
	avoid                                         []string
	timeout                                       float64 // minutes; 0 for the tier's own
}

// target picks the unit a run is for; nil when the role needs none.
func target(prof *Obj, role, stack, unit string) (*Obj, error) {
	switch {
	case contains(builders, role):
		return pickUnit(prof, role, unit, stack)
	case unit != "":
		return pickUnit(prof, "", unit, "")
	case role == "designer":
		u, _ := pickUnit(prof, "frontend", "", "") // several frontends: the brief names it
		return u, nil
	case role == "backend-architect":
		u, _ := pickUnit(prof, "backend", "", "")
		return u, nil
	}
	return nil, nil
}

// briefChoice is what a run records about the model it was given.
func briefChoice(c *Obj) []any {
	var kv []any
	for _, k := range []string{"provider", "model", "effort", "tier", "style", "fit", "weak_fit",
		"switched", "independent", "substituted", "dropped"} {
		if c.get(k) != nil {
			kv = append(kv, k, c.get(k))
		}
	}
	return kv
}

func skippedProviders(list any) []string {
	out := []string{}
	for _, s := range objs(list) {
		out = append(out, s.str("provider"))
	}
	return out
}

// dispatch starts a worker for a role: a detached CLI run, or (in Claude Code, for a Claude
// model) a prompt file for the host's own subagent.
func dispatch(project, skillDir string, a dispatchArgs, cfg *Obj) (*Obj, error) {
	role, stack := canonical(a.role)
	if roleTier[role] == "" || !isFile(roleFile(skillDir, role)) {
		return nil, noModelf("unknown role: %s", role)
	}
	prof, saved := loadProfile(project, cfg)
	unit, err := target(prof, role, stack, a.unit)
	if err != nil {
		return nil, &unclear{err.Error()}
	}
	label := unitLabel(role, unit)
	refreshLimits(cfg, false)
	choice, err := pick(role, cfg, a.avoid, nil, a.specialty)
	if err != nil {
		return nil, err
	}
	mode := or(a.mode, defaultMode(role))
	context := projectContext(skillDir, role, prof, cfg, unit)
	extra := []any{"label", label, "unit", unit.get("name")}
	if !saved {
		extra = append(extra, "project_note", "project not initialised; used a fresh scan (run `init` to save it)")
	}
	verdict := []any{"switched", choice.get("switched"), "skipped", choice.get("skipped"),
		"independent", choice.get("independent"), "independence_note", choice.get("independence_note")}

	if a.host == "claude" && choice.str("provider") == "claude" && (!cfg.has("native_subagents") || cfg.truthy("native_subagents")) {
		// The host can run this itself as a subagent: cheaper to start and visible to the user.
		logEvent(project, append([]any{"event", "dispatch", "via", "native", "role", role, "label", label,
			"skipped", skippedProviders(choice.get("skipped"))}, briefChoice(choice)...)...)
		file := filepath.Join(subDir(project, "prompts"), runStamp()+"-"+label+".md")
		meta := obj("role", role, "label", label, "mode", mode, "cwd", a.cwd, "brief", a.brief, "context", context)
		writeText(file, prompt(skillDir, meta, choice))
		return obj("via", "native", "role", role, "mode", mode, "model", choice.str("model"),
			"style", choice.get("style"), "prompt_file", file, "cwd", a.cwd, "tier", choice.str("tier")).
			with(verdict...).with(extra...), nil
	}

	id := fmt.Sprintf("%s-%s-%s", runStamp(), label, shortID())
	runDir := filepath.Join(subDir(project, "runs"), id)
	check(os.Mkdir(runDir, 0o755))
	var minutes any = a.timeout
	if a.timeout == 0 {
		if minutes = cfg.obj("timeouts").get(roleTier[role]); minutes == nil {
			minutes = 30
		}
	}
	saveMeta(runDir, obj("id", id, "role", role, "label", label, "unit", unit.get("name"), "mode", mode,
		"cwd", a.cwd, "brief", a.brief, "context", context, "avoid", a.avoid, "skill", orNull(a.specialty),
		"project", project, "timeout_minutes", minutes, "status", "queued", "created", localStamp(), "attempts", []any{}))
	// the run goes on in a copy of this program that outlives it, and reads the same skill folder
	check(startDetached(append(selfCommand(), "_exec", runDir), project, filepath.Join(runDir, "runner.log"),
		append(os.Environ(), skillDirEnv+"="+skillDir)))
	return obj("via", "cli", "run_id", id, "role", role).with(extra...).with("mode", mode,
		"provider", choice.str("provider"), "style", choice.get("style"), "model", choice.str("model"),
		"effort", choice.get("effort"), "tier", choice.str("tier")).with(verdict...).with("timeout_minutes", minutes), nil
}

// snapshot is git's list of what differs in the working tree; ok is false outside a repository.
func snapshot(cwd string) (string, bool) {
	r := runCmd(gitCommand(cwd, "status", "--porcelain=v1", "-uall"), nil, 30*time.Second)
	return r.stdout, r.failed == "" && r.code == 0
}

// changedLines are the status lines that are in one snapshot and not in the other.
func changedLines(before, after string) []string {
	count := map[string]int{}
	for _, l := range lines(before) {
		count[l] |= 1
	}
	for _, l := range lines(after) {
		count[l] |= 2
	}
	out := []string{}
	for l, c := range count {
		if c != 3 {
			out = append(out, l)
		}
	}
	sort.Strings(out)
	return out[:min(len(out), 20)]
}

// worker is one detached run while it is being carried out.
type worker struct {
	dir, project, skillDir string
	meta, cfg              *Obj
	started                time.Time
}

func (w *worker) attempts() []*Obj { return objs(w.meta.get("attempts")) }

func (w *worker) attempt(kv ...any) {
	w.meta.set("attempts", append(w.meta.list("attempts"), obj(kv...)))
}

// finish records how the run ended, in its own file and in the project's log.
func (w *worker) finish(status string, kv ...any) {
	minutes := round1(time.Since(w.started).Minutes())
	w.meta.set("status", status).set("finished", localStamp()).set("minutes", minutes)
	for i := 0; i+1 < len(kv); i += 2 {
		w.meta.set(kv[i].(string), kv[i+1])
	}
	saveMeta(w.dir, w.meta)
	failed := []string{}
	for _, a := range w.attempts() {
		if a.str("outcome") != "done" {
			failed = append(failed, a.str("provider")+":"+a.str("outcome"))
		}
	}
	m := w.meta
	logEvent(w.project, "event", "finish", "via", "cli", "run", m.get("id"), "role", m.get("role"), "label", m.get("label"),
		"status", status, "provider", m.get("provider"), "model", m.get("model"), "minutes", minutes,
		"switched", m.truthy("switched"), "independent", m.get("independent"),
		"skipped", skippedProviders(m.get("skipped")), "substituted", m.get("substituted"), "failed", failed)
}

// execute runs in the detached child: it tries providers in order until one finishes or none
// is left.
func execute(runDir string) {
	meta := loadMeta(runDir)
	w := &worker{dir: runDir, project: meta.str("project"), meta: meta, started: time.Now()}
	defer func() { // nobody watches this process: what stops it is written into the run
		if r := recover(); r != nil {
			f, ours := r.(failure)
			if !ours {
				panic(r)
			}
			w.finish("error", "error", f.err.Error())
		}
	}()
	skillDir, err := findSkillDir("")
	check(err)
	w.skillDir, w.cfg = skillDir, loadConfig(w.project)
	var exclude []string
	for {
		choice, err := pick(meta.str("role"), w.cfg, strs(meta.get("avoid")), exclude, meta.str("skill"))
		if err != nil {
			status := "no_model"
			for _, a := range w.attempts() {
				if a.str("outcome") == "limit" {
					status = "limit"
				}
			}
			w.finish(status, "error", err.Error())
			return
		}
		prov := providers[choice.str("provider")]
		binary := prov.find(w.cfg)
		if binary == "" {
			exclude = append(exclude, prov.name)
			w.attempt("provider", prov.name, "outcome", "not installed")
			continue
		}
		switch w.try(prov, binary, choice) {
		case over:
			return
		case nextProvider:
			exclude = append(exclude, prov.name)
		}
	}
}

// What an attempt leaves to do: nothing, or the next candidate (of any provider, or of another
// provider only).
type next int

const (
	over next = iota
	nextModel
	nextProvider
)

// try runs the task once on the chosen model and records the attempt.
func (w *worker) try(prov *provider, binary string, choice *Obj) next {
	meta, model := w.meta, choice.str("model")
	for _, k := range []string{"substituted", "dropped", "independent", "weak_fit"} {
		meta.del(k)
	}
	meta.set("status", "running")
	for kv := briefChoice(choice); len(kv) > 0; kv = kv[2:] {
		meta.set(kv[0].(string), kv[1])
	}
	meta.set("switched", choice.truthy("switched") || len(w.attempts()) > 0)
	meta.set("skipped", choice.get("skipped"))
	saveMeta(w.dir, meta)

	n := len(w.attempts()) + 1
	outFile := filepath.Join(w.dir, fmt.Sprintf("last-message.%d.txt", n))
	spec := obj("model", model, "effort", choice.get("effort"))
	argv, stdin := prov.command(binary, spec, meta.str("mode"), prompt(w.skillDir, meta, choice), meta.str("cwd"), outFile)
	argv = withExtra(argv, strs(w.cfg.obj("providers").obj(prov.name).get("extra_args")))
	readOnly := meta.str("mode") == "read"
	before, tracked := "", false
	if readOnly {
		before, tracked = snapshot(meta.str("cwd"))
	}
	countCall(prov.name)
	minutes, _ := number(meta.get("timeout_minutes"))
	code, stdout, stderr, timedOut := runWorker(argv, stdin, meta.str("cwd"), time.Duration(minutes*float64(time.Minute)), w.dir, n)
	if timedOut {
		w.attempt("provider", prov.name, "model", model, "outcome", "timeout")
		w.finish("timeout", "error", fmt.Sprintf("no answer within %d minutes", int(minutes)))
		return over
	}

	text, reportedError := prov.answer(stdout, outFile)
	failed := code != 0 || reportedError || strings.TrimSpace(text) == ""
	evidence := strings.Join([]string{tail(stderr, 3000), tail(stdout, 3000), head(text, 2000)}, "\n")
	if hit := limitRx.FindString(evidence); failed && hit != "" {
		line := hit
		for _, l := range lines(evidence) {
			if strings.Contains(l, hit) {
				line = l
				break
			}
		}
		fb := w.cfg.obj("limit_fallback")
		markExhausted(prov.name, line, integer(fb.get("cooldown_minutes")))
		w.attempt("provider", prov.name, "model", model, "outcome", "limit")
		if fb.truthy("enabled") {
			return nextProvider
		}
		w.finish("limit", "error", fmt.Sprintf("%s reported a usage limit: %s", prov.label, head(strings.TrimSpace(line), 200)))
		return over
	}
	if !failed {
		w.attempt("provider", prov.name, "model", model, "outcome", "done")
		if tracked {
			if after, ok := snapshot(meta.str("cwd")); ok && after != before {
				meta.set("violation", obj("rule", "read-only run changed the working tree", "files", changedLines(before, after)))
			}
		}
		writeText(filepath.Join(w.dir, "result.md"), strings.TrimSpace(text)+"\n")
		w.finish("done")
		return over
	}
	// no final message means stdout holds the CLI's own output, not a worker's prose
	modelEvidence := []string{tail(stderr, 3000), "", ""}
	if reportedError {
		modelEvidence[1] = head(text, 1500)
	}
	if strings.TrimSpace(text) == "" {
		modelEvidence[2] = tail(stdout, 3000)
	}
	if refusal := modelRefusal(strings.Join(modelEvidence, "\n"), model); refusal != "" {
		// this account does not have the model: remember it and let the next candidate take over
		markMissing(prov.name, model, refusal)
		w.attempt("provider", prov.name, "model", model, "outcome", "model unavailable")
		return nextModel
	}
	w.attempt("provider", prov.name, "model", model, "outcome", "error")
	said := or(strings.TrimSpace(stderr), or(strings.TrimSpace(stdout), "no output"))
	w.finish("error", "error", fmt.Sprintf("%s exited with code %d: %s", prov.label, code, tail(said, 800)))
	return over
}

// withExtra adds the user's extra arguments; a final "-" (read the prompt from stdin) stays last.
func withExtra(argv, extra []string) []string {
	if last := len(argv) - 1; argv[last] == "-" {
		return append(append(append([]string{}, argv[:last]...), extra...), "-")
	}
	return append(argv, extra...)
}

// -- collection ----------------------------------------------------------------------------

// row is a run in the few fields the conductor needs.
func row(meta *Obj) *Obj {
	out := obj()
	for _, k := range []string{"id", "role", "label", "unit", "mode", "status", "provider", "model", "tier", "minutes",
		"switched", "substituted", "dropped", "weak_fit", "error", "violation"} {
		if v := meta.get(k); v != nil && v != false && v != 0 && v != 0.0 {
			out.set(k, v)
		}
	}
	if meta.has("independent") && meta.get("independent") == false {
		out.set("independent", false)
	}
	if len(meta.list("attempts")) > 1 {
		out.set("attempts", meta.get("attempts"))
	}
	return out
}

// wait blocks until the runs are over, or until the timeout.
func wait(project string, ids []string, timeout time.Duration) (*Obj, error) {
	var dirs []string
	for _, id := range ids {
		dir, err := findRun(project, id)
		if err != nil {
			return nil, err
		}
		dirs = append(dirs, dir)
	}
	deadline := time.Now().Add(timeout)
	for {
		pending, rows := []string{}, []*Obj{}
		for _, dir := range dirs {
			meta := loadMeta(dir)
			rows = append(rows, row(meta))
			if !contains(terminal, meta.str("status")) {
				pending = append(pending, meta.str("id"))
			}
		}
		if len(pending) == 0 || !time.Now().Before(deadline) {
			return obj("all_finished", len(pending) == 0, "pending", pending, "runs", rows), nil
		}
		time.Sleep(2 * time.Second)
	}
}

// runResult is a run's row and its final message, cut to the configured length unless full.
func runResult(project, id string, full bool, cfg *Obj) (string, error) {
	runDir, err := findRun(project, id)
	if err != nil {
		return "", err
	}
	first := dumps(row(loadMeta(runDir)))
	path := filepath.Join(runDir, "result.md")
	text, ok := readText(path)
	if !ok {
		return first, nil
	}
	limit := 6000
	if cfg.has("result_chars") {
		limit = integer(cfg.get("result_chars"))
	}
	if !full && len([]rune(text)) > limit {
		text = strings.TrimRight(head(text, limit), " \t\n\r\f\v") + fmt.Sprintf("\n… [truncated; full text: %s]", path)
	}
	return first + "\n\n" + text, nil
}

func listRuns(project string) []*Obj {
	out := []*Obj{}
	for _, dir := range runDirs(project) {
		out = append(out, row(loadMeta(dir)))
	}
	return out
}

// report says who actually did the work in this project: one entry per run, plus every model
// switch.
func report(project string) *Obj {
	used, switches, problems, minutes := obj(), []*Obj{}, []*Obj{}, 0.0
	text, _ := readText(filepath.Join(workDir(project), "log.jsonl"))
	for _, line := range lines(text) {
		e := parseObject(line)
		native := e.str("event") == "dispatch" && e.str("via") == "native"
		if !native && e.str("event") != "finish" {
			continue
		}
		who := show(e.get("label"))
		if !e.truthy("label") {
			who = show(e.get("role"))
		}
		ranOn := show(e.get("provider")) + ":" + show(e.get("model"))
		if native || e.str("status") == "done" {
			key := who + " -> " + ranOn
			used.set(key, integer(used.get(key))+1)
		} else {
			problems = append(problems, obj("role", e.get("role"), "status", e.get("status"), "provider", e.get("provider"), "run", e.get("run")))
		}
		spent, _ := number(e.get("minutes"))
		minutes += spent
		if e.truthy("switched") || e.truthy("failed") {
			insteadOf := strs(e.get("skipped"))
			for _, f := range strs(e.get("failed")) {
				provider, _, _ := strings.Cut(f, ":")
				insteadOf = append(insteadOf, provider)
			}
			sort.Strings(insteadOf)
			switches = append(switches, obj("role", who, "ran_on", ranOn, "instead_of", append([]string{}, uniq(insteadOf)...), "run", e.get("run")))
		}
		if e.has("independent") && e.get("independent") == false {
			problems = append(problems, obj("role", e.get("role"), "status", "review not independent", "run", e.get("run")))
		}
	}
	return obj("runs", used, "switches", switches, "problems", problems, "worker_minutes", round1(minutes))
}

// newBrief creates the next numbered brief from the template that suits the model this role
// runs on.
func newBrief(project, skillDir, name string, cfg *Obj, style string) *Obj {
	role, _ := canonical(name)
	var model any
	if style == "" {
		if choice, err := pick(role, cfg, nil, nil, ""); err == nil {
			model = choice.str("provider") + ":" + choice.str("model")
			style = choice.str("style")
		}
		if role == "decider" {
			style = "peer"
		}
		style = or(style, "structured")
	}
	dir := subDir(project, "briefs")
	n := 0
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if f := e.Name(); len(f) > 3 && f[2] == '-' && strings.HasSuffix(f, ".md") {
			if num, err := parseTwoDigits(f[:2]); err == nil {
				n = max(n, num)
			}
		}
	}
	path := filepath.Join(dir, fmt.Sprintf("%02d-%s.md", n+1, name))
	text, ok := readText(filepath.Join(skillDir, "templates", "briefs", style+".md"))
	if !ok {
		text = "# Brief · <role>\n"
	}
	writeText(path, strings.ReplaceAll(text, "<role>", name))
	return obj("path", path, "role", role, "model", model, "style", style,
		"written_for", styleGuide[style].writtenFor, "put_in", styleGuide[style].write)
}

func parseTwoDigits(s string) (int, error) {
	if s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return 0, fmt.Errorf("not a number: %s", s)
	}
	return int(s[0]-'0')*10 + int(s[1]-'0'), nil
}
