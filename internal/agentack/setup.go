package agentack

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The roster on this machine: choosing providers and models (setup), testing them (verify),
// and the optional Claude Code status line hook that measures usage.

// restoreDropped resolves again every tier of a saved provider entry that has no model, and
// returns those tiers.
//
// A tier loses its model when the listing lacks it or a ping is refused. `setup` keeps a saved
// entry and `verify` only tests tiers that have a model, so without this a tier dropped once
// (by an older version, a bad day at the provider, or before the account got the model) would
// stay empty for good. A restored tier is only a candidate: `verify` tests it like any other.
func restoreDropped(prov *provider, entry *Obj, binary string) []string {
	saved := entry.child("tiers")
	var empty, restored []string
	for _, t := range tiers {
		if !saved.truthy(t) {
			empty = append(empty, t)
		}
	}
	if len(empty) == 0 {
		return nil
	}
	fresh, _ := prov.resolveTiers(binary)
	for _, t := range empty {
		if fresh.truthy(t) {
			saved.set(t, fresh.get(t))
			entry.obj("unavailable").del(t)
			restored = append(restored, t)
		}
	}
	return restored
}

// keepProvider carries a saved provider entry into the new roster, resolving again what an
// older version left unconfirmed or empty.
func keepProvider(prov *provider, entry *Obj, binary string) {
	var stale []string
	for _, t := range entry.obj("tiers").names() {
		if entry.obj("tiers").obj(t).truthy("unverified") {
			stale = append(stale, t)
		}
	}
	if len(stale) > 0 { // defaults an older version could not confirm: resolve them again
		fresh, unavailable := prov.resolveTiers(binary)
		for _, t := range stale {
			entry.obj("tiers").set(t, fresh.get(t))
			if unavailable.has(t) {
				entry.child("unavailable").set(t, unavailable.get(t))
			}
		}
	}
	restoreDropped(prov, entry, binary)
}

// selectProviders rebuilds the roster for a new list of providers, keeping what was saved for
// the ones that stay (unless reset).
func selectProviders(cfg *Obj, order []string, reset bool) {
	old := cfg.obj("providers")
	chosen := obj()
	cfg.set("providers", chosen)
	for _, name := range order {
		prov := providers[name]
		if entry := old.obj(name); entry != nil && !reset {
			chosen.set(name, entry)
			keepProvider(prov, entry, prov.find(cfg))
			continue
		}
		found, unavailable := prov.resolveTiers(prov.find(cfg))
		var extra any = []any{}
		if old.obj(name).has("extra_args") {
			extra = old.obj(name).get("extra_args")
		}
		chosen.set(name, obj("bin", old.obj(name).get("bin"), "tiers", found, "unavailable", unavailable, "extra_args", extra))
	}
	clearMissing(order)
	cfg.set("verified_at", nil)
	if strings.Join(order, ",") != strings.Join(strs(cfg.get("order")), ",") || reset {
		cfg.set("roles", obj()) // chains follow the order and the ratings unless set by hand
	}
	cfg.set("order", order)
}

// assignment splits `left=value` and `a:b` out of `a:b=value`; ok is false when a part is
// missing.
func assignment(item string) (a, b, value string, ok bool) {
	left, value, hasValue := strings.Cut(item, "=")
	a, b, hasPair := strings.Cut(left, ":")
	return a, b, value, hasValue && hasPair
}

// setModels applies `provider:TIER=model[@effort]`; it returns the item it could not read.
func setModels(cfg *Obj, items []string) string {
	for _, item := range items {
		name, tier, model, ok := assignment(item)
		tier = strings.ToUpper(tier)
		entry := cfg.obj("providers").obj(name)
		model, effort, _ := strings.Cut(model, "@")
		if !ok || entry == nil || !contains(tiers, tier) || model == "" {
			return item
		}
		spec := obj("model", model)
		if effort != "" {
			spec.set("effort", effort)
		}
		entry.child("tiers").set(tier, spec)
		entry.obj("unavailable").del(tier)
	}
	return ""
}

// setStyles applies `provider:TIER=style` to tiers that have a model.
func setStyles(cfg *Obj, items []string) string {
	for _, item := range items {
		name, tier, style, ok := assignment(item)
		spec := cfg.obj("providers").obj(name).obj("tiers").obj(strings.ToUpper(tier))
		if _, known := styleGuide[style]; !ok || !known || spec == nil {
			return item
		}
		spec.set("style", style)
	}
	return ""
}

