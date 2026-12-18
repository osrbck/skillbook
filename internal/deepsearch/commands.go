package deepsearch

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// -- a run: start, advance, wait, reflect, check, status, runs --------------------------------

type startArgs struct {
	degree, topic, topicFile, slug, buildsOn, lang string
	researchers                                    int  // 0: the degree's own number
	sized                                          bool // --researchers was given
}

func cmdStart(a startArgs, cfg *config) (*dict, error) {
	if !contains(degrees, a.degree) {
		sizes := obj()
		for _, d := range degrees {
			sizes.set(d, fmt.Sprintf("%d agents", len(team(cfg, d, 0))))
		}
		return nil, stop("no-degree", "Ask the user which degree they want: low, medium or hard.", "degrees", sizes)
	}
	topic := a.topic
	if a.topicFile != "" {
		data, err := os.ReadFile(a.topicFile)
		if err != nil {
			return nil, stop("no-topic", "The topic file cannot be read: "+err.Error())
		}
		topic = clean(data)
	}
	if topic = cut(oneLine(topic), 200); topic == "" {
		return nil, stop("no-topic", fmt.Sprintf("Give the topic: start --degree %s --topic '<a short title>'", a.degree))
	}
	if most := limits["researchers"]; a.sized && (a.researchers < most[0] || a.researchers > most[1]) {
		return nil, stop("bad-argument", fmt.Sprintf("--researchers wants %d to %d.", most[0], most[1]))
	}
	earlier := ""
	if a.buildsOn != "" {
		old := resolve(expandUser(a.buildsOn))
		for _, p := range []string{filepath.Join(old, "report.md"), filepath.Join(old, "notes.md"), old} {
			if earlier == "" && isFile(p) {
				earlier = p
			}
		}
		if earlier == "" {
			return nil, stop("no-run", old+" has no final document or notes to build on.")
		}
	}
	agents := team(cfg, a.degree, a.researchers)
	base := outputBase(cfg)
	slug := a.slug
	if slug == "" {
		slug = slugify(topic)
	}
	name := time.Now().Format("2006-01-02") + "-" + slug
	run := filepath.Join(base, name)
	for n := 2; exists(run); n++ {
		run = filepath.Join(base, fmt.Sprintf("%s-%d", name, n))
	}
	must(os.MkdirAll(filepath.Join(run, ".work"), 0o777))
	language := a.lang
	if language == "" {
		language = cfg.project.str("language")
	}
	if language == "" {
		language = cfg.str("language")
	}
	writeJSON(crewFile(run), obj("version", buildinfo.Version(), "topic", topic, "degree", a.degree, "settings", cfg.sub("degrees").sub(a.degree),
		"language", orNil(language), "timeouts", cfg.get("timeouts"), "project", cfg.project,
		"link_check", !cfg.has("link_check") || cfg.is("link_check"), "earlier", orNil(earlier), "agents", agents, "created", timestamp()))
	plan := filepath.Join(run, "plan.md")
	writeText(plan, planSkeleton(topic, agents, language))
	notes := rosterPayload(cfg).get("notes")
	logline(run, fmt.Sprintf("run opened: \"%s\" at degree %s, %d agents", topic, a.degree, len(agents)))
	described, writes := []*dict{}, "you"
	for _, agent := range agents {
		described = append(described, describe(agent))
		if agent.str("role") == "writer" {
			writes = "writer-1"
		}
	}
	return obj("ok", true, "run", run, "plan", plan, "degree", a.degree, "agents", len(agents), "team", described, "notes", notes,
		"writes", writes,
		"next", fmt.Sprintf("Read references/method.md, then fill in every [[…]] of the plan and run: advance --run '%s'", run)), nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// checkDocument: the final document may only cite what the team cited, and its links must open.
func checkDocument(run string, crew *dict) *dict {
	doc := filepath.Join(run, "report.md")
	known := map[string]bool{}
	for _, a := range agentsOf(crew) {
		if a.str("role") != "writer" {
			for _, u := range urlsIn(outPath(run, a.str("agent"))) {
				known[u] = true
			}
		}
	}
	cited, unknown := urlsIn(doc), []string{}
	for _, u := range cited {
		if !known[u] {
			unknown = append(unknown, u)
		}
	}
	checkLinks(run, crew, []string{doc})
	dead := deadLinks(run, doc)
	result := obj("ok", len(unknown) == 0 && len(dead) == 0, "document", doc, "sources", len(cited), "unknown_sources", unknown, "dead_links", dead)
	text := ""
	if len(unknown) > 0 {
		text = fmt.Sprintf("%d source(s) in the document were cited by nobody on the team. Remove them, or move the "+
			"claim into a section marked as your own note, not reviewed.", len(unknown))
	}
	if len(dead) > 0 {
		text = strings.TrimSpace(text + fmt.Sprintf(" %d cited link(s) do not open: replace or remove them.", len(dead)))
	}
	if text != "" {
		result.set("text", text)
	}
	return result
}

// closing says what the caller does once the stages are through: reflect, write, or read the
// result.
func closing(run string, crew, state *dict, passed []*dict) *dict {
	files := []string{}
	for _, a := range agentsOf(crew) {
		if out := outPath(run, a.str("agent")); a.str("role") != "writer" && isFile(out) {
			files = append(files, out)
		}
	}
	base := obj("ok", true, "run", run, "cycle", state.get("cycle"), "passed", passed,
		"team", summary(run, crew), "last_verdicts", allVerdicts(run, crew))
	report := filepath.Join(run, "report.md")
	if !isFinal(crew, state) {
		digest := writeDigest(run, crew, state.num("cycle", 1))
		return base.set("stage", "reflect").set("cycles_left", cyclesLeft(crew, state)).set("read", []string{digest}).
			set("full", files).set("notes", filepath.Join(run, "notes.md")).
			set("next", fmt.Sprintf("Read `read` (the digest; open a file under `full` only where you need the detail), write what "+
				"is now established to `notes`, then decide: reflect --run '%s' --direction "+
				"<conclude|deepen|broaden|pivot> --reason '<one sentence>'", run))
	}
	if len(seats(crew, "writer", 0)) > 0 && isFile(report) {
		result := checkDocument(run, crew)
		next := "Read the document and give the user its answer in a few lines, with the path."
		if result.is("ok") {
			logline(run, fmt.Sprintf("final document written and checked: %d sources, all cited by the team", result.num("sources", 0)))
		} else {
			next = fmt.Sprintf("Fix what `check` reports in the document, then run: check --run '%s'. ", run) + next
		}
		return base.set("stage", "done").set("document", report).set("check", result).set("next", next)
	}
	return base.set("stage", "write").set("read", files).set("write", report).
		set("next", fmt.Sprintf("Read the files under `read` and write the final document to `write`. Then run: check --run '%s'", run))
}

// yoursText tells the caller how to do the work of agents no CLI can run.
func yoursText(yours []*dict) string {
	if len(yours) == 0 {
		return ""
	}
	names := []string{}
	for _, y := range yours {
		names = append(names, y.str("agent"))
	}
	return fmt.Sprintf("No provider CLI can run %s. Do each yourself, one at a time and without looking at the others' prompts: "+
		"follow its prompt_file as if it were your whole task (run it as a subagent if you have one) and save the "+
		"document to save_to. Then advance again.", strings.Join(names, ", "))
}

func cmdAdvance(given string, cfg *config) (*dict, error) {
	run, err := findRun(cfg, given)
	if err != nil {
		return nil, err
	}
	crew, state := loadCrew(run), loadState(run)
	cycle := state.num("cycle", 1)
	plan := stagePlan(crew, state)
	passed := []*dict{}
	for state.num("stage", 0) < len(plan) {
		stage := plan[state.num("stage", 0)]
		if !state.is("started") {
			started, err := startStage(run, crew, state, stage, cfg, passed)
			if err != nil {
				return nil, err
			}
			if started == nil {
				why := "no agent"
				if strings.HasPrefix(stage, "revise") {
					why = "nothing was sent back for revision"
				}
				passed = append(passed, obj("stage", stage, "skipped", why))
				state.set("stage", state.num("stage", 0)+1)
				continue
			}
			return started, nil
		}
		metas := []*dict{}
		for _, a := range strs(state.get("agents")) {
			meta := agentStatus(run, a, stage)
			if meta == nil {
				meta = obj("agent", a)
			}
			metas = append(metas, meta)
		}
		mine := func(wanted func(status string) bool) []*dict {
			rows := []*dict{}
			for _, m := range metas {
				if wanted(m.str("status")) {
					rows = append(rows, obj("agent", m.str("agent"),
						"prompt_file", filepath.Join(agentDir(run, m.str("agent"), stage), "prompt.md"), "save_to", m.get("out")))
				}
			}
			return rows
		}
		running, done, failed := []string{}, []string{}, []*dict{}
		for _, m := range metas {
			switch m.str("status") {
			case "queued", "running":
				running = append(running, m.str("agent"))
			case "done":
				done = append(done, m.str("agent"))
			default:
				failed = append(failed, row(m))
			}
		}
		answer := obj("ok", true, "run", run, "cycle", cycle, "stage", stage)
		if yours := mine(func(status string) bool { return status == "you" }); len(running) > 0 || len(yours) > 0 {
			next := yoursText(yours)
			if len(running) > 0 {
				next += fmt.Sprintf(" Run: wait --run '%s'", run)
			}
			return answer.set("running", running).set("yours", yours).set("next", next), nil
		}
		if len(done) == 0 && contains([]string{"research", "review", "panel", "write"}, stage) {
			// nobody answered: the caller takes these seats rather than the run stopping here
			for _, m := range metas {
				writeJSON(metaFile(run, m.str("agent"), stage), m.set("status", "you").set("since", clock()))
			}
			logline(run, fmt.Sprintf("cycle %d · %s: no provider answered; handed to the caller", cycle, stage))
			yours := mine(func(string) bool { return true })
			return answer.set("failed", failed).set("yours", yours).set("next", "No provider answered. "+yoursText(yours)), nil
		}
		passed = append(passed, endStage(run, crew, state, stage, done, failed))
		state.set("stage", state.num("stage", 0)+1).set("started", false).set("agents", []any{})
		writeJSON(stateFile(run), state)
	}
	writeJSON(stateFile(run), state)
	return closing(run, crew, state, passed), nil
}

// startStage starts the agents of a stage and says so; nil when the stage has nobody to run.
func startStage(run string, crew, state *dict, stage string, cfg *config, passed []*dict) (*dict, error) {
	cycle := state.num("cycle", 1)
	if stage == "research" {
		if gaps := planGaps(run, crew, cycle); gaps != "" {
			return nil, stop("plan-not-ready", gaps)
		}
		// the plan is fixed before anyone searches: what was asked stays on record
		copyFile(filepath.Join(run, "plan.md"), filepath.Join(run, ".work", fmt.Sprintf("plan.cycle-%d.md", cycle)))
	}
	agents := stageAgents(run, crew, stage, cycle)
	if len(agents) == 0 {
		return nil, nil
	}
	started, yours, said := []*dict{}, []*dict{}, []string{}
	for _, a := range agents {
		s, err := launch(run, crew, a, stage, cfg)
		if err != nil {
			return nil, err
		}
		started = append(started, s)
		on := "the caller"
		if s.str("provider") != "" {
			on = s.str("provider") + ":" + s.str("model")
		}
		said = append(said, fmt.Sprintf("%s (%s)", a, on))
		if s.str("runs") == "you" {
			yours = append(yours, s)
		}
	}
	state.set("started", true).set("agents", agents)
	writeJSON(stateFile(run), state)
	logline(run, fmt.Sprintf("cycle %d · %s started: %s", cycle, stage, strings.Join(said, ", ")))
	next := yoursText(yours)
	if len(yours) < len(started) {
		next = strings.TrimSpace(fmt.Sprintf("Run: wait --run '%s'  (repeat until it says finished), then advance again. %s", run, next))
	}
	return obj("ok", true, "run", run, "cycle", cycle, "stage", stage, "started", started, "passed", passed, "next", next), nil
}

// endStage records a stage that is through: who answered, what the reviewers ruled, and
// whether the cited pages exist (checked before anyone reviews them).
func endStage(run string, crew, state *dict, stage string, done []string, failed []*dict) *dict {
	cycle := state.num("cycle", 1)
	result := obj("stage", stage, "done", done)
	text := fmt.Sprintf("cycle %d · %s finished: %d done", cycle, stage, len(done))
	if len(failed) > 0 {
		result.set("failed", failed)
		names := []string{}
		for _, f := range failed {
			names = append(names, f.str("agent"))
		}
		text += fmt.Sprintf(", %d failed (%s)", len(failed), strings.Join(names, ", "))
	}
	if stage == "review" || stage == "panel" {
		ruled := verdicts(run, strs(state.get("agents")), written(run, crew, cycle))
		rulings := []string{}
		for _, who := range ruled.names() {
			rulings = append(rulings, who+" "+ruled.str(who))
		}
		sort.Strings(rulings)
		text += " · verdicts: " + strings.Join(rulings, ", ")
	}
	logline(run, text)
	if stage == "research" || strings.HasPrefix(stage, "revise") {
		var paths []string
		for _, a := range done {
			paths = append(paths, outPath(run, a))
		}
		links, gone := checkLinks(run, crew, paths), 0
		for _, p := range paths {
			for _, u := range urlsIn(p) {
				if links.str(u) == "dead" {
					gone++
				}
			}
		}
		if gone > 0 {
			result.set("dead_links", gone)
			logline(run, fmt.Sprintf("cycle %d · link check after %s: %d cited link(s) do not open", cycle, stage, gone))
		}
	}
	return result
}

type reflectArgs struct {
	run, direction, reason string
	researchers            int
}

// cmdReflect: after a cycle, write up or look again. Another cycle adds researchers (and one
// reviewer) for what the first could not settle, as far as the degree allows.
func cmdReflect(a reflectArgs, cfg *config) (*dict, error) {
	run, err := findRun(cfg, a.run)
	if err != nil {
		return nil, err
	}
	crew, state := loadCrew(run), loadState(run)
	settings := crew.sub("settings")
	if state.num("stage", 0) < len(cycleStages(crew, state.num("cycle", 1))) {
		return nil, stop("not-yet", fmt.Sprintf("The current cycle is not through. Run: advance --run '%s'", run))
	}
	if !contains(directions, a.direction) {
		return nil, stop("bad-argument", "--direction wants one of: "+strings.Join(directions, ", "))
	}
	reason := cut(oneLine(a.reason), 400)
	if reason == "" {
		return nil, stop("bad-argument", "Give the reason in one sentence: --reason '…'. It goes into the log.")
	}
	notes := filepath.Join(run, "notes.md")
	if !isFile(notes) || runeLen(readText(notes)) < minChars {
		return nil, stop("no-notes", fmt.Sprintf("Write what is established so far to %s first (established, patterns, dead ends, "+
			"open questions). A later cycle and the final document build on it.", notes))
	}
	left := cyclesLeft(crew, state)
	if a.direction != "conclude" && left <= 0 {
		return nil, stop("no-cycle-left", fmt.Sprintf("This degree allows %d cycle(s) and they are used. Conclude: reflect --direction conclude --reason '…'",
			settings.num("cycles", 1)))
	}
	logline(run, fmt.Sprintf("cycle %d · reflect: %s — %s", state.num("cycle", 1), a.direction, reason))
	if a.direction == "conclude" {
		writeJSON(stateFile(run), state.set("concluded", true))
		if len(seats(crew, "writer", 0)) > 0 {
			return obj("ok", true, "run", run, "stage", "write", "writes", "writer-1",
				"next", fmt.Sprintf("Run: advance --run '%s'  (it starts the writer), then wait and advance again.", run)), nil
		}
		return closing(run, crew, state, []*dict{}), nil
	}
	cycle := state.num("cycle", 1) + 1
	count := a.researchers
	if count == 0 {
		count = 2
	}
	count = max(1, min(count, settings.num("researchers", 0)))
	cfg = loadConfig(true)
	chain := candidates(cfg, "researcher", settings.str("tier"))
	known := len(seats(crew, "researcher", 0))
	added := []*dict{}
	for i := 0; i < count; i++ {
		added = append(added, seat(fmt.Sprintf("researcher-%d", known+i+1), "researcher", chain, known+i, cycle))
	}
	added = append(added, obj("agent", fmt.Sprintf("reviewer-%d", len(seats(crew, "reviewer", 0))+1), "role", "reviewer",
		"cycle", cycle, "chain", candidates(cfg, "reviewer", "top")))
	described, lines := []*dict{}, []string{}
	for _, agent := range added {
		described = append(described, describe(agent))
		lines = append(lines, agentSection(agent)...)
	}
	writeJSON(crewFile(run), crew.set("agents", append(agentsOf(crew), added...)))
	plan := filepath.Join(run, "plan.md")
	fh, err := os.OpenFile(plan, os.O_APPEND|os.O_WRONLY|os.O_CREATE, 0o666)
	must(err)
	_, err = fh.WriteString("\n" + strings.Join(lines, "\n"))
	must(err)
	must(fh.Close())
	writeJSON(stateFile(run), state.set("cycle", cycle).set("stage", 0).set("started", false).set("agents", []any{}))
	also := ""
	if a.direction == "pivot" {
		also = " and rewrite its Question and Scope for the new direction"
	}
	return obj("ok", true, "run", run, "cycle", cycle, "direction", a.direction, "cycles_left", left-1, "added", described, "plan", plan,
		"next", fmt.Sprintf("Fill in the new sections at the end of the plan%s, then run: advance --run '%s'", also, run)), nil
}

func cmdCheck(given string, cfg *config) (*dict, error) {
	run, err := findRun(cfg, given)
	if err != nil {
		return nil, err
	}
	report := filepath.Join(run, "report.md")
	if !isFile(report) {
		return nil, stop("no-document", "There is no final document yet: "+report)
	}
	result := checkDocument(run, loadCrew(run))
	if result.is("ok") {
		logline(run, fmt.Sprintf("final document checked: %d sources, all cited by the team", result.num("sources", 0)))
	}
	return result, nil
}

// currentStage is the stage a run is in, or "" once the stages of the cycle are through.
func currentStage(crew, state *dict) string {
	if plan := stagePlan(crew, state); state.num("stage", 0) < len(plan) {
		return plan[state.num("stage", 0)]
	}
	return ""
}

func cmdWait(given string, seconds int, cfg *config) (*dict, error) {
	run, err := findRun(cfg, given)
	if err != nil {
		return nil, err
	}
	crew := loadCrew(run)
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for {
		state := loadState(run)
		stage := currentStage(crew, state)
		running, rows := []string{}, []*dict{}
		if stage != "" && state.is("started") {
			for _, a := range strs(state.get("agents")) {
				meta := agentStatus(run, a, stage)
				if status := meta.str("status"); status == "queued" || status == "running" {
					running = append(running, a)
				}
				rows = append(rows, row(meta))
			}
		}
		if len(running) == 0 || !time.Now().Before(deadline) {
			next := "Run wait again."
			if len(running) == 0 {
				next = fmt.Sprintf("Run: advance --run '%s'", run)
			}
			return obj("ok", true, "run", run, "stage", orNil(stage), "finished", len(running) == 0, "running", running,
				"agents", rows, "next", next), nil
		}
		time.Sleep(2 * time.Second)
	}
}

func cmdStatus(given string, cfg *config) (*dict, error) {
	run, err := findRun(cfg, given)
	if err != nil {
		return nil, err
	}
	crew, state := loadCrew(run), loadState(run)
	report := filepath.Join(run, "report.md")
	stage := currentStage(crew, state)
	switch {
	case stage != "":
	case !isFinal(crew, state):
		stage = "reflect"
	case isFile(report):
		stage = "done"
	default:
		stage = "write"
	}
	document := ""
	if isFile(report) {
		document = report
	}
	return obj("ok", true, "run", run, "topic", crew.get("topic"), "degree", crew.get("degree"), "cycle", state.get("cycle"),
		"log", filepath.Join(run, "log.md"), "stage", stage, "document", orNil(document), "agents", summary(run, crew)), nil
}

func cmdRuns(cfg *config) (*dict, error) {
	base := outputBase(cfg)
	rows := []*dict{}
	for _, run := range runsIn(base) {
		crew := readJSON(crewFile(run))
		if len(crew.names()) == 0 {
			continue
		}
		rows = append(rows, obj("run", run, "topic", crew.get("topic"), "degree", crew.get("degree"),
			"written", isFile(filepath.Join(run, "report.md"))))
	}
	return obj("ok", true, "folder", base, "runs", rows), nil
}
