package agentack

import (
	"fmt"
	"sort"
	"strings"
)

// Roles are bound to tiers, tiers to models. This file decides who does what, right now.

var roles = []string{"decider", "architect", "backend-architect", "designer", "reviewer",
	"backend", "frontend", "qa", "scout", "contract-guard"}

var roleTier = map[string]string{
	"decider":   "S4",
	"architect": "S3", "backend-architect": "S3", "designer": "S3", "reviewer": "S3",
	"backend": "S2", "frontend": "S2", "qa": "S2",
	"scout": "S1", "contract-guard": "S1",
}

var roleSkill = map[string]string{
	"decider": "decide", "architect": "plan", "backend-architect": "plan", "designer": "visual",
	"reviewer": "review",
	"backend":  "backend", "frontend": "frontend", "qa": "test", "scout": "mechanical", "contract-guard": "mechanical",
}

var (
	readRoles   = []string{"reviewer", "decider", "scout"}       // default run mode is read-only
	gateRoles   = []string{"reviewer", "decider", "architect"}   // never downgraded, never on an "auto" model
	dropOK      = []string{"backend", "frontend", "qa", "scout"} // may run one tier down
	builders    = []string{"backend", "frontend"}
	specialists = []string{"designer"} // go to the provider rated best at their skill
	tierPurpose = map[string]string{"S4": "decision", "S3": "plan & review", "S2": "build", "S1": "mechanical"}
)

// noModel: nothing can run this role right now. The message says why.
type noModel struct{ msg string }

func (e *noModel) Error() string { return e.msg }

func noModelf(format string, args ...any) error { return &noModel{fmt.Sprintf(format, args...)} }

// canonical: `be-go` -> ("backend", "go"), `fe-angular` -> ("frontend", "angular"), `qa` ->
// ("qa", ""). Builders are one role per layer; the project decides which stack they speak.
func canonical(role string) (string, string) {
	for _, p := range [][2]string{{"be-", "backend"}, {"fe-", "frontend"}, {"fs-", "frontend"}} {
		if strings.HasPrefix(role, p[0]) && len(role) > len(p[0]) {
			return p[1], role[len(p[0]):]
		}
	}
	return role, ""
}

func defaultMode(role string) string {
	if contains(readRoles, role) {
		return "read"
	}
	return "write"
}

// defaultChain: builders follow the user's priority; the reviewer starts on a different
// provider when possible.
func defaultChain(role string, order []string) []string {
	if role == "reviewer" && len(order) > 1 {
		return append(append([]string{}, order[1:]...), order[0])
	}
	return order
}

// tierSpec is the model a provider has for a tier, or nil.
func tierSpec(cfg *Obj, provider, tier string) *Obj {
	spec := cfg.obj("providers").obj(provider).obj("tiers").obj(tier)
	if !spec.truthy("model") {
		return nil
	}
	return spec
}

// rating says how good this provider is at a kind of work (1–5; 3 when nobody has rated it).
func rating(cfg *Obj, provider, skill string) int {
	if custom := cfg.obj("ratings").get(provider + ":" + skill); truthy(custom) {
		return integer(custom)
	}
	if r, ok := providers[provider].ratings[skill]; ok {
		return r
	}
	return 3
}

// usableProviders are the selected providers that work and that the project allows, in the
// user's order.
func usableProviders(cfg *Obj) []string {
	provs := cfg.obj("providers")
	allowed := cfg.get("allowed_providers")
	var out []string
	for _, p := range strs(cfg.get("order")) {
		if providers[p] != nil && provs.has(p) && !provs.obj(p).truthy("disabled") &&
			(!truthy(allowed) || contains(strs(allowed), p)) {
			out = append(out, p)
		}
	}
	return out
}

// weakLast moves the providers that are weak at a kind of work to the back, keeping the order
// otherwise.
func weakLast(cfg *Obj, usable []string, skill string) []string {
	chain := append([]string{}, usable...)
	sort.SliceStable(chain, func(a, b int) bool {
		return rating(cfg, chain[a], skill) > weak && rating(cfg, chain[b], skill) <= weak
	})
	return chain
}