// setRatings applies `provider:skill=1..5`.
func setRatings(cfg *Obj, items []string) string {
	for _, item := range items {
		name, skill, score, ok := assignment(item)
		n, err := strconv.Atoi(strings.TrimSpace(score))
		if !ok || err != nil || providers[name] == nil || !contains(skills, skill) || n < 1 || n > 5 {
			return item
		}
		cfg.child("ratings").set(name+":"+skill, n)
	}
	return ""
}

// setRoles applies `role=provider[,provider]`.
func setRoles(cfg *Obj, items []string) string {
	for _, item := range items {
		role, list, ok := strings.Cut(item, "=")
		role, _ = canonical(role)
		chain := splitList(list)
		for _, p := range chain {
			ok = ok && cfg.obj("providers").has(p)
		}
		if !ok || !contains(roles, role) || len(chain) == 0 {
			return item
		}
		cfg.child("roles").set(role, chain)
	}
	return ""
}

func cmdSetup(c *call) int {
	cfg := userConfig() // user level only
	if list := c.text("providers"); list != "" {
		var order, unknown, missing []string
		for _, p := range strings.Split(list, ",") {
			if p = strings.TrimSpace(p); p == "" {
				continue
			}
			order = append(order, p)
			if providers[p] == nil {
				unknown = append(unknown, p)
			} else if providers[p].find(cfg) == "" {
				missing = append(missing, p)
			}
		}
		if len(unknown) > 0 {
			return c.fail("unknown provider(s): "+strings.Join(unknown, ", "), 2, "known", providerNames)
		}
		if len(missing) > 0 && !c.on("force") {
			return c.fail(fmt.Sprintf("not installed: %s (use --force to configure anyway)", strings.Join(missing, ", ")), 2)
		}
		selectProviders(cfg, order, c.on("reset"))
	}
	if !cfg.truthy("order") {
		return c.fail("no providers selected: pass --providers", 2)
	}
	if bad := setModels(cfg, c.list("model")); bad != "" {
		return c.fail(fmt.Sprintf("bad --model %s; expected provider:S3=model[@effort]", quoted(bad)), 2)
	}
	if bad := setStyles(cfg, c.list("style")); bad != "" {
		return c.fail(fmt.Sprintf("bad --style %s; expected provider:S2=goal|structured|explicit|rules|peer "+
			"for a tier that has a model", quoted(bad)), 2)
	}
	if bad := setRatings(cfg, c.list("rate")); bad != "" {
		return c.fail(fmt.Sprintf("bad --rate %s; expected provider:skill=1..5", quoted(bad)), 2, "skills", skills)
	}
	if bad := setRoles(cfg, c.list("role")); bad != "" {
		return c.fail(fmt.Sprintf("bad --role %s; expected role=provider[,provider]", quoted(bad)), 2, "roles", roles)
	}

	fb := cfg.obj("limit_fallback").clone()
	if v := c.text("fallback"); v != "" {
		fb.set("enabled", v == "on")
	}
	if _, given := c.values["threshold"]; given {
		fb.set("switch_at_percent", max(1, min(100, c.int("threshold", 0))))
	}
	if v := c.text("drop-tier"); v != "" {
		fb.set("builders_may_drop_one_tier", v == "on")
	}
	cfg.set("limit_fallback", fb)
	if v := c.text("second-opinion"); v != "" {
		cfg.set("second_opinion", v == "on")
	}
	if v := c.text("native"); v != "" {
		cfg.set("native_subagents", v == "on")
	}
	path := saveConfig(cfg)
	if c.on("brief") {
		return c.out(obj("saved", path, "order", cfg.get("order"), "limit_fallback", fb.get("enabled"),
			"next", "run `verify`: it tests every model and returns the roster"), 0)
	}
	return c.out(obj("saved", path).plus(rosterPayload(cfg)), 0)
}

var signInRx = regexp.MustCompile(`(?i)log ?in|sign ?in|auth|credential|api[ _-]?key|unauthori`)

// ping sends a one-word prompt exactly the way a worker would be started.
func ping(prov *provider, binary string, spec *Obj, timeoutSeconds int) *Obj {
	model := spec.str("model")
	res := obj("ok", false, "model", model)
	tmp, err := os.MkdirTemp("", "agentack-ping-")
	check(err)
	defer os.RemoveAll(tmp)
	last := filepath.Join(tmp, "last.txt")
	argv, stdin := prov.command(binary, spec, "read", "Reply with exactly: OK", tmp, last)
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = tmp
	r := runCmd(cmd, stdin, time.Duration(timeoutSeconds)*time.Second)
	if r.failed != "" {
		return res.set("error", head(r.failed, 300))
	}
	text, bad := prov.answer(r.stdout, last)
	text = strings.TrimSpace(text)
	ok := r.code == 0 && !bad && text != ""
	res.set("ok", ok).set("answer", head(text, 80))
	if ok {
		return res
	}
	var evidence []string
	if said := tail(strings.TrimSpace(r.stderr), 3000); said != "" {
		evidence = append(evidence, said)
	}
	if bad && text != "" {
		evidence = append(evidence, head(text, 1500))
	}
	if said := tail(strings.TrimSpace(r.stdout), 3000); text == "" && said != "" {
		evidence = append(evidence, said)
	}
	all := strings.Join(evidence, "\n")
	if refusal := modelRefusal(all, model); refusal != "" {
		return res.set("model_unavailable", true).set("error", refusal)
	}
	res.set("error", tail(all, 400))
	if signInRx.MatchString(res.str("error")) {
		res.set("hint", "looks like a sign-in problem: "+prov.notes)
	}
	return res
}

