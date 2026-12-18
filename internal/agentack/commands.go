package agentack

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// call is one command being carried out: what was asked, where, and with which settings.
type call struct {
	values
	stdin   io.Reader
	stdout  io.Writer
	project string
	cfg     *Obj
}

func (c *call) out(data any, code int) int {
	fmt.Fprintln(c.stdout, pretty(data))
	return code
}

// fail prints {"error": message} with any extra keys, and returns the exit code.
func (c *call) fail(message string, code int, extra ...any) int {
	return c.out(obj("error", message).with(extra...), code)
}

func (c *call) print(text string) int {
	fmt.Fprintln(c.stdout, text)
	return 0
}

// notSetUp answers a command that needs a roster when there is none: exit code 3.
func (c *call) notSetUp() int {
	return c.fail("Agentack is not set up yet", 3, "next", "run `detect`, ask the user which providers to "+
		"use, then `setup --providers ...`")
}

func (c *call) configured() bool { return c.cfg.truthy("_configured") }

// detectHost guesses which agent this helper was started from, by the variables that agent sets.
func detectHost() string {
	has := func(match func(key string) bool) bool {
		for _, kv := range os.Environ() {
			if key, _, _ := strings.Cut(kv, "="); match(key) {
				return true
			}
		}
		return false
	}
	switch {
	case os.Getenv("CLAUDECODE") != "" || os.Getenv("CLAUDE_CODE_ENTRYPOINT") != "":
		return "claude"
	case has(func(k string) bool { return strings.HasPrefix(k, "CODEX_") && k != "CODEX_HOME" }):
		return "codex"
	case has(func(k string) bool { return strings.HasPrefix(k, "ANTIGRAVITY_") }):
		return "agy"
	case has(func(k string) bool { return strings.HasPrefix(k, "KIRO_") && k != "KIRO_HOME" && k != "KIRO_API_KEY" }):
		return "kiro"
	}
	return "unknown"
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func environment(project string) *Obj {
	var guide any
	for _, n := range []string{"CLAUDE.md", "AGENTS.md"} {
		if guide == nil && isFile(filepath.Join(project, n)) {
			guide = n
		}
	}
	return obj("git", onPath("git"), "git_repo", exists(filepath.Join(project, ".git")), "project", project,
		"port_tools", onPath("lsof") || onPath("ss"), "project_guide", guide,
		"project_initialised", savedProfile(project).size() > 0)
}

func activeProviders(cfg *Obj) []string {
	out := []string{}
	for _, p := range strs(cfg.get("order")) {
		if !cfg.obj("providers").obj(p).truthy("disabled") {
			out = append(out, p)
		}
	}
	return out
}

func setAside(prov *provider, entry *Obj) *Obj {
	kind := or(entry.str("disabled_kind"), "unknown")
	fix := fmt.Sprintf("run `%s` once by hand to see what it reports; if it asks you to sign in: %s", prov.bins[0], prov.signIn)
	switch kind {
	case "not installed":
		fix = fmt.Sprintf("install it (%s)", or(prov.docs, prov.label))
	case "sign-in":
		fix = prov.signIn
	}
	return obj("level", "action", "provider", prov.name, "kind", kind,
		"text", fmt.Sprintf("%s is set aside: %s", prov.label, show(entry.get("disabled"))),
		"fix", fix, "then", "/agentack verify")
}

func info(text string, kv ...any) *Obj { return obj("level", "info", "text", text).with(kv...) }

// nextSteps is what this user should know or fix, most important first. `action` items have a
// `fix`.
func nextSteps(cfg *Obj, project string) []*Obj {
	steps := []*Obj{}
	order := strs(cfg.get("order"))
	active := activeProviders(cfg)
	for _, p := range order {
		if entry := cfg.obj("providers").obj(p); entry.truthy("disabled") && providers[p] != nil {
			steps = append(steps, setAside(providers[p], entry))
		}
	}
	if len(active) == 0 {
		steps = append(steps, obj("level", "action", "text", "no provider is usable right now",
			"fix", "sign in to at least one agent CLI", "then", "/agentack verify"))
	}
	env := environment(project)
	if !env.truthy("git") || !env.truthy("git_repo") {
		steps = append(steps, obj("level", "action", "text", "this folder is not a git repository",
			"fix", "run /agentack inside your project's repository (git init if it is new)"))
	} else if !env.truthy("project_initialised") {
		steps = append(steps, info("this project has not been scanned yet; it happens by itself "+
			"on the first task, or now with /agentack init"))
	}
	if ignored := strs(cfg.get("_project_ignored")); len(ignored) > 0 {
		steps = append(steps, info(fmt.Sprintf("this project's .agentack.json sets %s; a project file may only "+
			"set %s, so that is ignored. Settings for this machine live in %s (/agentack setup).",
			strings.Join(ignored, ", "), strings.Join(projectKeys, ", "), configPath())))
	}
	for _, r := range rosterTable(cfg) {
		if fit := integer(r.get("fit")); fit > 0 && fit <= weak {
			steps = append(steps, info(fmt.Sprintf("%s runs on %s, which is rated weak at %s work (%d/5). "+
				"Adding a provider that is strong at it would move this role there.",
				r.str("role"), r.str("primary"), r.str("skill"), fit)))
			break
		}
	}
	if reviewed, err := time.ParseInLocation("2006-01-02", ratingsReviewed, time.Local); err == nil {
		if age := int(time.Since(reviewed).Hours() / 24); age > 90 {
			steps = append(steps, info(fmt.Sprintf("the provider ratings are %d days old; models move fast, "+
				"so update Agentack (install the newest skillbook)", age)))
		}
	}
	vendors := map[string]bool{}
	for _, p := range active {
		vendors[providers[p].vendor] = true
	}
	if len(vendors) == 1 {
		steps = append(steps, info("one provider in use: review runs on the same vendor in a fresh "+
			"context, and there is nothing to fall back to on a usage limit. Add a second provider "+
			"any time with /agentack setup."))
	}
	if !cfg.obj("limit_fallback").truthy("enabled") {
		return steps
	}
	if contains(active, "claude") && !hookInstalled() {
		steps = append(steps, info("Claude usage is not measured (no status line hook), so a "+
			"switch away from Claude happens only after it reports a limit.", "fix", "/agentack setup can install the hook"))
	}
	if contains(active, "agy") && !env.truthy("port_tools") {
		steps = append(steps, info("Antigravity usage cannot be measured without `lsof` or `ss`.", "fix", "install lsof"))
	}
	if contains(active, "cursor") {
		steps = append(steps, info("Cursor usage cannot be measured; it is switched away from only after it reports a limit."))
	}
	if contains(active, "opencode") {
		steps = append(steps, info("OpenCode usage cannot be measured; it is switched away from only after it reports a limit."))
	}
	return steps
}

// crewSummary is the roster in the few facts a person wants: who builds, reviews and decides.
func crewSummary(cfg *Obj) *Obj {
	primary := map[string]any{}
	for _, r := range rosterTable(cfg) {
		primary[r.str("role")] = r.get("primary")
	}
	order := strs(cfg.get("order"))
	active := activeProviders(cfg)
	aside := []string{}
	for _, p := range order {
		if !contains(active, p) {
			aside = append(aside, p)
		}
	}
	builder, _, _ := strings.Cut(text(primary["backend"]), ":")
	reviewer, _, _ := strings.Cut(text(primary["reviewer"]), ":")
	var second, images any
	deciders, _ := candidates("decider", cfg, loadLimits(), "")
	for _, c := range deciders {
		if second == nil && c.str("vendor") != deciders[0].str("vendor") && cfg.truthy("second_opinion") {
			second = c.str("provider") + ":" + c.str("model")
		}
	}
	if able := imageProviders(cfg); len(able) > 0 {
		images = able[0]
	}
	fb := cfg.obj("limit_fallback")
	fallback, measured := "off", []string{}
	if fb.truthy("enabled") {
		fallback = fmt.Sprintf("on, switch at %d%%", integer(fb.get("switch_at_percent")))
		for _, p := range active {
			if p == "codex" || p == "kiro" || p == "agy" {
				measured = append(measured, p)
			}
		}
		if contains(active, "claude") && hookInstalled() {
			measured = append(measured, "claude")
		}
	}
	return obj(
		"in_use", active, "set_aside", aside,
		"builds", primary["backend"], "mechanical", primary["scout"],
		"plans", primary["architect"], "reviews", primary["reviewer"],
		"designs", primary["designer"], "images", images,
		"review_is_independent", builder != "" && reviewer != "" && providers[builder].vendor != providers[reviewer].vendor,
		"decides", primary["decider"], "second_opinion", second,
		"limit_fallback", fallback, "usage_measured_for", measured,
	)
}

func ratings(cfg *Obj, name string) *Obj {
	out := obj()
	for _, k := range skills {
		out.set(k, rating(cfg, name, k))
	}
	return out
}

func cmdDetect(c *call) int {
	found := []*Obj{}
	var installed []string
	for _, name := range providerNames {
		p := providers[name].detect(c.cfg)
		if p.truthy("installed") {
			installed = append(installed, name)
		}
		found = append(found, p.set("ratings", ratings(c.cfg, name)).set("can_generate_images", providers[name].image))
	}
	total := func(name string) int {
		sum := 0
		for _, k := range skills {
			sum += rating(c.cfg, name, k)
		}
		return sum
	}
	byFit := append([]string{}, installed...)
	sort.SliceStable(byFit, func(a, b int) bool { return total(byFit[a]) > total(byFit[b]) })
	return c.out(obj("version", buildinfo.Version(), "configured", c.configured(),
		"selected", c.cfg.get("order"), "host", detectHost(), "environment", environment(c.project),
		"suggested_order", byFit, "ratings_reviewed", ratingsReviewed,
		"note", "`auth` is only a hint read from files, env vars or a status command. "+
			"`doctor --ping` sends a real one-word prompt and is the actual test.",
		"config", configPath(), "providers", found), 0)
}

func scorecard(cfg *Obj, names []string) *Obj {
	rated := obj()
	for _, n := range names {
		if providers[n] != nil {
			rated.set(n, ratings(cfg, n))
		}
	}
	return obj("reviewed", ratingsReviewed,
		"scale", "5 leads the field · 4 strong · 3 adequate or not yet rated · 2 weak, last resort · 1 do not use",
		"providers", rated)
}

func rosterPayload(cfg *Obj) *Obj {
	fb := cfg.obj("limit_fallback")
	order := strs(cfg.get("order"))
	vendors := map[string]bool{}
	deciders, _ := candidates("decider", cfg, loadLimits(), "")
	for _, d := range deciders {
		vendors[d.str("vendor")] = true
	}
	return obj("order", order, "summary", crewSummary(cfg),
		"strengths", scorecard(cfg, order),
		"roster", rosterTable(cfg), "notes", rosterNotes(cfg),
		"limit_fallback", obj("enabled", fb.get("enabled"), "switch_at_percent", fb.get("switch_at_percent"),
			"builders_may_drop_one_tier", fb.get("builders_may_drop_one_tier")),
		"second_opinion", cfg.truthy("second_opinion") && len(vendors) > 1,
		"single_provider", len(order) == 1, "verified", cfg.truthy("verified_at"))
}

// unitBuilders are the builder names per layer for this project's units.
func unitBuilders(prof *Obj) any {
	if prof == nil {
		return nil
	}
	out := obj()
	for _, layer := range builders {
		names := []string{}
		for _, u := range objs(prof.get("units")) {
			if u.str("layer") == layer || u.str("layer") == "fullstack" {
				names = append(names, unitLabel(layer, u))
			}
		}
		sort.Strings(names)
		out.set(layer, append([]string{}, uniq(names)...))
	}
	return out
}

func cmdRoster(c *call) int {
	if !c.configured() {
		return c.notSetUp()
	}
	data := rosterPayload(c.cfg)
	data.set("next_steps", nextSteps(c.cfg, c.project))
	data.set("builders", unitBuilders(effective(c.cfg)))
	if !c.on("md") {
		return c.out(data, 0)
	}
	return c.print(rosterMarkdown(data))
}

func rosterMarkdown(data *Obj) string {
	dash := func(s string) string { return or(s, "—") }
	out := []string{"| Role | Tier | Model | Fit | Brief style | Fallbacks |", "|---|---|---|---|---|---|"}
	for _, r := range objs(data.get("roster")) {
		model := or(r.str("primary"), "— none")
		if r.truthy("substituted") {
			model += fmt.Sprintf(" (%s)", r.str("runs_on"))
		}
		role := r.str("role")
		if names := strs(asObj(data.get("builders")).get(role)); len(names) > 0 {
			role += fmt.Sprintf(" (%s)", strings.Join(names, ", "))
		}
		fit := ""
		if r.truthy("fit") {
			fit = fmt.Sprintf("%d/5 %s", integer(r.get("fit")), r.str("skill"))
		}
		out = append(out, fmt.Sprintf("| %s | %s %s | %s | %s | %s | %s |", role, r.str("tier"), tierPurpose[r.str("tier")],
			model, dash(fit), dash(r.str("style")), dash(strings.Join(strs(r.get("fallbacks")), ", "))))
	}
	fallback := "off"
	if fb := data.obj("limit_fallback"); fb.truthy("enabled") {
		fallback = fmt.Sprintf("on (switch at %d%%)", integer(fb.get("switch_at_percent")))
	}
	out = append(out, "", "Limit fallback: "+fallback)
	for _, note := range strs(data.get("notes")) {
		out = append(out, "ℹ "+note)
	}
	for _, step := range objs(data.get("next_steps")) {
		if step.str("level") == "action" {
			out = append(out, fmt.Sprintf("→ %s. Fix: %s", step.str("text"), step.str("fix")))
		}
	}
	example := ""
	if order := strs(data.get("order")); len(order) > 1 {
		example = fmt.Sprintf(", e.g. `/agentack put the mechanical work on %s`", providers[order[len(order)-1]].label)
	}
	return strings.Join(append(out, "", fmt.Sprintf("To change who does what, ask in plain words%s. `/agentack verify` tests the models "+
		"again; `/agentack setup` adds or removes providers.", example)), "\n")
}

// cmdStrengths shows what each provider is rated at (1–5 per kind of work). Evidence:
// references/strengths.md.
func cmdStrengths(c *call) int {
	names := strs(c.cfg.get("order"))
	if len(names) == 0 {
		for _, n := range providerNames {
			if providers[n].find(c.cfg) != "" {
				names = append(names, n)
			}
		}
	}
	card := scorecard(c.cfg, names)
	if !c.on("md") {
		return c.out(card, 0)
	}
	out := []string{"| Provider | " + strings.Join(skills, " | ") + " |", "|---|" + strings.Repeat("---|", len(skills))}
	rated := card.obj("providers")
	for _, n := range rated.names() {
		var cells []string
		for _, k := range skills {
			cells = append(cells, show(rated.obj(n).get(k)))
		}
		out = append(out, fmt.Sprintf("| %s | %s |", n, strings.Join(cells, " | ")))
	}
	return c.print(strings.Join(append(out, "", card.str("scale"), "Ratings reviewed: "+ratingsReviewed), "\n"))
}

// attention is what the conductor should confirm by looking at the code. Never questions for
// the user.
func attention(prof *Obj) []string {
	items := []string{}
	if a := prof.obj("architecture"); a.str("confidence") == "low" {
		items = append(items, fmt.Sprintf("architecture is a guess (%s): look at the layout and correct it with "+
			"`init --set architecture=<kind>` if needed", strings.Join(strs(a.get("why")), "; ")))
	}
	all := objs(prof.get("units"))
	if len(all) == 0 {
		items = append(items, "no application was recognised: find the entry points and add them with "+
			"`init --set units.<name>.path=<dir> --set units.<name>.layer=backend|frontend|fullstack "+
			"--set units.<name>.stack=<language or framework>`")
	}
	for _, x := range objs(prof.get("unclaimed")) {
		items = append(items, fmt.Sprintf("%d %s files (mostly in %s) belong to no unit: the scan missed an application. Find its "+
			"root and add it with `init --set units.<name>.path=<dir> --set units.<name>.layer=backend "+
			"--set units.<name>.stack=%s`", integer(x.get("files")), x.str("language"), x.str("mostly_in"), x.str("language")))
	}
	for _, u := range all {
		if !u.obj("commands").truthy("test") {
			items = append(items, fmt.Sprintf("%s has no test command: find it (README, CI, Makefile) and set "+
				"`units.%s.commands.test`", u.str("name"), u.str("name")))
		}
	}
	c := prof.obj("contracts")
	if found := strs(c.get("kinds")); len(found) > 0 && !c.truthy("check") && strings.Join(found, ",") != "typed" {
		items = append(items, fmt.Sprintf("contracts (%s) have no single check command: the contract gate will use "+
			"contract-guard with the default tools, unless CI has one (`contracts.check`)", strings.Join(found, ", ")))
	}
	if guides := strs(prof.get("guide")); len(guides) > 0 {
		items = append(items, fmt.Sprintf("read %s once: where it names other commands or rules, record them with `init --set`",
			strings.Join(guides, " / ")))
	}
	return items
}

func builderNames(prof *Obj) []string {
	out := []string{}
	for _, u := range objs(prof.get("units")) {
		out = append(out, strs(u.get("agents"))...)
	}
	return out
}

func initMarkdown(payload *Obj) string {
	state := "not saved"
	if payload.truthy("written") {
		state = "saved to .agentack.json"
	} else if payload.truthy("unchanged") {
		state = "unchanged"
	}
	out := []string{fmt.Sprintf("**Project profile** (%s)", state), payload.str("summary")}
	if changed := strs(payload.get("changes")); len(changed) > 0 {
		out = append(out, "- Changed since last scan: "+strings.Join(changed, "; "))
	}
	if names := strs(payload.get("builders")); len(names) > 0 {
		out = append(out, "- Builders for this project: "+strings.Join(names, ", "))
	} else {
		out = append(out, "- Builders: none (no application found)")
	}
	for _, item := range strs(payload.get("attention")) {
		out = append(out, "- To check: "+item)
	}
	return strings.Join(out, "\n")
}

func cmdInit(c *call) int {
	dry := c.on("dry-run")
	if sets := c.list("set"); len(sets) > 0 && !dry {
		if err := setOverride(c.project, sets); err != nil {
			return c.fail(err.Error(), 2)
		}
	}
	old := savedProfile(c.project)
	scanned := scan(c.project)
	prof, changed := scanned, false
	if !dry {
		changed = saveProfile(c.project, scanned)
		workDir(c.project) // makes sure .agentack/ is ignored by git
		if saved := effective(loadConfig(c.project)); saved != nil {
			prof = saved
		}
	}
	var written any
	if changed {
		written = projectFile(c.project)
	}
	payload := obj("written", written, "unchanged", !dry && !changed,
		"first_time", old == nil, "changes", changes(old, scanned),
		"builders", builderNames(prof), "attention", attention(prof), "profile", prof,
		"summary", describe(prof, false))
	if c.on("md") {
		return c.print(initMarkdown(payload))
	}
	return c.out(payload, 0)
}

func cmdProject(c *call) int {
	prof := effective(c.cfg)
	if prof == nil {
		return c.fail("this project has not been initialised", 4, "next", "run `init`")
	}
	moved := changes(savedProfile(c.project), scan(c.project))
	if !c.on("md") {
		return c.out(obj("profile", prof, "summary", describe(prof, false), "stale", moved, "builders", builderNames(prof)), 0)
	}
	out := describe(prof, false)
	if len(moved) > 0 {
		out += "\n- Changed since the scan: " + strings.Join(moved, "; ") + " (run `init` again)"
	}
	return c.print(out)
}

func cmdImage(c *call) int {
	if !c.configured() {
		return c.notSetUp()
	}
	description := c.text("prompt")
	if file := c.text("prompt-file"); file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return c.fail(fmt.Sprintf("cannot read the prompt file: %s", err), 2)
		}
		description = unixLines(string(data))
	}
	if strings.TrimSpace(description) == "" {
		return c.fail("give the image description with --prompt or --prompt-file", 2)
	}
	refreshLimits(c.cfg, false)
	made, err := image(c.project, c.cfg, description, resolve(c.text("out")), c.text("aspect"),
		time.Duration(c.int("timeout", 300))*time.Second)
	if err != nil {
		return c.fail(err.Error(), 3, "next", "use an SVG, an icon from the project's set or a placeholder, "+
			"and list the missing image in the closing report")
	}
	return c.out(made, 0)
}

