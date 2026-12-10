package deepsearch

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const placeholder = "[["

var (
	sectionHead = regexp.MustCompile(`(?m)^## +((?:researcher|reviewer|panel)-\d+)` + ws + `*$`)
	languageIs  = regexp.MustCompile(`(?m)^Language:` + ws + `*(.+)$`)
	verdictLine = regexp.MustCompile(`(?im)^` + nonWord + `*VERDICT` + nonWord + `+(researcher-\d+)` + nonWord + `+(accept|revise)(?:$|` + nonWord + `)`)
	heading     = regexp.MustCompile(`^(#{1,6})` + ws + `+(.*?)` + ws + `*$`)
)

func timestamp() string { return time.Now().Format("2006-01-02T15:04:05-07:00") }

// clock is the time as a number of seconds, for comparing with the time a file was written.
func clock() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func outputBase(cfg *config) string {
	folder := cfg.project.str("output")
	if folder == "" {
		folder = cfg.str("output")
	}
	if folder == "" {
		folder = "research"
	}
	if folder = expandUser(folder); !filepath.IsAbs(folder) {
		folder = filepath.Join(cwd(), folder)
	}
	return resolve(folder)
}

func crewFile(run string) string  { return filepath.Join(run, ".work", "crew.json") }
func stateFile(run string) string { return filepath.Join(run, ".work", "state.json") }

// runsIn lists the run folders under base, by name.
func runsIn(base string) []string {
	var runs []string
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		if run := filepath.Join(base, e.Name()); isFile(crewFile(run)) {
			runs = append(runs, run)
		}
	}
	return runs
}

// findRun is the run that was named, or the one that was touched last.
func findRun(cfg *config, given string) (string, error) {
	if given != "" {
		run := resolve(expandUser(given))
		if !isFile(crewFile(run)) {
			return "", stop("no-run", run+" is not a run folder.")
		}
		return run, nil
	}
	base := outputBase(cfg)
	runs := runsIn(base)
	if len(runs) == 0 {
		return "", stop("no-run", fmt.Sprintf("No run in %s. Start one with: start --degree <low|medium|hard> --topic '<topic>'", base))
	}
	touched := func(run string) time.Time {
		st, err := os.Stat(crewFile(run))
		if err != nil {
			return time.Time{}
		}
		return st.ModTime()
	}
	sort.SliceStable(runs, func(a, b int) bool { return touched(runs[a]).Before(touched(runs[b])) })
	return runs[len(runs)-1], nil
}

// -- the plan ---------------------------------------------------------------------------------

func planSkeleton(topic string, agents []*dict, language string) string {
	if language == "" {
		language = "[[the language of the user's request, in English: Turkish, English, …]]"
	}
	parts := []string{"# " + topic, "",
		"Language: " + language, "",
		"## Question", "[[The research question in one or two precise sentences.]]", "",
		"## Scope",
		"[[What is in and what is out: period, region, field, depth; what the user will do with the answer.]]", "",
		"## Key terms", "[[Definitions the whole team must share. Delete this section when none are needed.]]", ""}
	for _, a := range agents {
		parts = append(parts, agentSection(a)...)
	}
	return strings.Join(parts, "\n")
}

func agentSection(a *dict) []string {
	if a.str("role") == "researcher" {
		return []string{"## " + a.str("agent"),
			"Persona: [[An acclaimed master researcher of the field this angle belongs to: field, speciality, " +
				"what they are known for. A role, never a real person's name.]]",
			"Angle: [[The part of the question this researcher owns, as an objective: what their notes must cover.]]",
			"Not yours: [[What the other researchers cover, so that this one leaves it alone.]]",
			"Sources: [[The kinds of source to start from: which registries, journals, filings, datasets, vendors' docs.]]",
			"Hypothesis: [[The answer you expect on this angle and why, and what evidence would refute it.]]",
			"Questions:", "- [[A concrete question to answer]]", "- [[…]]", ""}
	}
	return []string{"## " + a.str("agent"),
		"Persona: [[A professor who wrote the standard book on this topic and has reviewed the field " +
			"for decades: field, what they are strict about. A role, never a real person's name.]]", ""}
}

