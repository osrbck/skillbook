package deepsearch

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	modelKey = regexp.MustCompile(`^([a-z]+):(fast|deep|top)$`)
	digits   = regexp.MustCompile(`^[0-9]+$`)
)

// -- who is there, and who does what: detect, roster, setup, verify, init ----------------------

func cmdDetect(cfg *config) (*dict, error) {
	rows := []*dict{}
	for _, p := range providers {
		binary := findCLI(p.name, cfg)
		info := obj("name", p.name, "label", p.label, "installed", binary != "", "path", orNil(binary), "sign_in", p.signIn)
		if binary != "" {
			_, text := quick([]string{binary, "--version"}, 10*time.Second)
			lines := splitLines(strings.TrimSpace(ansi.ReplaceAllString(text, "")))
			info.set("version", nil)
			if len(lines) > 0 {
				info.set("version", lines[0])
			}
			specs, unavailable := resolveModels(p.name, binary)
			info.set("tiers", specs).set("unavailable", unavailable)
		}
		rows = append(rows, info)
	}
	return obj("version", buildinfo.Version(), "config", configPath(), "configured", cfg.configured, "providers", rows), nil
}

// rosterPayload is the roster as it stands: the providers and their models, the team of each
// degree, and what the user should know about it.
func rosterPayload(cfg *config) *dict {
	provs, notes := []*dict{}, []string{}
	if !cfg.configured {
		notes = append(notes, "No setup was saved: this is the default roster for the CLIs found on this machine.")
	}
	if len(cfg.order()) == 0 {
		notes = append(notes, "No provider CLI was found. Research still runs: the calling agent plays every role itself, "+
			"one after another, which is slower and less independent.")
	}
	for _, name := range cfg.order() {
		p := providerOf(name)
		if p == nil {
			continue
		}
		entry := cfg.providers().sub(name)
		specs := obj()
		for _, t := range tiers {
			specs.set(t, entry.sub("tiers").get(t))
		}
		unavailable := entry.sub("unavailable")
		if unavailable == nil {
			unavailable = obj()
		}
		installed := findCLI(name, cfg) != ""
		provs = append(provs, obj("name", name, "label", p.label, "installed", installed, "web", entry.get("web"),
			"tiers", specs, "unavailable", unavailable))
		if !installed {
			notes = append(notes, p.label+" is in the roster but its CLI is not on PATH.")
		}
		if entry.get("web") == false {
			notes = append(notes, p.label+" could not search the web when it was verified; it is used last.")
		}
		gone := append([]string{}, unavailable.names()...)
		sort.Strings(gone)
		for _, tier := range gone {
			notes = append(notes, fmt.Sprintf("%s: %v (%s) is not available on this account; other providers cover it.", p.label, unavailable.get(tier), tier))
		}
	}
	if len(cfg.ignored) > 0 {
		notes = append(notes, fmt.Sprintf("Ignored keys in .deepsearch.json: %s (a project file may set only: %s).",
			strings.Join(cfg.ignored, ", "), strings.Join(projectKeys, ", ")))
	}
	teams := obj()
	for _, degree := range degrees {
		agents := team(cfg, degree, 0)
		described := []*dict{}
		for _, a := range agents {
			described = append(described, describe(a))
		}
		teams.set(degree, cfg.sub("degrees").sub(degree).copy().set("agents", len(agents)).set("team", described))
	}
	language := cfg.project.get("language")
	if !truthy(language) {
		language = cfg.get("language")
	}
	return obj("providers", provs, "degrees", teams, "timeouts", cfg.get("timeouts"), "output", outputBase(cfg),
		"language", language, "project", cfg.project, "notes", notes)
}