func cmdCheckConductor(c *call) int {
	return c.out(checkConductor(c.text("in"), c.text("model"), c.cfg), 0)
}

func splitList(s string) []string {
	out := []string{}
	for _, item := range strings.Split(s, ",") {
		if item != "" {
			out = append(out, item)
		}
	}
	return out
}

func cmdDispatch(c *call) int {
	if !c.configured() {
		return c.notSetUp()
	}
	a := dispatchArgs{role: c.text("role"), brief: resolve(c.text("brief")), mode: c.text("mode"),
		host: or(c.text("in"), detectHost()), specialty: c.text("skill"), unit: c.text("unit"),
		avoid: splitList(c.text("avoid")), timeout: c.float("timeout")}
	if !isFile(a.brief) {
		return c.fail("brief not found: "+a.brief, 2)
	}
	if a.cwd, _ = os.Getwd(); c.text("cwd") != "" {
		a.cwd = resolve(c.text("cwd"))
	}
	skillDir, err := findSkillDir(a.host)
	if err != nil {
		return c.fail(err.Error(), 2)
	}
	started, err := dispatch(c.project, skillDir, a, c.cfg)
	switch err.(type) {
	case nil:
		return c.out(started, 0)
	case *unclear:
		return c.fail(err.Error(), 2, "role", a.role)
	}
	return c.fail(err.Error(), 3, "role", a.role)
}