// readPlan returns what everybody is told, and the section of each agent.
func readPlan(run string) (head string, sections map[string]string) {
	text := readText(filepath.Join(run, "plan.md"))
	marks := sectionHead.FindAllStringSubmatchIndex(text, -1)
	sections = map[string]string{}
	if len(marks) == 0 {
		return strings.TrimSpace(text), sections
	}
	for i, m := range marks {
		end := len(text)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		sections[text[m[2]:m[3]]] = strings.TrimSpace(text[m[1]:end])
	}
	return strings.TrimSpace(text[:marks[0][0]]), sections
}

// planGaps says what keeps the plan of this cycle from being run; "" when it is ready.
func planGaps(run string, crew *dict, cycle int) string {
	head, sections := readPlan(run)
	filled, missing := head, []string{}
	for _, a := range agentsOf(crew) {
		if cycleOf(a) != cycle {
			continue
		}
		if sections[a.str("agent")] == "" {
			missing = append(missing, a.str("agent"))
		}
		filled += sections[a.str("agent")]
	}
	if !strings.Contains(filled, placeholder) && len(missing) == 0 {
		return ""
	}
	which := ""
	if len(missing) > 0 {
		which = ": " + strings.Join(missing, ", ")
	}
	return fmt.Sprintf("The plan still has [[…]] placeholders or a missing section%s. Fill in %s first.", which, filepath.Join(run, "plan.md"))
}

// -- crew and state ---------------------------------------------------------------------------

func loadCrew(run string) *dict {
	crew := readJSON(crewFile(run))
	if crew == nil {
		crew = obj()
	}
	if crew.sub("settings") == nil {
		crew.set("settings", obj())
	}
	return crew
}

func loadState(run string) *dict {
	return obj("cycle", 1, "stage", 0, "started", false, "agents", []any{}).update(readJSON(stateFile(run)))
}

func agentsOf(crew *dict) []*dict { return dicts(crew.get("agents")) }

func cycleOf(agent *dict) int { return agent.num("cycle", 1) }

// seats names the agents of a kind (researcher, reviewer, panel, writer); cycle 0 means of
// every cycle.
func seats(crew *dict, kind string, cycle int) []string {
	names := []string{}
	for _, a := range agentsOf(crew) {
		if strings.HasPrefix(a.str("agent"), kind) && (cycle == 0 || cycleOf(a) == cycle) {
			names = append(names, a.str("agent"))
		}
	}
	return names
}

// logline adds one line to the run's decision log: what happened and when, for whoever picks
// the run up later.
func logline(run, text string) {
	path := filepath.Join(run, "log.md")
	if _, err := os.Stat(path); err != nil {
		writeText(path, "# Log\n\n")
	}
	fh, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o666)
	must(err)
	defer fh.Close()
	_, err = fmt.Fprintf(fh, "- %s  %s\n", time.Now().Format("2006-01-02 15:04"), text)
	must(err)
}

func agentDir(run, agent, stage string) string {
	return filepath.Join(run, ".work", "runs", agent+"."+stage)
}

func metaFile(run, agent, stage string) string {
	return filepath.Join(agentDir(run, agent, stage), "meta.json")
}

// outPath is where an agent's document goes.
func outPath(run, agent string) string {
	switch {
	case strings.HasPrefix(agent, "writer"):
		return filepath.Join(run, "report.md")
	case strings.HasPrefix(agent, "researcher"):
		return filepath.Join(run, "findings", agent+".md")
	}
	return filepath.Join(run, "reviews", agent+".md")
}