// verifier tests one provider's models and keeps count of what it found.
type verifier struct {
	prov    *provider
	entry   *Obj
	binary  string
	listed  []string
	timeout int
	seen    map[string]*Obj // model -> the answer to its ping
	results []*Obj
	removed []string
}

// test pings a model once and remembers the answer.
func (v *verifier) test(spec *Obj) *Obj {
	model := spec.str("model")
	if v.seen[model] == nil {
		v.record(model, ping(v.prov, v.binary, spec, v.timeout))
	}
	return v.seen[model]
}

func (v *verifier) record(model string, res *Obj) {
	v.seen[model] = res
	v.results = append(v.results, obj("provider", v.prov.name).plus(res))
}

// standIn is the next best model for a tier whose own model the account lacks, or "".
func (v *verifier) standIn(tier, refused string) string {
	bad := []string{refused}
	for model, res := range v.seen {
		if res.truthy("model_unavailable") {
			bad = append(bad, model)
		}
	}
	if next := v.prov.pickModel(tier, v.listed, bad); next != "" {
		return next
	}
	if known := v.prov.standIns[tier]; !contains(bad, known) {
		return known // no listing to choose from: the known stand-in
	}
	return ""
}

// tier tests one tier's model, moving to the next best while the account lacks it. It reports
// false when the provider itself does not work, so the remaining tiers need no test.
func (v *verifier) tier(tier string) bool {
	saved := v.entry.obj("tiers")
	spec := saved.obj(tier)
	if spec.size() == 0 {
		return true
	}
	if model := spec.str("model"); len(v.listed) > 0 && !contains(v.listed, model) && model != "auto" {
		v.record(model, obj("ok", false, "model", model, "model_unavailable", true, "error", "not in the provider's model list"))
	}
	res := v.test(spec)
	for res.truthy("model_unavailable") {
		refused := spec.str("model")
		v.removed = append(v.removed, fmt.Sprintf("%s:%s (%s)", v.prov.name, refused, tier))
		next := v.standIn(tier, refused)
		if next == "" {
			v.entry.child("unavailable").set(tier, refused)
			saved.set(tier, nil)
			return true
		}
		spec = v.prov.adjusted(tier, spec.with("model", next)) // the next best model this provider lists
		if effort := spec.str("effort"); effort != "" && strings.HasSuffix(strings.ToLower(next), "-"+effort) {
			spec.del("effort")
		}
		saved.set(tier, spec)
		res = v.test(spec)
	}
	if res.truthy("ok") {
		return true
	}
	// sign-in or CLI problem: more pings would fail the same way. Set the provider aside so no
	// work is routed to it until a later verify passes.
	v.entry.set("disabled", head(oneLine(or(res.str("error"), "the test prompt got no answer")), 200))
	v.entry.set("disabled_kind", "unknown")
	if res.truthy("hint") || v.prov.signedIn(v.binary) == "not signed in" {
		v.entry.set("disabled_kind", "sign-in")
	}
	return false
}

