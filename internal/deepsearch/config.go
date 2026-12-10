// Package deepsearch runs a research team of agents, sized by a degree and reviewed by the
// strongest model.
//
//	detect                              which agent CLIs are installed, and the models they list
//	setup [--providers a,b] [...]       save the roster: providers, models per tier, team size per degree
//	roster [--md]                       who would do what, per degree
//	verify [--no-web]                   ping every model in the roster and check web search; drop what fails
//	init [--set key=value]              settings of this project (.deepsearch.json): folder, language, focus
//	start --degree D --topic T          open a run: a folder, the team and a plan to fill in
//	advance [--run DIR]                 start the next stage, or say what is left to do
//	wait [--run DIR] [--timeout 540]    block until the running agents of the stage have finished
//	reflect --direction D --reason R    after a cycle: conclude, or open another one (deepen | broaden | pivot)
//	check [--run DIR]                   is every source of the final document one the team cited?
//	status [--run DIR] | runs           bookkeeping
//
// Stages of a cycle: research -> review -> revise (those the review sent back) and, in the first
// cycle of a degree with a second panel, panel -> revise again. After a cycle the caller
// reflects: conclude and write the final document, or open another cycle with new researchers,
// as far as the degree allows. The run keeps a decision log (log.md) and a copy of each plan as
// it was run.
//
// Workers run through the provider CLIs with web tools only: they cannot edit files or run
// commands. Everything prints JSON unless noted.
package deepsearch

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/osrbck/skillbook"
)

// Version of the deepsearch helper.
const Version = "0.1.0"

const (
	minChars   = 200   // a shorter answer is not a piece of research
	argvPrompt = 30000 // above this a prompt goes to the CLI as a file, not an argument
)

var (
	tiers       = []string{"fast", "deep", "top"} // weakest first
	degrees     = []string{"low", "medium", "hard"}
	directions  = []string{"conclude", "deepen", "broaden", "pivot"}
	roles       = []string{"researcher", "reviewer", "writer"}
	efforts     = []string{"minimal", "low", "medium", "high", "xhigh", "max"}
	stages      = []string{"research", "review", "revise", "panel", "revise2"}
	limitNames  = []string{"researchers", "reviewers", "panel", "words", "cycles", "calls"}
	limits      = map[string][2]int{"researchers": {1, 8}, "reviewers": {1, 3}, "panel": {0, 3}, "words": {300, 8000}, "cycles": {1, 5}, "calls": {3, 40}}
	vendorWords = []struct {
		name  string
		words []string
	}{
		{"anthropic", []string{"claude", "opus", "sonnet", "haiku", "fable", "mythos"}},
		{"openai", []string{"gpt", "astra", "sol", "terra", "luna"}},
		{"google", []string{"gemini"}},
	}
)

// provider is one agent CLI: its default model per tier, and the keywords that find the same
// class of model in the CLI's own listing (several keyword sets = order of preference; the
// newest listed match wins). A tier without a default has none: the listing, or
// `setup --model`, names one.
type provider struct {
	name, label, signIn string
	bins                []string
	tiers               map[string][2]string // tier -> model, effort
	match               map[string][][]string
	never               []string
}

var providers = []provider{
	{name: "claude", label: "Claude Code", bins: []string{"claude"}, signIn: "run `claude` and use /login",
		tiers: map[string][2]string{"top": {"fable", "high"}, "deep": {"opus"}, "fast": {"sonnet"}}}, // its aliases always name the current model
	{name: "codex", label: "Codex", bins: []string{"codex"}, signIn: "codex login",
		tiers: map[string][2]string{"top": {"gpt-6.2-astra", "high"}, "deep": {"gpt-6.2-astra", "medium"}, "fast": {"gpt-6.2-sol", "medium"}},
		match: map[string][][]string{"top": {{"astra"}}, "deep": {{"astra"}, {"sol"}}, "fast": {{"sol"}, {"terra"}}}},
	{name: "agy", label: "Antigravity", bins: []string{"agy"}, signIn: "run `agy` once and sign in",
		// Argon and 3.8 Flash left personal plans on 2026-11-30; Hydrogen is Gemini 4's fast model
		tiers: map[string][2]string{"top": {"gemini-4-carbon", "high"}, "deep": {"gemini-4-neon", "medium"}, "fast": {"gemini-4-hydrogen", "high"}},
		match: map[string][][]string{"top": {{"karbon"}, {"carbon"}, {"neon"}, {"argon"}}, "deep": {{"neon"}, {"argon"}, {"3.1-pro"}},
			"fast": {{"3.1-pro"}, {"hydrogen"}, {"flash"}}},
		never: []string{"lite", "orchestrator"}},
	{name: "kiro", label: "Kiro", bins: []string{"kiro-cli"}, signIn: "kiro-cli login",
		tiers: map[string][2]string{"fast": {"auto"}},
		match: map[string][][]string{"top": {{"fable"}, {"mythos"}, {"opus"}, {"astra"}, {"karbon"}, {"neon"}, {"argon"}},
			"deep": {{"opus"}, {"sonnet"}}, "fast": {{"sonnet"}, {"terra"}}}},
}