func cmdResolve(c *call) int {
	if !c.configured() {
		return c.notSetUp()
	}
	refreshLimits(c.cfg, false)
	role, _ := canonical(c.text("role"))
	choice, err := pick(role, c.cfg, splitList(c.text("avoid")), nil, c.text("skill"))
	if err != nil {
		return c.fail(err.Error(), 3, "role", c.text("role"))
	}
	return c.out(choice, 0)
}

func cmdNewBrief(c *call) int {
	if role, _ := canonical(c.text("role")); !contains(roles, role) {
		return c.fail("unknown role: "+c.text("role"), 2, "roles", roles)
	}
	skillDir, err := findSkillDir(detectHost())
	if err != nil {
		return c.fail(err.Error(), 2)
	}
	return c.out(newBrief(c.project, skillDir, c.text("role"), c.cfg, c.text("style")), 0)
}

func cmdWait(c *call) int {
	done, err := wait(c.project, c.list("ids"), time.Duration(c.int("timeout", 540))*time.Second)
	if err != nil {
		return c.fail(err.Error(), 2)
	}
	return c.out(done, 0)
}

func cmdResult(c *call) int {
	answer, err := runResult(c.project, c.text("id"), c.on("full"), c.cfg)
	if err != nil {
		return c.fail(err.Error(), 2)
	}
	return c.print(answer)
}