// cmdVerify pings every distinct model of the selected providers and drops the ones the
// account lacks.
func cmdVerify(c *call) int {
	cfg := userConfig()
	order := strs(cfg.get("order"))
	if len(order) == 0 {
		return c.fail("Agentack is not set up yet", 3)
	}
	clearMissing(order)
	results, removed, restored := []*Obj{}, []string{}, []string{}
	for _, name := range order {
		prov, entry := providers[name], cfg.obj("providers").obj(name)
		if prov == nil || entry == nil {
			continue
		}
		entry.del("disabled")
		entry.del("disabled_kind")
		binary := prov.find(cfg)
		if binary == "" {
			results = append(results, obj("provider", name, "ok", false, "error", "not installed"))
			entry.set("disabled", "not installed").set("disabled_kind", "not installed")
			continue
		}
		back := restoreDropped(prov, entry, binary) // dropped earlier: test them again
		v := &verifier{prov: prov, entry: entry, binary: binary, listed: prov.trustedModels(binary),
			timeout: c.int("ping-timeout", 120), seen: map[string]*Obj{}}
		for i := len(tiers) - 1; i >= 0; i-- { // S4 first
			if !v.tier(tiers[i]) {
				break
			}
		}
		results, removed = append(results, v.results...), append(removed, v.removed...)
		for _, t := range back {
			if spec := entry.obj("tiers").obj(t); spec != nil && !entry.truthy("disabled") {
				restored = append(restored, fmt.Sprintf("%s:%s (%s)", name, spec.str("model"), t))
			}
		}
	}
	cfg.set("verified_at", localStamp())
	saveConfig(cfg)
	return c.out(obj("checked", results, "removed", removed, "restored", restored).plus(rosterPayload(cfg)).
		with("next_steps", nextSteps(loadConfig(""), c.project)), 0)
}

// -- the status line hook ------------------------------------------------------------------

// The hook is recognised by how its command ends. The second form is the Python helper this
// program replaces: it is taken for ours when installing or removing, but it no longer runs.
const (
	hookTail    = "agentack statusline"
	oldHookTail = "agentack.py statusline"
)

func isHook(command string) bool {
	return strings.Contains(command, hookTail) || strings.Contains(command, oldHookTail)
}

func claudeSettings() string {
	return filepath.Join(envOr("CLAUDE_CONFIG_DIR", filepath.Join(homeDir(), ".claude")), "settings.json")
}

// hookInstalled reports whether Claude Code's status line feeds its usage to this program.
func hookInstalled() bool {
	return strings.Contains(readJSON(claudeSettings()).obj("statusLine").str("command"), hookTail)
}

// hookCommand is the status line command for this program: its full path, with forward
// slashes so every shell reads it the same way, quoted only when the path needs it.
func hookCommand() string {
	exe := filepath.ToSlash(selfCommand()[0])
	if strings.ContainsAny(exe, " \t'()&;$") {
		exe = `"` + exe + `"`
	}
	return exe + " " + hookTail
}

// cmdHook is opt-in: it lets Claude Code's status line feed its rate-limit numbers to agentack.
func cmdHook(c *call) int {
	path := claudeSettings()
	settings := readJSON(path)
	if settings == nil {
		if exists(path) {
			return c.fail(fmt.Sprintf("%s is not plain JSON, so it was left as it is; add or remove the statusLine entry by hand", path), 2)
		}
		settings = obj()
	}
	command := func(line string) *Obj { return obj("type", "command", "command", line) }
	current := settings.obj("statusLine").str("command")
	cfg := userConfig()
	if c.text("action") == "install" {
		if current != "" && !isHook(current) {
			cfg.set("statusline_passthrough", current) // keep the user's own status line working
		}
		settings.set("statusLine", command(hookCommand()))
	} else {
		if own := cfg.str("statusline_passthrough"); isHook(current) && own != "" {
			settings.set("statusLine", command(own))
		} else if isHook(current) {
			settings.del("statusLine")
		}
		cfg.set("statusline_passthrough", nil)
	}
	writeJSON(path, settings)
	saveConfig(cfg)
	return c.out(obj("ok", true, "settings", path, "statusLine", settings.get("statusLine")), 0)
}

// quietly runs a step whose failure must not show: the status line has to print something
// whatever happens.
func quietly(step func()) {
	defer func() {
		if r := recover(); r != nil {
			if _, ours := r.(failure); !ours {
				panic(r)
			}
		}
	}()
	step()
}

// cmdStatusline is what Claude Code runs for its status line: it records the usage figures
// from the JSON on stdin, then prints the user's own status line, or a short one.
func cmdStatusline(c *call) int {
	data, _ := io.ReadAll(c.stdin)
	raw := string(data)
	payload := parseObject(raw)
	windows := obj()
	quietly(func() { windows = fromStatusline(payload) })
	if own := c.cfg.str("statusline_passthrough"); own != "" {
		if r := runCmd(shell(own), &raw, 5*time.Second); r.failed == "" {
			fmt.Fprint(c.stdout, r.stdout)
			return 0
		}
	}
	var parts []string
	if model := payload.obj("model").str("display_name"); model != "" {
		parts = append(parts, model)
	}
	var usage []string
	for _, name := range windows.names() {
		used, _ := number(windows.obj(name).get("used"))
		usage = append(usage, fmt.Sprintf("%s %d%%", name, percent(used)))
	}
	if len(usage) > 0 {
		parts = append(parts, strings.Join(usage, " · "))
	}
	return c.print(strings.Join(parts, " · "))
}