func providerOf(name string) *provider {
	for i := range providers {
		if providers[i].name == name {
			return &providers[i]
		}
	}
	return nil
}

func providerNames() []string {
	var names []string
	for _, p := range providers {
		names = append(names, p.name)
	}
	return names
}

// spec is the provider's default for a tier as a config holds it, or nil when it has none.
func (p *provider) spec(tier string) *dict {
	model, effort := p.tiers[tier][0], p.tiers[tier][1]
	if model == "" {
		return nil
	}
	spec := obj("model", model)
	if effort != "" {
		spec.set("effort", effort)
	}
	return spec
}

// defaults is the config of a machine where nothing was saved.
func defaults() *dict {
	// tier: the researchers' models · writer: who writes the final document (none = the caller)
	// calls: searches and page reads a researcher may spend · cycles: rounds of research a run may have
	degree := func(researchers, panel int, tier, writer string, words, calls, cycles int) *dict {
		return obj("researchers", researchers, "reviewers", 1, "panel", panel, "tier", tier, "writer", writer,
			"words", words, "calls", calls, "cycles", cycles)
	}
	return obj(
		"version", 1,
		"order", []any{}, // selected providers, in priority order
		"providers", obj(), // name -> {"bin", "tiers": {fast|deep|top: {"model","effort"}|null}, "web", "unavailable"}
		"roles", obj(), // role -> provider chain, when the user set one by hand
		"degrees", obj(
			"low", degree(2, 0, "fast", "none", 800, 8, 1),
			"medium", degree(3, 0, "deep", "deep", 1200, 12, 2),
			"hard", degree(3, 1, "top", "top", 1800, 16, 3)),
		"timeouts", obj("fast", 15, "deep", 25, "top", 40), // minutes per agent run
		"output", "research", // where runs are written, relative to the folder you call it from
		"language", nil, // nil = the language of the request
		"link_check", true, // open every cited link once, without a model, before the review
	)
}

// The only keys a project's .deepsearch.json may set, and whether each is a list. The file
// arrives with the repository, so it may describe the project and narrow the providers;
// binaries, models and team sizes come from the user's own config only.
var (
	projectKeys = []string{"output", "language", "focus", "citation", "prefer_sources", "avoid_sources", "allowed_providers"}
	projectList = map[string]bool{"prefer_sources": true, "avoid_sources": true, "allowed_providers": true}
	projectHelp = obj(
		"output", "folder for the runs, inside this project (default: research)",
		"language", "language of every document (default: the language of the request)",
		"focus", "what this project is about, in a sentence or two; every agent is told",
		"citation", "how sources are cited, e.g. 'APA 7' or 'numbered links'",
		"prefer_sources", "kinds of sources or sites to prefer (comma separated)",
		"avoid_sources", "kinds of sources or sites to leave out (comma separated)",
		"allowed_providers", "only these providers may be used in this project (comma separated)",
	)
)

// stopError is an expected failure: printed as JSON and returned as exit code 2.
type stopError struct{ payload *dict }

func (s *stopError) Error() string { return s.payload.str("text") }

// stop builds a stopError; extra holds key, value pairs.
func stop(code, text string, extra ...any) error {
	return &stopError{obj("ok", false, "error", code, "text", text).update(obj(extra...))}
}

// must ends the command when the machine fails us (a full disk, a folder we may not write):
// Main reports it and returns 1.
func must(err error) {
	if err != nil {
		panic(failure{err})
	}
}

type failure struct{ err error }

// -- config -----------------------------------------------------------------------------------

// config is the user's saved config, with what the project's own file adds for this call.
type config struct {
	*dict
	configured bool     // `setup` was run on this machine
	project    *dict    // what .deepsearch.json may contribute
	ignored    []string // the keys in it that are not taken
}

func (c *config) order() []string  { return strs(c.get("order")) }
func (c *config) providers() *dict { return c.sub("providers") }

func configPath() string {
	if given := os.Getenv("DEEPSEARCH_CONFIG"); given != "" {
		return expandUser(given)
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "deepsearch", "config.json")
}