// agentStatus is the record of an agent's run in a stage (nil when it never ran). A document
// the caller was asked to write is done once the file is there.
func agentStatus(run, agent, stage string) *dict {
	meta := readJSON(metaFile(run, agent, stage))
	if meta.str("status") != "you" {
		return meta
	}
	st, err := os.Stat(meta.str("out"))
	if err == nil && st.Mode().IsRegular() && float64(st.ModTime().UnixNano())/1e9 > meta.float("since") &&
		runeLen(readText(meta.str("out"))) >= minChars {
		meta.set("status", "done")
	}
	return meta
}

// row is an agent's record as the caller is told about it.
func row(meta *dict) *dict {
	r := obj()
	for _, key := range []string{"agent", "stage", "status", "provider", "model", "minutes", "error"} {
		if v := meta.get(key); v != nil && v != "" {
			r.set(key, v)
		}
	}
	if attempts := dicts(meta.get("attempts")); len(attempts) > 1 {
		r.set("attempts", attempts)
	}
	return r
}

// summary lists every run of every agent so far.
func summary(run string, crew *dict) []*dict {
	rows := []*dict{}
	for _, a := range agentsOf(crew) {
		for _, stage := range stages {
			if meta := agentStatus(run, a.str("agent"), stage); len(meta.names()) > 0 {
				rows = append(rows, row(meta))
			}
		}
	}
	return rows
}

// -- stages -----------------------------------------------------------------------------------

// verdicts returns accept or revise per researcher. Any reviewer asking for a revision is
// enough, and a researcher no reviewer ruled on is sent back too: silence is not approval.
func verdicts(run string, reviewers, researchers []string) *dict {
	found, readAny := map[string]string{}, false
	for _, r := range reviewers {
		path := outPath(run, r)
		if !isFile(path) {
			continue
		}
		readAny = true
		for _, m := range verdictLine.FindAllStringSubmatch(readText(path), -1) {
			who, what := strings.ToLower(m[1]), strings.ToLower(m[2])
			if what == "revise" || found[who] == "" {
				found[who] = what
			}
		}
	}
	ruled := obj()
	if !readAny {
		return ruled
	}
	for _, r := range researchers {
		if found[r] == "accept" {
			ruled.set(r, "accept")
		} else {
			ruled.set(r, "revise")
		}
	}
	return ruled
}

// written names the researchers of a cycle whose notes exist.
func written(run string, crew *dict, cycle int) []string {
	names := []string{}
	for _, n := range seats(crew, "researcher", cycle) {
		if isFile(outPath(run, n)) {
			names = append(names, n)
		}
	}
	return names
}

// cycleStages: the second panel sits once, on the first cycle: later cycles are smaller and
// reviewed once.
func cycleStages(crew *dict, cycle int) []string {
	if crew.sub("settings").is("panel") && cycle == 1 {
		return append([]string{}, stages...)
	}
	return append([]string{}, stages[:3]...)
}

func cyclesLeft(crew, state *dict) int {
	return crew.sub("settings").num("cycles", 1) - state.num("cycle", 1)
}

// isFinal: no further cycle will follow this one: the caller concluded, or the degree's cycles
// are used.
func isFinal(crew, state *dict) bool {
	return state.is("concluded") || cyclesLeft(crew, state) <= 0
}

func stagePlan(crew, state *dict) []string {
	plan := cycleStages(crew, state.num("cycle", 1))
	if isFinal(crew, state) && len(seats(crew, "writer", 0)) > 0 {
		plan = append(plan, "write")
	}
	return plan
}

// stageAgents names who works in a stage: in a revision, those the review sent back.
func stageAgents(run string, crew *dict, stage string, cycle int) []string {
	switch stage {
	case "research":
		return seats(crew, "researcher", cycle)
	case "write":
		return seats(crew, "writer", 0)
	case "review":
		return seats(crew, "reviewer", cycle)
	case "panel":
		return seats(crew, "panel", cycle)
	}
	judges := "panel"
	if stage == "revise" {
		judges = "reviewer"
	}
	ruled := verdicts(run, seats(crew, judges, cycle), written(run, crew, cycle))
	back := []string{}
	for _, r := range ruled.names() {
		if ruled.str(r) == "revise" {
			back = append(back, r)
		}
	}
	return back
}

