package agentack

import (
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A provider is a harness (a CLI that can read files, edit and run commands) plus the models it
// exposes. Each one declares a default model per tier:
//
//	S4 decision   S3 plan & review   S2 build   S1 mechanical
//
// A tier without a model means the provider has no sensible default for it; the user can name
// one in setup.

var tiers = []string{"S1", "S2", "S3", "S4"}

// What each provider is good at, by kind of work, on a 1–5 scale:
//
//	5 leads the field · 4 strong · 3 adequate or not yet rated · 2 weak: last resort · 1 do not use
//
// Ratings describe the provider's model for that work as run headless through its CLI, which is
// how workers run. Evidence and dates are in references/strengths.md; override with
// `setup --rate provider:skill=N`.
var skills = []string{"decide", "plan", "review", "visual", "backend", "frontend", "test", "mechanical"}

const (
	ratingsReviewed = "2026-11-11"
	weak            = 2
)

// How a model wants to be briefed. Order matters: each style needs more spelled out than the
// one before it ("peer" stands apart: it is how the strongest model is consulted).
var styles = []string{"goal", "structured", "explicit", "rules"}

var tierStyle = map[string]string{"S4": "peer", "S3": "goal", "S2": "structured", "S1": "rules"}

type guide struct {
	writtenFor string
	write      []string
	work       string
}

var styleGuide = map[string]guide{
	"goal": {
		writtenFor: "plan-and-review class models (Opus and peers)",
		write: []string{"the goal, the context it cannot cheaply find, the constraints, what done looks like",
			"no step list: the approach is the worker's call"},
		work: "You have latitude. The brief gives the goal, context, constraints and what done looks " +
			"like; choose the approach yourself and say in a line why.",
	},
	"structured": {
		writtenFor: "build class models (Sonnet and peers)",
		write: []string{"named files, numbered steps, the output shape and the boundaries",
			"leave the details inside those to the worker"},
		work: "Follow the brief's named files, steps and boundaries. Decide the details inside them " +
			"yourself; do not widen the scope.",
	},
	"explicit": {
		writtenFor: "models that follow instructions literally (GPT-6.1 Sol, Auto routers)",
		write: []string{"every step in order, each with its file and its visible result",
			"nothing implicit: no 'as usual', no 'like the other one'; name the file to imitate",
			"exact commands and their expected result; the exact output sections"},
		work: "Work through the brief step by step, in order. Nothing is implied: where a step, file " +
			"or expected result is not spelled out, do not guess. State the assumption you need, " +
			"and stop at that step if it would change the result.",
	},
	"rules": {
		writtenFor: "mechanical class models (Haiku, GPT-6 Luna, Gemini 3.8 Flash)",
		write: []string{"an exact rule set, with a real input/output example and a look-alike that must not change",
			"a small batch: about 10 files or 25 items per brief; split bigger jobs",
			"an output shape you can spot-check; then check roughly 1 item in 5 yourself"},
		work: "Apply the rules in the brief exactly as written, one item at a time, using the examples " +
			"as the pattern. Do not interpret, extend or skip a rule. An item that fits no rule " +
			"stays unchanged and goes in your Skipped list.",
	},
	"peer": {
		writtenFor: "the strongest model (Fable, GPT-6 Astra, Gemini 4 Argon)",
		write: []string{"the open question and why it is hard to reverse",
			"the evidence, gathered beforehand by cheaper roles, each fact with its source",
			"the options so far and what is still unknown; no steps and no exploration chores"},
		work: "You are consulted as a peer. The brief holds the open question and the evidence already " +
			"gathered. Reason from it; open the code only to settle a specific doubt, and name the " +
			"evidence that is missing rather than exploring broadly.",
	},
}

var (
	ansi    = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	limitRx = regexp.MustCompile(`(?i)(usage|rate|weekly|session|daily|hourly)[\s_-]*limit|limit (was |has been )?(reached|exceeded|hit)|` +
		`quota[\s_]*(exceeded|exhausted|reached)|out of (credits|quota)|insufficient (credits|quota)|` +
		`too many requests|\b429\b|resource[_ ]exhausted|credit balance is too low`)
	// the account or plan does not have this model (as opposed to having used it up)
	modelRx = regexp.MustCompile(`(?i)model[^\n]{0,60}(not found|does not exist|doesn't exist|not available|unavailable|not supported|` +
		`unsupported|not allowed|no access|not have access|not enabled|unknown|invalid)|` +
		`(unknown|invalid|unsupported|unrecognized) model|model_not_found|no such model|` +
		`not supported (when using|with|on|for) [^\n]{0,60}(account|plan|subscription)|` +
		`(requires|need) [^\n]{0,40}(plan|subscription|api key) [^\n]{0,40}model`)
	accountRx    = regexp.MustCompile(`account|plan|subscription|access|entitle`)
	effortSuffix = regexp.MustCompile(`-(minimal|low|medium|high|xhigh|max)$`)
)

// modelRefusal returns the line in which a CLI says this account cannot use `model`, or "".
//
// A CLI's stderr can also carry a worker's own command output ("User model not found"), so a
// line only counts when it names the model or talks about the account, plan or access.
func modelRefusal(evidence, model string) string {
	needle := strings.ToLower(model)
	all := lines(evidence)
	all = all[max(0, len(all)-200):]
	for i := len(all) - 1; i >= 0; i-- {
		if !modelRx.MatchString(all[i]) {
			continue
		}
		low := strings.ToLower(all[i])
		if (needle != "" && strings.Contains(low, needle)) || accountRx.MatchString(low) {
			return head(strings.TrimSpace(all[i]), 300)
		}
	}
	return ""
}

// lastJSON parses the whole text as JSON, else the last line that is a JSON object.
func lastJSON(text string) *Obj {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if v, err := parseJSON(text); err == nil {
		return asObj(v)
	}
	all := lines(text)
	for i := len(all) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(all[i]); strings.HasPrefix(line, "{") {
			if data := parseObject(line); data != nil {
				return data
			}
		}
	}
	return nil
}