// rosterTable is the roster for people: two Markdown tables and the notes.
func rosterTable(p *dict) string {
	lines := []string{"**Models**", "", "| Provider | fast | deep | top | web |", "|---|---|---|---|---|"}
	spec := func(s *dict) string {
		if s == nil {
			return "–"
		}
		return modelAt(s)
	}
	for _, pr := range dicts(p.get("providers")) {
		web := "not checked"
		if searches, checked := pr.get("web").(bool); checked {
			web = map[bool]string{true: "yes", false: "no"}[searches]
		}
		t := pr.sub("tiers")
		lines = append(lines, fmt.Sprintf("| %s | %s | %s | %s | %s |", pr.str("label"), spec(t.sub("fast")), spec(t.sub("deep")), spec(t.sub("top")), web))
	}
	lines = append(lines, "", "**Teams**", "", "| Degree | Agents | Researchers | Reviewers | Writer | Cycles |", "|---|---|---|---|---|---|")
	for _, degree := range degrees {
		d := p.sub("degrees").sub(degree)
		// who sits on the seats of a kind: the count, and the distinct models
		on := func(none string, kinds ...string) (int, string) {
			count, seen, models := 0, map[string]bool{}, []string{}
			for _, t := range dicts(d.get("team")) {
				if !hasPrefix(t.str("agent"), kinds...) {
					continue
				}
				count++
				name := "you"
				if t.str("provider") != "" {
					name = t.str("provider") + ":" + t.str("model")
				}
				if !seen[name] {
					seen[name] = true
					models = append(models, name)
				}
			}
			if count == 0 {
				return 0, none
			}
			sort.Strings(models)
			return count, strings.Join(models, ", ")
		}
		researchers, researchOn := on("–", "researcher")
		reviewers, reviewOn := on("–", "reviewer", "panel")
		_, writeOn := on("you", "writer")
		panel := ""
		if n := d.num("panel", 0); n > 0 {
			panel = fmt.Sprintf(" (%d of them a second panel)", n)
		}
		lines = append(lines, fmt.Sprintf("| %s | %d | %d × %s | %d × %s%s | %s | %d |", degree, d.num("agents", 0),
			researchers, researchOn, reviewers, reviewOn, panel, writeOn, d.num("cycles", 0)))
	}
	if notes := strs(p.get("notes")); len(notes) > 0 {
		lines = append(lines, "", bullets(notes))
	}
	lines = append(lines, "", "To change who does what, ask in plain words, for example \"/deepsearch let Codex review\" or "+
		"\"/deepsearch use five researchers at hard\".")
	return strings.Join(lines, "\n")
}

func cmdRoster(cfg *config) (*dict, error) { return rosterPayload(cfg), nil }

// pairs splits key=value arguments.
func pairs(values []string, what string) ([][2]string, error) {
	var found [][2]string
	for _, item := range values {
		k, v, ok := strings.Cut(item, "=")
		if !ok {
			return nil, stop("bad-argument", fmt.Sprintf("%s wants key=value, got: %s", what, item))
		}
		found = append(found, [2]string{strings.TrimSpace(k), strings.TrimSpace(v)})
	}
	return found, nil
}