// allVerdicts says where every researcher stands after the last review that ruled on them.
func allVerdicts(run string, crew *dict) *dict {
	cycles := map[int]bool{}
	for _, a := range agentsOf(crew) {
		cycles[cycleOf(a)] = true
	}
	order := []int{}
	for c := range cycles {
		order = append(order, c)
	}
	sort.Ints(order)
	found := obj()
	for _, cycle := range order {
		judges := seats(crew, "panel", cycle)
		if len(judges) == 0 {
			judges = seats(crew, "reviewer", cycle)
		}
		found.update(verdicts(run, judges, seats(crew, "researcher", cycle)))
	}
	return found
}

// -- what the caller reads ----------------------------------------------------------------------

// withoutBlocks is the document minus every section whose heading drop matches (with what is
// under it).
func withoutBlocks(text string, drop func(heading string) bool) string {
	kept, skipping := []string{}, 0
	for _, line := range splitLines(text) {
		if m := heading.FindStringSubmatch(line); m != nil {
			level := len(m[1])
			if skipping > 0 && level <= skipping {
				skipping = 0
			}
			if skipping == 0 && drop(strings.ToLower(m[2])) {
				skipping = level
			}
		}
		if skipping == 0 {
			kept = append(kept, line)
		}
	}
	return strings.TrimSpace(blankRun.ReplaceAllString(strings.Join(kept, "\n"), "\n\n"))
}

// writeDigest writes what the caller needs to decide the next step, cut from the documents
// without a model: each researcher's takeaways, hypothesis and gaps (not the findings behind
// them), and each review without its point-by-point lists. A fraction of the full text.
func writeDigest(run string, crew *dict, cycle int) string {
	parts := []string{fmt.Sprintf("# Digest of cycle %d\n\nCut mechanically from the documents; the full texts are in findings/ and reviews/.", cycle)}
	add := func(names []string, drop func(string) bool) {
		for _, n := range names {
			if isFile(outPath(run, n)) {
				parts = append(parts, fmt.Sprintf("===== %s =====\n%s", n, withoutBlocks(readText(outPath(run, n)), drop)))
			}
		}
	}
	add(seats(crew, "researcher", cycle), func(h string) bool { return hasPrefix(h, "cited findings", "inferences", "changes") })
	add(append(seats(crew, "reviewer", cycle), seats(crew, "panel", cycle)...), func(h string) bool { return hasPrefix(h, "researcher-") })
	path := filepath.Join(run, "digest.md")
	writeText(path, strings.Join(parts, "\n\n")+"\n")
	return path
}

// -- prompts ----------------------------------------------------------------------------------

func bullets(items []string) string {
	lines := []string{}
	for _, item := range items {
		lines = append(lines, "- "+item)
	}
	return strings.Join(lines, "\n")
}

