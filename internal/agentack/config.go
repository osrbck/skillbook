package agentack

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The user's config lives in ~/.config/agentack/config.json. A project's .agentack.json may
// add the few keys in projectKeys and nothing else.

func defaults() *Obj {
	return obj(
		"version", 2,
		"order", []any{}, // selected providers, in priority order
		"providers", obj(), // name -> {"bin", "tiers": {S1..S4: {"model", "effort"} or null}, "extra_args"}
		"roles", obj(), // role -> provider preference chain
		"second_opinion", true, // decider asks a second vendor's S4 when one exists
		"native_subagents", true, // Claude Code host + claude provider -> use the host's own subagents
		"limit_fallback", obj(
			"enabled", false,
			"switch_at_percent", 85,
			"measure", true, // read usage where a provider exposes it
			"builders_may_drop_one_tier", true,
			"cooldown_minutes", 60, // used when a limit error gives no reset time
		),
		"timeouts", obj("S1", 10, "S2", 45, "S3", 30, "S4", 30), // minutes per run
		"result_chars", 6000, // how much of a worker's final message `result` prints
		"allowed_providers", nil, // project-level allowlist (set in .agentack.json)
		"statusline_passthrough", nil,
	)
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// expandUser turns a leading "~" into the home folder.
func expandUser(path string) string {
	if path == "~" {
		return homeDir()
	}
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		return filepath.Join(homeDir(), path[2:])
	}
	return path
}

func envOr(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func configPath() string {
	if p := os.Getenv("AGENTACK_CONFIG"); p != "" {
		return expandUser(p)
	}
	return filepath.Join(envOr("XDG_CONFIG_HOME", filepath.Join(homeDir(), ".config")), "agentack", "config.json")
}

func stateDir() string {
	d := filepath.Join(envOr("XDG_STATE_HOME", filepath.Join(homeDir(), ".local", "state")), "agentack")
	check(os.MkdirAll(d, 0o755))
	return d
}

// resolve makes a path absolute and follows its links; a path that does not exist yet stays
// as written.
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// projectRoot is the main repository root (also when called from inside a linked worktree),
// else the current folder.
func projectRoot() string {
	cwd, _ := os.Getwd()
	cwd = resolve(cwd)
	cmd := exec.Command("git", "-C", cwd, "rev-parse", "--path-format=absolute", "--git-common-dir")
	r := runCmd(cmd, nil, 10*time.Second)
	if common := strings.TrimSpace(r.stdout); r.failed == "" && r.code == 0 && common != "" {
		if common = filepath.FromSlash(common); filepath.Base(common) == ".git" {
			return filepath.Dir(common)
		}
	}
	return cwd
}

// merge lays extra over base: objects are merged key by key, anything else is replaced.
func merge(base, extra *Obj) *Obj {
	out := base.clone()
	for _, k := range extra.names() {
		v := extra.get(k)
		if both := asObj(v); both != nil && out.obj(k) != nil {
			out.set(k, merge(out.obj(k), both))
		} else {
			out.set(k, v)
		}
	}
	return out
}

// readJSON returns the object in a file, or nil when there is no such file or no object in it.
func readJSON(path string) *Obj {
	data, err := os.ReadFile(path)
	for try := 0; err != nil && !os.IsNotExist(err) && try < busyTries; try++ {
		time.Sleep(busyWait)
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil
	}
	return parseObject(string(data))
}

// Several runs share the state files. On Windows a file cannot be read or replaced in the
// instant another process has it open, so both are tried again for up to half a second.
const (
	busyTries = 20
	busyWait  = 25 * time.Millisecond
)

func readOrEmpty(path string) *Obj {
	if o := readJSON(path); o != nil {
		return o
	}
	return obj()
}

// writeJSON replaces the file in one step, so a run that reads it at the same moment never
// sees half of it.
func writeJSON(path string, data *Obj) {
	check(os.MkdirAll(filepath.Dir(path), 0o755))
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".")
	check(err)
	_, err = tmp.WriteString(pretty(data) + "\n")
	if closed := tmp.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
		for try := 0; err != nil && try < busyTries; try++ {
			time.Sleep(busyWait)
			err = os.Rename(tmp.Name(), path)
		}
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	check(err)
}

// projectKeys are the only keys a project's .agentack.json may set. That file arrives with the
// repository, so it is not trusted with this machine: it may describe the project and narrow
// the providers, and nothing else. Binaries, CLI arguments, models, role chains and the status
// line command come from the user's own config only.
var projectKeys = []string{"project", "project_override", "allowed_providers"}

// projectSettings returns the settings a project file may contribute, and the keys in it that
// are ignored.
func projectSettings(proj *Obj) (*Obj, []string) {
	kept := obj()
	for _, k := range proj.names() {
		v := proj.get(k)
		switch {
		case !contains(projectKeys, k):
		case k == "allowed_providers" && v != nil && !stringList(v):
		case k != "allowed_providers" && asObj(v) == nil:
		default:
			kept.set(k, v)
		}
	}
	ignored := []string{}
	for _, k := range proj.names() {
		if !kept.has(k) {
			ignored = append(ignored, k)
		}
	}
	sort.Strings(ignored)
	return kept, ignored
}

func stringList(v any) bool {
	list, ok := v.([]any)
	return ok && len(strs(list)) == len(list)
}

// loadConfig reads the user's config over the defaults, and the project's file over that
// ("" for the user's config alone). Keys that start with "_" are notes for this run only.
func loadConfig(project string) *Obj {
	cfg := merge(defaults(), readOrEmpty(configPath()))
	cfg.set("_configured", cfg.truthy("order"))
	if project == "" {
		return cfg
	}
	if proj := readJSON(filepath.Join(project, ".agentack.json")); proj.size() > 0 {
		kept, ignored := projectSettings(proj)
		cfg = merge(cfg, kept)
		cfg.set("_project_config", true)
		if len(ignored) > 0 {
			cfg.set("_project_ignored", ignored)
		}
	}
	return cfg
}

// userConfig is the user's own config, ready to be changed and saved.
func userConfig() *Obj {
	return withoutNotes(loadConfig(""))
}

func withoutNotes(cfg *Obj) *Obj {
	out := obj()
	for _, k := range cfg.names() {
		if !strings.HasPrefix(k, "_") {
			out.set(k, cfg.get(k))
		}
	}
	return out
}

func saveConfig(cfg *Obj) string {
	path := configPath()
	writeJSON(path, withoutNotes(cfg))
	return path
}