// outside: would this folder name take a project's runs out of the project?
func outside(folder string) bool {
	if filepath.IsAbs(folder) || filepath.VolumeName(folder) != "" || strings.HasPrefix(folder, "/") ||
		(runtime.GOOS == "windows" && strings.HasPrefix(folder, `\`)) {
		return true
	}
	return contains(strings.Split(filepath.ToSlash(folder), "/"), "..")
}

// projectSettings returns what .deepsearch.json may contribute, and the keys in it that are
// ignored.
func projectSettings(root string) (*dict, []string) {
	raw := readJSON(filepath.Join(root, ".deepsearch.json"))
	kept := obj()
	for _, key := range projectKeys {
		switch value := raw.get(key).(type) {
		case string:
			if value != "" && !projectList[key] {
				kept.set(key, cut(strings.TrimSpace(value), 600))
			}
		case []any:
			if len(value) > 0 && projectList[key] {
				items := []string{}
				for _, s := range strs(value) {
					items = append(items, cut(s, 120))
				}
				kept.set(key, items[:min(len(items), 20)])
			}
		}
	}
	if folder := kept.str("output"); folder != "" && outside(folder) {
		kept.del("output") // a project may not send the runs outside itself
	}
	ignored := []string{}
	for _, key := range raw.names() {
		if !kept.has(key) {
			ignored = append(ignored, key)
		}
	}
	sort.Strings(ignored)
	return kept, ignored
}

// loadConfig reads the saved config. With discover, a machine that never ran `setup` gets the
// default roster for the CLIs found on it (asking each for its models, which takes a few
// seconds).
func loadConfig(discover bool) *config {
	saved := readJSON(configPath())
	cfg := &config{dict: merged(defaults(), saved)}
	if cfg.providers() == nil {
		cfg.set("providers", obj())
	}
	cfg.configured = len(cfg.order()) > 0
	cfg.project, cfg.ignored = projectSettings(cwd())
	if discover && !cfg.configured {
		found := []string{}
		for _, p := range providers {
			if binary := findCLI(p.name, cfg); binary != "" {
				tiers, unavailable := resolveModels(p.name, binary)
				cfg.providers().set(p.name, obj("tiers", tiers, "unavailable", unavailable))
				found = append(found, p.name)
			}
		}
		cfg.set("order", found)
	}
	return cfg
}

func saveConfig(cfg *config) string {
	path := configPath()
	data := obj()
	for _, key := range cfg.names() {
		if !strings.HasPrefix(key, "_") {
			data.set(key, cfg.get(key))
		}
	}
	writeJSON(path, data)
	return path
}

// -- the skill's own files --------------------------------------------------------------------

// skillDirs lists where an installed copy of this skill may be, in the order the installer
// shows the agents.
func skillDirs() []string {
	home, _ := os.UserHomeDir()
	env := func(name, fallback string) string {
		if v := os.Getenv(name); v != "" {
			return v
		}
		return filepath.Join(home, fallback)
	}
	var dirs []string
	for _, base := range []string{env("CLAUDE_CONFIG_DIR", ".claude"), env("CODEX_HOME", ".codex"),
		filepath.Join(home, ".gemini", "config"), env("KIRO_HOME", ".kiro")} {
		dirs = append(dirs, filepath.Join(base, "skills", "deepsearch"))
	}
	return dirs
}

// roleText is what an agent in this role is told (roles/<name>.md of the skill). The folder
// named by DEEPSEARCH_SKILL_DIR is used when it is set; otherwise the first installed copy of
// the skill, and where there is none, the copy this binary was built with.
func roleText(name string) (string, error) {
	file := filepath.Join("roles", name+".md")
	if dir := os.Getenv("DEEPSEARCH_SKILL_DIR"); dir != "" {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			return "", stop("no-skill-files", fmt.Sprintf("DEEPSEARCH_SKILL_DIR is %s, but %s cannot be read there: point it at "+
				"the deepsearch skill folder, or unset it.", dir, filepath.ToSlash(file)))
		}
		return strings.TrimSpace(clean(data)), nil
	}
	for _, dir := range skillDirs() {
		if data, err := os.ReadFile(filepath.Join(dir, file)); err == nil {
			return strings.TrimSpace(clean(data)), nil
		}
	}
	data, err := fs.ReadFile(skillbook.Skills, "skills/deepsearch/roles/"+name+".md")
	if err != nil {
		return "", stop("no-skill-files", fmt.Sprintf("The deepsearch skill's %s was not found. Install the skill again "+
			"(skillbook install deepsearch), or set DEEPSEARCH_SKILL_DIR to its folder.", filepath.ToSlash(file)))
	}
	return strings.TrimSpace(clean(data)), nil
}