// buildPrompt is everything one agent is told in one stage.
func buildPrompt(run string, crew *dict, agent, stage string) (string, error) {
	head, sections := readPlan(run)
	cycle := 1
	for _, a := range agentsOf(crew) {
		if a.str("agent") == agent {
			cycle = cycleOf(a)
			break
		}
	}
	settings := crew.sub("settings")
	words := settings.num("words", 0)
	language := crew.str("language")
	if m := languageIs.FindStringSubmatch(head); language == "" && m != nil {
		language = m[1]
	}
	if language == "" {
		language = "the language of the plan"
	}
	doc := func(title, path string) string {
		return fmt.Sprintf("===== %s =====\n%s\n===== end of %s =====", title, strings.TrimSpace(readText(path)), title)
	}
	docs := func(kind string, cycle int) []string {
		found := []string{}
		for _, n := range seats(crew, kind, cycle) {
			if isFile(outPath(run, n)) {
				found = append(found, doc(n, outPath(run, n)))
			}
		}
		return found
	}
	together := func(list []string) string { return strings.Join(list, "\n\n") }

	var roleFiles []string
	switch stage {
	case "research":
		roleFiles = []string{"researcher"}
	case "revise", "revise2":
		roleFiles = []string{"researcher", "revise"}
	case "write":
		roleFiles = []string{"writer"}
	case "panel":
		roleFiles = []string{"reviewer", "panel"}
	default:
		roleFiles = []string{"reviewer"}
	}
	parts := []string{}
	for _, name := range roleFiles {
		text, err := roleText(name)
		if err != nil {
			return "", err
		}
		parts = append(parts, text)
	}
	parts = append(parts, "THE RESEARCH PLAN (shared by the whole team)\n\n"+head)
	if notes := projectNotes(crew.sub("project")); len(notes) > 0 {
		parts = append(parts, "PROJECT NOTES\n\n"+bullets(notes))
	}
	if earlier := crew.str("earlier"); earlier != "" && isFile(earlier) && (stage == "research" || stage == "write") {
		parts = append(parts, "EARLIER RESEARCH ON THIS TOPIC (already delivered to the user: build on it, and look again only at "+
			"what the plan asks)\n\n"+cut(strings.TrimSpace(readText(earlier)), 24000))
	}
	if memo := filepath.Join(run, "notes.md"); isFile(memo) && (stage == "write" || (cycle > 1 && stage == "research")) {
		how := ": build on it, do not repeat it"
		if stage == "write" {
			how = ""
		}
		parts = append(parts, fmt.Sprintf("WHAT THE TEAM HAS ESTABLISHED SO FAR (the orchestrator's notes on the reviewed research%s)\n\n", how)+
			strings.TrimSpace(readText(memo)))
	}
	end := func() string { return strings.Join(parts, "\n\n---\n\n") + "\n" }
	if stage == "write" {
		parts = append(parts, "THE RESEARCH (as it stands after review and revision)\n\n"+together(docs("researcher", 0)),
			"THE REVIEWS\n\n"+together(append(docs("reviewer", 0), docs("panel", 0)...)),
			howResearched(run, crew),
			fmt.Sprintf("LIMITS\n\n- Write in %s.\n- As long as the answer needs, usually around %d words.\n- Your whole answer "+
				"is the document: start with its title, no greeting and no closing remark.", language, words*2))
		return end(), nil
	}
	parts = append(parts, fmt.Sprintf("YOUR ASSIGNMENT: you are %s\n\n%s", agent, sections[agent]))
	switch stage {
	case "revise", "revise2":
		own := outPath(run, agent)
		reviews := "reviewer"
		if stage == "revise2" {
			reviews = "panel"
		}
		parts = append(parts, "YOUR EARLIER DOCUMENT\n\n"+doc(agent, own), "THE REVIEW YOU ANSWER\n\n"+together(docs(reviews, cycle)))
		if gone := deadLinks(run, own); len(gone) > 0 {
			parts = append(parts, "LINK CHECK (automatic): these links of yours did not open. Replace or drop them.\n\n"+bullets(gone))
		}
	case "review":
		parts = append(parts, "THE RESEARCH TO REVIEW\n\n"+together(docs("researcher", cycle)))
	case "panel":
		parts = append(parts, "THE FIRST REVIEW\n\n"+together(docs("reviewer", cycle)),
			"THE RESEARCH AS IT STANDS AFTER THAT REVIEW\n\n"+together(docs("researcher", cycle)))
	}
	if broken := brokenLinks(run, crew, cycle); broken != "" && (stage == "review" || stage == "panel") {
		parts = append(parts, broken)
	}
	limits := []string{fmt.Sprintf("Write in %s; keep the section headings of the template exactly as they are, in English.", language)}
	if strings.HasPrefix(agent, "researcher") {
		limits = append(limits, fmt.Sprintf("At most %d words.", words),
			fmt.Sprintf("About %d searches and page reads in all. Stop earlier when your questions are answered or nothing new "+
				"turns up; do not go past it to be thorough.", settings.num("calls", 12)))
	} else {
		limits = append(limits, fmt.Sprintf("At most %d words.", max(400, words/2)),
			"Open about three sources per researcher, more only where a conclusion hangs on one.")
	}
	limits = append(limits, "Your whole answer is the document: start with its first heading, no greeting and no closing remark.")
	parts = append(parts, "LIMITS\n\n"+bullets(limits))
	return end(), nil
}