type provider struct {
	name, label string
	vendor      string // model family, used for the reviewer-independence rule
	bins        []string
	conductor   bool // can host the conductor session in this release
	tiers       map[string]*Obj
	// match: per tier, keyword sets to pick a slug from a model listing, in order of
	// preference (the first that the account lists wins)
	match             map[string][][]string
	conductorKeywords []string
	conductorHint     string            // what to recommend when the provider has no S3/S4 model of its own
	styles            map[string]string // tier -> briefing style, where it differs from tierStyle
	ratings           map[string]int    // skill -> 1..5 (see skills); missing = 3, not yet rated
	standIns          map[string]string // tier -> model to try when the tier's own model is refused
	image             bool              // its CLI can produce raster images headlessly (experimental)
	never             []string          // words that rule a listed model out (too weak to be worth using)
	probeMinutes      int               // how often limitProbe may run
	signIn            string            // what the user runs to sign in
	docs              string            // where to get the CLI
	notes             string

	// What differs per CLI. A nil function means the plain behaviour described at its caller.
	acceptBinary func(path string) bool
	auth         func(binary string) string
	listModels   func(binary string) []string
	adjust       func(tier string, spec *Obj) *Obj
	ownStyle     func(spec *Obj) string
	command      func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string)
	imageCommand func(binary string, spec *Obj, prompt, cwd, outFile string) ([]string, *string)
	imageDirs    func() []string
	final        func(stdout, outFile string) (string, bool)
	limitProbe   func(binary string) *Obj
}

// -- discovery ---------------------------------------------------------------------------------

// find returns the provider's CLI: the one the user named in the config, else the first of its
// usual names on PATH (on Windows also as .exe or .cmd).
func (p *provider) find(cfg *Obj) string {
	names := p.bins
	if custom := cfg.obj("providers").obj(p.name).str("bin"); custom != "" {
		names = append([]string{custom}, names...)
	}
	for _, name := range names {
		path, err := exec.LookPath(expandUser(name))
		if err == nil && (p.acceptBinary == nil || p.acceptBinary(path)) {
			return path
		}
	}
	return ""
}

// style is the briefing style for one of this provider's models (overridable per tier in the
// config).
func (p *provider) style(tier string, spec *Obj) string {
	if _, known := styleGuide[spec.str("style")]; known {
		return spec.str("style")
	}
	if p.ownStyle != nil {
		if s := p.ownStyle(spec); s != "" {
			return s
		}
	}
	if isAuto(spec) {
		return "explicit" // an unknown model behind a router: leave nothing implicit
	}
	if s := p.styles[tier]; s != "" {
		return s
	}
	return tierStyle[tier]
}

// signedIn is a cheap sign-in hint: "ok", "not signed in" or "not checked". Never proof either
// way; `doctor --ping` is the real test.
func (p *provider) signedIn(binary string) string {
	if p.auth == nil {
		return "not checked"
	}
	return p.auth(binary)
}

func (p *provider) models(binary string) []string {
	if p.listModels == nil || binary == "" {
		return nil
	}
	return p.listModels(binary)
}