// roleProviders lists the providers for a role, best choice first.
//
// The user's priority order decides, with three corrections: a provider that is weak at this
// kind of work goes to the back (last resort); the reviewer starts on a different vendor than
// the builders; and an explicit specialty (`skill`, e.g. visual) is served by the best-rated.
func roleProviders(role string, cfg *Obj, skill string) []string {
	usable := usableProviders(cfg)
	order := strs(cfg.get("order"))
	if custom := strs(cfg.obj("roles").get(role)); len(custom) > 0 && skill == "" &&
		strings.Join(custom, ",") != strings.Join(defaultChain(role, order), ",") {
		var chain []string // an order the user set by hand
		for _, p := range custom {
			if contains(usable, p) {
				chain = append(chain, p)
			}
		}
		return chain
	}
	want := or(skill, roleSkill[role])
	if skill != "" || contains(specialists, role) {
		chain := append([]string{}, usable...)
		sort.SliceStable(chain, func(a, b int) bool { return rating(cfg, chain[a], want) > rating(cfg, chain[b], want) })
		return chain
	}
	chain := weakLast(cfg, usable, want)
	if role != "reviewer" || len(chain) < 2 {
		return chain
	}
	writer := providers[weakLast(cfg, usable, "backend")[0]].vendor
	var other, same []string
	for _, p := range chain {
		if providers[p].vendor != writer && rating(cfg, p, want) > weak {
			other = append(other, p)
		} else {
			same = append(same, p)
		}
	}
	return append(other, same...)
}