// projectNotes is what the project's own settings add to every prompt.
func projectNotes(project *dict) []string {
	notes := []string{}
	if focus := project.str("focus"); focus != "" {
		notes = append(notes, "Context of the project this research is for: "+focus)
	}
	if prefer := strs(project.get("prefer_sources")); len(prefer) > 0 {
		notes = append(notes, "Prefer these sources: "+strings.Join(prefer, ", "))
	}
	if avoid := strs(project.get("avoid_sources")); len(avoid) > 0 {
		notes = append(notes, "Leave these sources out: "+strings.Join(avoid, ", "))
	}
	if citation := project.str("citation"); citation != "" {
		notes = append(notes, "Cite sources as: "+citation)
	}
	return notes
}

// howResearched gives the writer the facts for the section of that name: who ran on what, and
// what the caller decided between the cycles.
func howResearched(run string, crew *dict) string {
	ran := []string{}
	for _, r := range summary(run, crew) {
		if r.str("status") == "done" {
			on := r.str("model")
			if on == "" {
				on = "the orchestrator"
			}
			ran = append(ran, fmt.Sprintf("- %s: %s on %s", r.str("agent"), r.str("stage"), on))
		}
	}
	decided := []string{}
	for _, ln := range splitLines(readText(filepath.Join(run, "log.md"))) {
		if strings.Contains(ln, "reflect:") {
			decided = append(decided, strings.TrimSpace(ln))
		}
	}
	text := fmt.Sprintf("HOW THIS WAS RESEARCHED (facts for that section)\n\nDegree: %s\n%s", crew.str("degree"), strings.Join(ran, "\n"))
	if len(decided) > 0 {
		text += "\nDecisions:\n" + strings.Join(decided, "\n")
	}
	return text
}

// brokenLinks tells a reviewer which cited links of the cycle's researchers did not open.
func brokenLinks(run string, crew *dict, cycle int) string {
	rows := []string{}
	for _, n := range seats(crew, "researcher", cycle) {
		if gone := deadLinks(run, outPath(run, n)); len(gone) > 0 {
			rows = append(rows, fmt.Sprintf("- %s: %s", n, strings.Join(gone, ", ")))
		}
	}
	if len(rows) == 0 {
		return ""
	}
	return "LINK CHECK (automatic, no model involved): these cited links did not open (the page does not exist).\n\n" + strings.Join(rows, "\n")
}

// -- running an agent -------------------------------------------------------------------------

// copyFile copies a file as it is.
func copyFile(from, to string) {
	data, err := os.ReadFile(from)
	must(err)
	must(os.WriteFile(to, data, 0o666))
}