// trustedModels is the CLI's model listing, or nothing when it is empty or does not look like
// one we understand (none of our known names in it). Only a trusted listing may remove models
// from a roster.
func (p *provider) trustedModels(binary string) []string {
	models := p.models(binary)
	for _, t := range tiers {
		if spec := p.tiers[t]; spec != nil && contains(models, spec.str("model")) {
			return models
		}
		if p.pickModel(t, models, nil) != "" {
			return models
		}
	}
	return nil
}

// pickModel is the best listed model for a tier, or "".
func (p *provider) pickModel(tier string, models, exclude []string) string {
	effort := p.tiers[tier].str("effort")
	for _, words := range p.match[tier] {
		var hits, preferred []string
		for _, m := range models {
			low := strings.ToLower(m)
			if !hasAll(low, words) || contains(exclude, m) || containsAny(low, p.never) {
				continue
			}
			hits = append(hits, m)
			if effort != "" && strings.HasSuffix(low, "-"+effort) { // "-high", not "-xhigh"
				preferred = append(preferred, m)
			}
		}
		if len(preferred) > 0 {
			hits = preferred
		}
		if len(hits) > 0 {
			sort.Strings(hits)
			return hits[len(hits)-1]
		}
	}
	return ""
}

func hasAll(s string, words []string) bool {
	for _, w := range words {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

func (p *provider) defaultTiers() *Obj {
	out := obj()
	for _, t := range tiers {
		out.set(t, p.tiers[t])
	}
	return out
}

func (p *provider) detect(cfg *Obj) *Obj {
	binary := p.find(cfg)
	missing := []string{}
	for _, t := range tiers {
		if p.tiers[t] == nil {
			missing = append(missing, t)
		}
	}
	info := obj("name", p.name, "label", p.label, "installed", binary != "", "path", orNull(binary),
		"can_conduct", p.conductor, "tiers", p.defaultTiers(), "missing_tiers", missing, "notes", p.notes,
		"sign_in", p.signIn, "docs", p.docs)
	if binary != "" {
		_, out := run(8*time.Second, binary, "--version")
		info.set("version", nil)
		if said := lines(strings.TrimSpace(ansi.ReplaceAllString(out, ""))); len(said) > 0 {
			info.set("version", head(said[0], 80))
		}
		info.set("auth", p.signedIn(binary))
	}
	return info
}

// orNull keeps "nothing" apart from an empty text in what is printed.
func orNull(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// adjusted has the last word on a tier's spec once its model is known (e.g. effort for a
// stand-in model).
func (p *provider) adjusted(tier string, spec *Obj) *Obj {
	if p.adjust == nil {
		return spec
	}
	return p.adjust(tier, spec)
}

// resolveTiers returns (tiers, unavailable): the default tiers refined against the CLI's own
// model listing.
//
// A tier whose model is not in the listing is dropped: this account does not have it, and the
// role will run on another provider's model of that tier instead.
func (p *provider) resolveTiers(binary string) (*Obj, *Obj) {
	out, unavailable := obj(), obj()
	for _, t := range tiers {
		out.set(t, nil)
		if p.tiers[t] != nil {
			out.set(t, p.tiers[t].clone())
		}
	}
	models := p.trustedModels(binary)
	if len(models) == 0 {
		return out, unavailable
	}
	for i := len(tiers) - 1; i >= 0; i-- {
		tier := tiers[i]
		if p.match[tier] == nil {
			continue
		}
		def := out.obj(tier)
		best := p.pickModel(tier, models, nil)
		switch {
		case best != "":
			spec := obj("model", best)
			if def != nil {
				spec = def.with("model", best)
			}
			if effortSuffix.MatchString(strings.ToLower(best)) {
				spec.del("effort") // the slug already encodes the effort
			}
			out.set(tier, p.adjusted(tier, spec))
		case def != nil && !contains(models, def.str("model")):
			unavailable.set(tier, def.str("model"))
			out.set(tier, nil)
		}
	}
	return out, unavailable
}

// -- execution ---------------------------------------------------------------------------------

// answer returns the worker's final message and whether the provider reported an error.
func (p *provider) answer(stdout, outFile string) (string, bool) {
	if p.final == nil {
		return strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), false
	}
	return p.final(stdout, outFile)
}

// imageRun is the command for a run whose only job is to generate one image.
func (p *provider) imageRun(binary string, spec *Obj, prompt, cwd, outFile string) ([]string, *string) {
	if p.imageCommand == nil {
		return p.command(binary, spec, "write", prompt, cwd, outFile)
	}
	return p.imageCommand(binary, spec, prompt, cwd, outFile)
}

func isAuto(spec *Obj) bool { return strings.ToLower(spec.str("model")) == "auto" }