// candidates lists every (provider, tier, model) this role may run on, best first.
//
// Models the account does not have (never listed, pruned by `verify`, or refused at run time)
// are simply not candidates. When that empties the role's own tier on every provider, the
// nearest tier that does exist stands in, without asking anyone.
func candidates(role string, cfg, state *Obj, skill string) ([]*Obj, error) {
	tier, known := roleTier[role]
	if !known {
		return nil, noModelf("unknown role: %s", role)
	}
	provs := roleProviders(role, cfg, skill)
	want := or(skill, roleSkill[role])
	gone := missingModels(state)
	gate := contains(gateRoles, role)

	at := func(t string, allowAuto bool, flags ...any) []*Obj {
		var out []*Obj
		for _, p := range provs {
			spec := tierSpec(cfg, p, t)
			if spec == nil || gone[[2]string{p, spec.str("model")}] {
				continue
			}
			if isAuto(spec) && gate {
				if !allowAuto {
					continue
				}
				flags = append(flags, "auto_gate", true) // and for the providers after this one
			}
			fit := rating(cfg, p, want)
			c := obj("role", role, "tier", t, "provider", p, "vendor", providers[p].vendor,
				"model", spec.str("model"), "effort", spec.get("effort"),
				"style", providers[p].style(t, spec), "fit", fit)
			if fit <= weak {
				c.set("weak_fit", true)
			}
			out = append(out, c.with(flags...))
		}
		return out
	}

	idx := sort.SearchStrings(tiers, tier)
	out := at(tier, !gate)
	if len(out) == 0 {
		var nearest []string
		for i := idx - 1; i >= 0; i-- {
			nearest = append(nearest, tiers[i])
		}
		nearest = append(nearest, tiers[idx+1:]...)
		// gate roles prefer any named model, on any tier, over a router ("auto") model
		passes := []bool{true}
		if gate {
			passes = []bool{false, true}
		}
		for _, allowAuto := range passes {
			try := nearest
			if allowAuto && gate {
				try = append([]string{tier}, nearest...)
			}
			for _, t := range try {
				if t == tier {
					out = at(t, allowAuto)
				} else {
					out = at(t, allowAuto, "substituted", true, "wanted", tier)
				}
				if len(out) > 0 {
					break
				}
			}
			if len(out) > 0 {
				break
			}
		}
	}
	fb := cfg.obj("limit_fallback")
	if len(out) > 0 && fb.truthy("enabled") && fb.truthy("builders_may_drop_one_tier") && contains(dropOK, role) && idx > 0 {
		seen := map[string]bool{}
		for _, c := range out {
			seen[c.str("provider")+"\t"+c.str("model")+"\t"+c.str("effort")] = true
		}
		for _, c := range at(tiers[idx-1], true, "dropped", true, "wanted", tier) {
			if !seen[c.str("provider")+"\t"+c.str("model")+"\t"+c.str("effort")] {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

// pick chooses the model for one run. It honors limits only when limit_fallback is enabled.
// avoid names the providers that wrote the work; exclude the ones that already failed this run.
func pick(role string, cfg *Obj, avoid, exclude []string, skill string) (*Obj, error) {
	state := loadLimits()
	if skill != "" && !contains(skills, skill) {
		return nil, noModelf("unknown skill: %s (known: %s)", skill, strings.Join(skills, ", "))
	}
	cands, err := candidates(role, cfg, state, skill)
	if err != nil {
		return nil, err
	}
	if len(cands) == 0 {
		return nil, noModelf("no usable model for %s on the selected providers", role)
	}
	avoidVendors := map[string]bool{}
	for _, a := range avoid {
		if providers[a] != nil {
			avoidVendors[providers[a].vendor] = true
		}
	}
	// within the role's own tier and then within the dropped one: an independent vendor comes
	// first, unless it is weak at this work
	var ordered []*Obj
	for _, dropped := range []bool{false, true} {
		var indep, rest, weakFit []*Obj
		for _, c := range cands {
			switch {
			case c.truthy("dropped") != dropped:
			case c.truthy("weak_fit"):
				weakFit = append(weakFit, c)
			case !avoidVendors[c.str("vendor")]:
				indep = append(indep, c)
			default:
				rest = append(rest, c)
			}
		}
		ordered = append(append(append(ordered, indep...), rest...), weakFit...)
	}

	enabled := cfg.obj("limit_fallback").truthy("enabled")
	skipped := []*Obj{}
	for _, c := range ordered {
		name := c.str("provider")
		if contains(exclude, name) {
			skipped = append(skipped, obj("provider", name, "reason", "excluded after a failed attempt"))
			continue
		}
		if enabled {
			if ok, reason := availability(name, cfg, state); !ok {
				skipped = append(skipped, obj("provider", name, "model", c.str("model"), "reason", reason))
				continue
			}
		}
		choice := c.clone()
		choice.set("independent", nil)
		if len(avoidVendors) > 0 {
			choice.set("independent", !avoidVendors[c.str("vendor")])
			if avoidVendors[c.str("vendor")] {
				choice.set("independence_note", independenceNote(skipped, avoidVendors))
			}
		}
		choice.set("switched", len(skipped) > 0)
		choice.set("skipped", skipped)
		return choice, nil
	}
	var why []string
	for _, s := range skipped {
		why = append(why, s.str("provider")+": "+s.str("reason"))
	}
	if contains(gateRoles, role) {
		return nil, noModelf("no %s model available for %s (%s); gate roles are never downgraded",
			roleTier[role], role, strings.Join(why, "; "))
	}
	return nil, noModelf("no model available for %s (%s)", role, strings.Join(why, "; "))
}

func independenceNote(skipped []*Obj, avoidVendors map[string]bool) string {
	var others []string
	for _, s := range skipped {
		if !avoidVendors[providers[s.str("provider")].vendor] {
			others = append(others, fmt.Sprintf("%s (%s)", s.str("provider"), s.str("reason")))
		}
	}
	if len(others) == 0 {
		return "no other vendor is configured for this role"
	}
	return "another vendor is configured but unavailable: " + strings.Join(others, "; ")
}

// rosterTable is the roster as it stands, ignoring live usage limits: primary model plus
// fallbacks per role.
func rosterTable(cfg *Obj) []*Obj {
	state := loadLimits()
	rows := []*Obj{}
	for _, role := range roles {
		cands, _ := candidates(role, cfg, state, "")
		fmtd := []string{}
		for _, c := range cands {
			name := c.str("provider") + ":" + c.str("model")
			if effort := c.str("effort"); effort != "" {
				name += "@" + effort
			}
			fmtd = append(fmtd, name)
		}
		var first *Obj
		var primary any
		fallbacks := []string{}
		if len(cands) > 0 {
			first, primary, fallbacks = cands[0], fmtd[0], fmtd[1:]
		}
		var parts []string
		if first == nil {
			parts = append(parts, "no usable model on the selected providers")
		}
		if first.truthy("substituted") {
			parts = append(parts, fmt.Sprintf("no %s model on your accounts, runs on %s", first.str("wanted"), first.str("tier")))
		}
		if first.truthy("auto_gate") {
			parts = append(parts, "runs on an Auto model (you cannot tell which model that is)")
		}
		if first.truthy("weak_fit") {
			parts = append(parts, fmt.Sprintf("%s is weak at this kind of work (%d/5) and is used only because nothing "+
				"better is available", first.str("provider"), integer(first.get("fit"))))
		}
		rows = append(rows, obj("role", role, "tier", roleTier[role], "runs_on", first.get("tier"),
			"style", first.get("style"), "skill", roleSkill[role], "fit", first.get("fit"),
			"primary", primary, "fallbacks", fallbacks, "note", orNull(strings.Join(parts, "; ")),
			"substituted", first.truthy("substituted")))
	}
	return rows
}

// rosterNotes are things the user should know about the roster. Informational: nothing here
// needs an answer.
func rosterNotes(cfg *Obj) []string {
	out := []string{}
	for _, r := range rosterTable(cfg) {
		if note := r.str("note"); note != "" {
			out = append(out, fmt.Sprintf("%s: %s.", r.str("role"), note))
		}
	}
	order := strs(cfg.get("order"))
	for _, name := range order {
		entry := cfg.obj("providers").obj(name)
		if entry.truthy("disabled") {
			out = append(out, fmt.Sprintf("%s is set aside until it passes `verify` again: %s", name, show(entry.get("disabled"))))
			continue
		}
		unavailable := entry.obj("unavailable")
		tierNames := append([]string{}, unavailable.names()...)
		sort.Strings(tierNames)
		for _, tier := range tierNames {
			out = append(out, fmt.Sprintf("%s: %s (%s) is not available on this account; other providers cover %s.",
				name, show(unavailable.get(tier)), tier, tier))
		}
	}
	var refused []string
	for pair := range missingModels(loadLimits()) {
		if contains(order, pair[0]) {
			refused = append(refused, fmt.Sprintf("%s refused model %s at run time; it is skipped.", pair[0], pair[1]))
		}
	}
	sort.Strings(refused)
	return append(out, refused...)
}

// checkConductor: is the conductor session on a plan-and-review class (S3+) model of its host?
func checkConductor(host, model string, cfg *Obj) *Obj {
	prov := providers[host]
	words := append([]string{}, prov.conductorKeywords...)
	recommended := []string{}
	for _, tier := range []string{"S3", "S4"} {
		spec := tierSpec(cfg, host, tier)
		if spec == nil {
			spec = prov.tiers[tier]
		}
		if spec != nil {
			recommended = append(recommended, spec.str("model"))
			words = append(words, strings.ToLower(spec.str("model")))
		}
	}
	// "Gemini 3.1 Pro" -> gemini-3.1-pro
	low := strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(model), "_", " ")), "-")
	ok := containsAny(low, words)
	var message any
	if !ok {
		message = fmt.Sprintf("The conductor holds the whole workflow in context, so it should run on a plan-and-review "+
			"class model (%s). This session is on '%s'.", or(strings.Join(recommended, " or "), prov.conductorHint), model)
	}
	return obj("ok", ok, "host", host, "model", model, "recommended", recommended, "message", message)
}