// launch starts one agent in the background, or hands its prompt to the caller when no CLI
// can run it.
func launch(run string, crew *dict, agent, stage string, cfg *config) (*dict, error) {
	prompt, err := buildPrompt(run, crew, agent, stage)
	if err != nil {
		return nil, err
	}
	seat := obj()
	for _, a := range agentsOf(crew) {
		if a.str("agent") == agent {
			seat = a
			break
		}
	}
	dir := agentDir(run, agent, stage)
	out := outPath(run, agent)
	must(os.MkdirAll(filepath.Join(dir, "cwd"), 0o777))
	must(os.MkdirAll(filepath.Dir(out), 0o777))
	if isFile(out) { // a revision replaces it: keep what it replaces
		history := filepath.Join(run, ".work", "history")
		must(os.MkdirAll(history, 0o777))
		copyFile(out, filepath.Join(history, fmt.Sprintf("%s.before-%s.md", agent, stage)))
	}
	promptFile := filepath.Join(dir, "prompt.md")
	writeText(promptFile, prompt)
	chain := []*dict{}
	for _, c := range dicts(seat.get("chain")) {
		if findCLI(c.str("provider"), cfg) != "" {
			chain = append(chain, c)
		}
	}
	tier, status := "top", "you"
	if len(chain) > 0 {
		tier, status = chain[0].str("tier"), "queued"
	}
	minutes := crew.sub("timeouts").num(tier, 30)
	writeJSON(metaFile(run, agent, stage), obj("agent", agent, "stage", stage, "role", seat.str("role"), "out", out, "chain", chain,
		"timeout_minutes", minutes, "created", timestamp(), "since", clock(), "status", status, "attempts", []any{}))
	if len(chain) == 0 {
		return obj("agent", agent, "runs", "you", "prompt_file", promptFile, "save_to", out), nil
	}
	must(startDetached([]string{"deepsearch", "_exec", run, agent, stage}, run, filepath.Join(dir, "runner.log")))
	return obj("agent", agent, "provider", chain[0].str("provider"), "model", modelAt(chain[0]), "timeout_minutes", minutes), nil
}

// execute runs in the detached child: try the agent's providers in order until one answers.
func execute(run, agent, stage string) {
	dir := agentDir(run, agent, stage)
	meta := readJSON(metaFile(run, agent, stage))
	if meta == nil {
		meta = obj()
	}
	cfg := loadConfig(false) // only to find a binary the user configured
	prompt := readText(filepath.Join(dir, "prompt.md"))
	started := time.Now()
	attempts := dicts(meta.get("attempts"))
	finish := func(status, why string) {
		meta.set("status", status).set("finished", timestamp()).set("minutes", math.Round(time.Since(started).Minutes()*10)/10)
		if why != "" {
			meta.set("error", why)
		}
		writeJSON(metaFile(run, agent, stage), meta)
	}
	last := "no provider CLI is installed for this agent"
	for n, c := range dicts(meta.get("chain")) {
		binary := findCLI(c.str("provider"), cfg)
		if binary == "" {
			continue
		}
		meta.set("status", "running").set("provider", c.str("provider")).set("model", c.str("model")).
			set("effort", c.get("effort")).set("tier", c.str("tier"))
		writeJSON(metaFile(run, agent, stage), meta)
		res := ask(c.str("provider"), binary, c, prompt, filepath.Join(dir, "cwd"),
			time.Duration(meta.num("timeout_minutes", 30))*time.Minute, filepath.Join(dir, fmt.Sprintf("cli.%d.log", n+1)))
		if res.outcome == "done" && runeLen(res.text) < minChars {
			res = answer{outcome: "error", err: fmt.Sprintf("the answer was only %d characters", runeLen(res.text))}
		}
		attempts = append(attempts, obj("provider", c.str("provider"), "model", c.str("model"), "outcome", res.outcome))
		meta.set("attempts", attempts)
		if res.outcome == "done" {
			writeText(meta.str("out"), strings.TrimSpace(res.text)+"\n")
			finish("done", "")
			return
		}
		if last = res.err; last == "" {
			last = res.outcome
		}
		if res.outcome == "timeout" {
			finish("timeout", last) // a second model would take as long again
			return
		}
	}
	finish(failedAs(attempts), last)
}

// failedAs names how an agent failed: limit or no_model when every provider said the same,
// else error.
func failedAs(attempts []*dict) string {
	outcomes := map[string]bool{}
	for _, a := range attempts {
		outcomes[a.str("outcome")] = true
	}
	switch {
	case len(outcomes) == 1 && outcomes["limit"]:
		return "limit"
	case len(outcomes) == 1 && outcomes["model"]:
		return "no_model"
	}
	return "error"
}