func commaList(value string) []string {
	items := []string{}
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// within reads a whole number between low and high.
func within(value string, low, high int) (int, bool) {
	n, err := strconv.Atoi(value)
	return n, err == nil && digits.MatchString(value) && low <= n && n <= high
}

type setupArgs struct {
	providers, output, language, links string
	model, role, degree, timeout       []string
	reset                              bool
}

func cmdSetup(a setupArgs, cfg *config) (*dict, error) {
	names := cfg.order()
	if a.providers != "" {
		names = commaList(a.providers)
	}
	var bad []string
	for _, n := range names {
		if providerOf(n) == nil {
			bad = append(bad, n)
		}
	}
	if len(bad) > 0 {
		return nil, stop("unknown-provider", fmt.Sprintf("Unknown provider: %s (known: %s)", strings.Join(bad, ", "), strings.Join(providerNames(), ", ")))
	}
	if len(names) == 0 {
		return nil, stop("no-provider", "No provider CLI was found on PATH. Install one of: claude, codex, agy, kiro-cli. "+
			"Without one, the calling agent plays every role itself.")
	}
	chosen := obj()
	for _, name := range names {
		old := cfg.providers().sub(name)
		if old.is("tiers") && !a.reset {
			chosen.set(name, old)
			continue
		}
		specs, unavailable := resolveModels(name, findCLI(name, cfg))
		entry := obj()
		if old.is("bin") {
			entry.set("bin", old.get("bin"))
		}
		chosen.set(name, entry.set("tiers", specs).set("unavailable", unavailable))
	}
	if err := setModels(a.model, chosen); err != nil {
		return nil, err
	}
	chains, err := setRoles(a.role, cfg, chosen)
	if err != nil {
		return nil, err
	}
	sizes, err := setDegrees(a.degree, cfg)
	if err != nil {
		return nil, err
	}
	timeouts := cfg.sub("timeouts").copy()
	given, err := pairs(a.timeout, "--timeout")
	if err != nil {
		return nil, err
	}
	for _, kv := range given {
		minutes, ok := within(kv[1], 1, 240)
		if !contains(tiers, kv[0]) || !ok {
			return nil, stop("bad-argument", fmt.Sprintf("--timeout wants <fast|deep|top>=<minutes 1–240>; got: %s=%s", kv[0], kv[1]))
		}
		timeouts.set(kv[0], minutes)
	}
	cfg.set("order", names).set("providers", chosen).set("roles", chains).set("degrees", sizes).set("timeouts", timeouts)
	if a.output != "" {
		cfg.set("output", a.output)
	}
	if a.language != "" {
		cfg.set("language", a.language)
		if a.language == "auto" {
			cfg.set("language", nil)
		}
	}
	if a.links != "" {
		cfg.set("link_check", a.links == "on")
	}
	path := saveConfig(cfg)
	cfg.configured = true
	return obj("ok", true, "saved", path).update(rosterPayload(cfg)).
		set("next", "Run `verify` once: it pings each model and checks that web search works."), nil
}

// setModels applies --model <provider>:<tier>=<model>[@effort] to the chosen providers.
func setModels(values []string, chosen *dict) error {
	given, err := pairs(values, "--model")
	if err != nil {
		return err
	}
	for _, kv := range given {
		m := modelKey.FindStringSubmatch(kv[0])
		if m == nil || !chosen.has(m[1]) {
			return stop("bad-argument", "--model wants <provider>:<fast|deep|top>=<model>[@effort], with a selected provider; got: "+kv[0])
		}
		slug, effort, _ := strings.Cut(kv[1], "@")
		if effort != "" && !contains(efforts, effort) {
			return stop("bad-argument", fmt.Sprintf("Unknown effort: %s (known: %s)", effort, strings.Join(efforts, ", ")))
		}
		entry := chosen.sub(m[1])
		if entry.sub("tiers") == nil {
			entry.set("tiers", obj())
		}
		var spec *dict
		if slug != "" && slug != "none" {
			if spec = obj("model", slug); effort != "" {
				spec.set("effort", effort)
			}
		}
		entry.sub("tiers").set(m[2], spec)
		entry.sub("unavailable").del(m[2])
	}
	return nil
}

// setRoles applies --role <role>=<provider,…> and drops providers that are no longer chosen.
func setRoles(values []string, cfg *config, chosen *dict) (*dict, error) {
	chains := obj()
	if cfg.configured {
		chains = cfg.sub("roles").copy()
	}
	given, err := pairs(values, "--role")
	if err != nil {
		return nil, err
	}
	for _, kv := range given {
		chain := commaList(kv[1])
		known := contains(roles, kv[0])
		for _, p := range chain {
			known = known && chosen.has(p)
		}
		if !known {
			return nil, stop("bad-argument", fmt.Sprintf("--role wants <researcher|reviewer|writer>=<provider,…> with selected providers; got: %s=%s", kv[0], kv[1]))
		}
		chains.set(kv[0], chain)
	}
	kept := obj()
	for _, role := range chains.names() {
		chain := []string{}
		for _, p := range strs(chains.get(role)) {
			if chosen.has(p) {
				chain = append(chain, p)
			}
		}
		if len(strs(chains.get(role))) > 0 {
			kept.set(role, chain)
		}
	}
	return kept, nil
}

// setDegrees applies --degree <degree>:<key>=<value>,… to a copy of the team sizes.
func setDegrees(values []string, cfg *config) (*dict, error) {
	sizes := clone(cfg.sub("degrees")).(*dict)
	for _, item := range values {
		name, rest, _ := strings.Cut(item, ":")
		if !contains(degrees, name) || rest == "" {
			return nil, stop("bad-argument", "--degree wants <low|medium|hard>:<key>=<value>,…; got: "+item)
		}
		given, err := pairs(strings.Split(rest, ","), "--degree")
		if err != nil {
			return nil, err
		}
		for _, kv := range given {
			key, value := kv[0], kv[1]
			n, fits := within(value, limits[key][0], limits[key][1])
			switch _, bounded := limits[key]; {
			case key == "tier" && contains(tiers, value), key == "writer" && (value == "none" || contains(tiers, value)):
				sizes.sub(name).set(key, value)
			case bounded && fits:
				sizes.sub(name).set(key, n)
			default:
				ranges := []string{}
				for _, k := range limitNames {
					ranges = append(ranges, fmt.Sprintf("%s: %d–%d", k, limits[k][0], limits[k][1]))
				}
				return nil, stop("bad-argument", fmt.Sprintf("--degree %s: %s=%s is not valid (tier: %s; %s)", name, key, value,
					strings.Join(tiers, "|"), strings.Join(ranges, "; ")))
			}
		}
	}
	return sizes, nil
}

type verifyArgs struct {
	noWeb   bool
	timeout int
}

const webQuestion = "Use your web search tool to find the newest stable release of Python. Reply with " +
	"one line: WEB-OK <version>. If you have no working web search tool, reply exactly NO-WEB."

func cmdVerify(a verifyArgs, cfg *config) (*dict, error) {
	if len(cfg.order()) == 0 {
		return nil, stop("no-provider", "No provider CLI was found on PATH, so there is nothing to verify.")
	}
	report, changed := []*dict{}, false
	work, err := os.MkdirTemp("", "deepsearch-verify-")
	must(err)
	defer os.RemoveAll(work)
	emptyDir := func(name string) string {
		dir := filepath.Join(work, name)
		must(os.Mkdir(dir, 0o777))
		return dir
	}
	timeout := time.Duration(a.timeout) * time.Second
	for _, name := range cfg.order() {
		entry := cfg.providers().sub(name)
		binary := findCLI(name, cfg)
		restored, dropped, pinged := []string{}, []string{}, []*dict{}
		item := obj("provider", name, "installed", binary != "")
		report = append(report, item)
		if binary == "" || entry == nil || providerOf(name) == nil {
			item.set("models", pinged).set("restored", restored).set("dropped", dropped)
			continue
		}
		if entry.sub("tiers") == nil {
			entry.set("tiers", obj())
		}
		specs := entry.sub("tiers")
		fresh, _ := resolveModels(name, binary) // a model the account gained since is tried again
		for _, tier := range entry.sub("unavailable").names() {
			if !specs.is(tier) && fresh.is(tier) {
				specs.set(tier, fresh.get(tier))
				restored = append(restored, tier+": "+fresh.sub(tier).str("model"))
			}
		}
		seen := map[[2]string]answer{}
		for _, tier := range tiers {
			spec := specs.sub(tier)
			if spec == nil {
				continue
			}
			key := [2]string{spec.str("model"), spec.str("effort")}
			res, asked := seen[key]
			if !asked {
				res = ask(name, binary, spec, "Reply with the single word OK.", emptyDir(name+"-"+tier), timeout, "")
				seen[key] = res
			}
			ping := obj("tier", tier, "model", spec.str("model"), "outcome", res.outcome)
			if res.err != "" {
				ping.set("error", res.err)
			}
			pinged = append(pinged, ping)
			switch res.outcome {
			case "model":
				if entry.sub("unavailable") == nil {
					entry.set("unavailable", obj())
				}
				entry.sub("unavailable").set(tier, spec.str("model"))
				specs.set(tier, nil)
				dropped = append(dropped, tier+": "+spec.str("model"))
				still := []string{}
				for _, r := range restored {
					if !strings.HasPrefix(r, tier+":") {
						still = append(still, r)
					}
				}
				restored, changed = still, true
			case "done":
				entry.sub("unavailable").del(tier)
			}
		}
		changed = changed || len(restored) > 0
		item.set("models", pinged).set("restored", restored).set("dropped", dropped)
		var spec *dict
		for _, tier := range tiers {
			if spec == nil {
				spec = specs.sub(tier)
			}
		}
		if spec == nil || a.noWeb {
			continue
		}
		res := ask(name, binary, spec, webQuestion, emptyDir(name+"-web"), max(timeout, 180*time.Second), "")
		if res.outcome != "done" {
			why := res.err
			if why == "" {
				why = res.outcome
			}
			item.set("web", "not checked: "+why)
			continue
		}
		web := strings.Contains(strings.ToUpper(res.text), "WEB-OK")
		item.set("web", map[bool]string{true: "ok", false: "no web search"}[web])
		if entry.get("web") != web {
			entry.set("web", web)
			changed = true
		}
	}
	saved := changed || !cfg.configured // a first verify also records the roster it tested
	if saved {
		saveConfig(cfg)
		cfg.configured = true
	}
	return obj("ok", true, "saved", saved, "verified", report).update(rosterPayload(cfg)), nil
}

func cmdInit(set []string, cfg *config) (*dict, error) {
	path := filepath.Join(cwd(), ".deepsearch.json")
	_, err := os.Stat(path)
	created := err != nil
	data := readJSON(path)
	if data == nil {
		data = obj()
	}
	given, err := pairs(set, "--set")
	if err != nil {
		return nil, err
	}
	for _, kv := range given {
		switch key, value := kv[0], kv[1]; {
		case !contains(projectKeys, key):
			return nil, stop("bad-argument", fmt.Sprintf("Unknown project setting: %s (known: %s)", key, strings.Join(projectKeys, ", ")))
		case value == "" || value == "none":
			data.del(key)
		case projectList[key]:
			data.set(key, commaList(value))
		default:
			data.set(key, value)
		}
	}
	if created && !data.has("output") {
		data.set("output", "research")
	}
	if created || len(set) > 0 {
		writeJSON(path, data)
	}
	kept, ignored := projectSettings(cwd())
	folder := kept.str("output")
	if folder == "" {
		folder = cfg.str("output")
	}
	if folder == "" {
		folder = "research"
	}
	if !filepath.IsAbs(folder) {
		folder = filepath.Join(cwd(), folder)
	}
	return obj("ok", true, "file", path, "created", created, "settings", kept, "ignored", ignored,
		"can_set", projectHelp, "runs_go_to", resolve(folder)), nil
}