func cmdRuns(c *call) int { return c.out(listRuns(c.project), 0) }

func cmdReport(c *call) int { return c.out(report(c.project), 0) }

func cmdLimits(c *call) int {
	if !c.configured() {
		return c.notSetUp()
	}
	if name := c.text("clear"); name != "" {
		clearLimit(name)
	}
	refreshLimits(c.cfg, c.on("refresh"))
	return c.out(obj("limit_fallback", c.cfg.get("limit_fallback"), "providers", limitsSummary(c.cfg)), 0)
}

func cmdDoctor(c *call) int {
	report := obj("version", buildinfo.Version(), "config", configPath(), "configured", c.configured(), "host", detectHost())
	found := []*Obj{}
	report.set("providers", found)
	if !c.on("ping") {
		report.set("note", "nothing was sent to the providers; run with --ping for a real test")
	}
	names := strs(c.cfg.get("order"))
	if len(names) == 0 {
		names = providerNames
	}
	for _, name := range names {
		prov := providers[name]
		if prov == nil {
			continue
		}
		info := prov.detect(c.cfg)
		entry := obj("name", name, "installed", info.get("installed"), "version", info.get("version"),
			"auth", info.get("auth"), "notes", info.get("notes"))
		if spec := firstModel(c.cfg, prov); c.on("ping") && info.truthy("installed") && spec != nil {
			answer := ping(prov, info.str("path"), spec, c.int("ping-timeout", 120))
			if entry.set("ping", answer); answer.truthy("ok") {
				entry.set("auth", "ok")
			}
		}
		found = append(found, entry)
	}
	report.set("providers", found)
	report.set("environment", environment(c.project))
	report.set("project", "not initialised (/agentack init)")
	if prof := effective(c.cfg); prof != nil {
		report.set("project", describe(prof, true))
	}
	if c.configured() {
		report.set("notes", rosterNotes(c.cfg))
		report.set("next_steps", nextSteps(c.cfg, c.project))
	}
	return c.out(report, 0)
}

// firstModel is the cheapest model a provider has in this roster (or by default), for a ping.
func firstModel(cfg *Obj, prov *provider) *Obj {
	saved := cfg.obj("providers").obj(prov.name).obj("tiers")
	for _, t := range tiers {
		spec := prov.tiers[t]
		if saved.size() > 0 {
			spec = saved.obj(t)
		}
		if spec.size() > 0 {
			return spec
		}
	}
	return nil
}

func cmdWorktree(c *call) int {
	switch c.text("action") {
	case "add":
		return c.out(worktreeAdd(c.project, c.text("name")), 0)
	case "apply":
		return c.out(worktreeApply(c.project, c.text("name"), c.on("remove")), 0)
	}
	return c.out(worktreeRemove(c.project, c.text("name")), 0)
}

func cmdExec(c *call) int {
	execute(c.text("run_dir"))
	return 0
}
