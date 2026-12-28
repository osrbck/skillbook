package agentack

// End-to-end tests against fake agent CLIs. The helper is run as its own process (this test
// binary, started again), so nothing is shared between a test and the code it checks but the
// command line, and every test has its own project, home and config.
//
//	go test ./internal/agentack

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

const asCLI = fakeEnv + "AS_CLI"

var (
	fakeBin   string // a folder with this binary under the names of the agent CLIs
	skillRoot string // the agentack skill in this repository
)

func exeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// copySelf puts this test binary at path.
func copySelf(path string) {
	self, _ := os.Executable()
	if os.Link(self, path) == nil {
		return
	}
	data, _ := os.ReadFile(self)
	if err := os.WriteFile(path, data, 0o755); err != nil {
		panic(err)
	}
}

func TestMain(m *testing.M) {
	if fake := fakeName(); fake != "" {
		os.Exit(fakeCLI(fake, os.Args[1:]))
	}
	if os.Getenv(asCLI) != "" {
		args := os.Args[1:]
		if len(args) > 0 && args[0] == "agentack" { // the way the skillbook binary is called
			args = args[1:]
		}
		os.Exit(Main(args, os.Stdin, os.Stdout, os.Stderr))
	}
	dir, err := os.MkdirTemp("", "agentack-fakes-")
	if err != nil {
		panic(err)
	}
	fakeBin = dir
	for name := range fakeKeys {
		if name != "planted" {
			copySelf(filepath.Join(dir, exeName(name)))
		}
	}
	skillRoot, _ = filepath.Abs(filepath.Join("..", "..", "skills", "agentack"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// -- helpers -----------------------------------------------------------------------------------

type M = map[string]any

type kit struct {
	*testing.T
	tmp, project, brief string
	env                 M
}

// setup gives a test a small modular monolith: a Go API with two modules and a Next.js web app.
func setup(t *testing.T) *kit {
	t.Helper()
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, scratch := filepath.Join(tmp, "home"), filepath.Join(tmp, "tmp")
	k := &kit{T: t, tmp: tmp, project: filepath.Join(tmp, "proj"), env: M{
		"PATH": fakeBin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME": home, "USERPROFILE": home, "TMPDIR": scratch, "TEMP": scratch, "TMP": scratch,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"), "XDG_STATE_HOME": filepath.Join(tmp, "state"),
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"), "CODEX_HOME": filepath.Join(home, ".codex"),
		"KIRO_HOME":           filepath.Join(home, ".kiro"),
		"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": filepath.Join(home, ".gitconfig"),
		skillDirEnv: skillRoot, fakeEnv + "LOG": filepath.Join(tmp, "fake.log"), asCLI: "1",
	}}
	for _, keep := range []string{"SystemRoot", "ComSpec", "PATHEXT", "SYSTEMDRIVE"} { // Windows cannot start a program without these
		if v := os.Getenv(keep); v != "" {
			k.env[keep] = v
		}
	}
	for _, d := range []string{home, scratch, k.project} {
		os.MkdirAll(d, 0o755)
	}
	k.git("init", "-q", "-b", "main")
	k.git("config", "user.email", "t@example.com")
	k.git("config", "user.name", "T")
	k.tree(M{
		"a.txt": "one\n",
		"apps/api/internal/modules/billing/api.go": "package api\n",
		"apps/api/internal/modules/catalog/api.go": "package api\n",
		"apps/api/go.mod":                          "module example.com/api\n",
		"apps/web/package.json":                    M{"dependencies": M{"next": "15", "react": "19"}, "scripts": M{"test": "vitest", "lint": "next lint"}},
	})
	k.git("add", ".")
	k.git("commit", "-qm", "init")
	k.brief = filepath.Join(k.project, ".brief.md")
	k.write(k.brief, "Do the thing.\n")
	return k
}

func (k *kit) environ(extra M) []string {
	var env []string
	for key, v := range k.env {
		if _, replaced := extra[key]; !replaced {
			env = append(env, key+"="+fmt.Sprint(v))
		}
	}
	for key, v := range extra {
		env = append(env, key+"="+fmt.Sprint(v))
	}
	return env
}

func (k *kit) git(args ...string) string {
	k.Helper()
	cmd := exec.Command("git", append([]string{"-C", k.project}, args...)...)
	cmd.Env = k.environ(nil)
	out, err := cmd.CombinedOutput()
	if err != nil {
		k.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (k *kit) write(path, content string) {
	k.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		k.Fatal(err)
	}
}

func (k *kit) read(path string) string {
	k.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		k.Fatal(err)
	}
	return string(data)
}

// tree writes files below the project; a value that is not text is written as JSON.
func (k *kit) tree(files M) {
	for rel, content := range files {
		text, isText := content.(string)
		if !isText {
			data, _ := json.Marshal(content)
			text = string(data)
		}
		k.write(filepath.Join(k.project, filepath.FromSlash(rel)), text)
	}
}

// raw runs the helper in the project and returns its exit code and stdout.
func (k *kit) raw(env M, stdin string, args ...any) (int, string) {
	k.Helper()
	self, _ := os.Executable()
	argv := []string{"agentack"}
	for _, a := range args {
		argv = append(argv, fmt.Sprint(a))
	}
	cmd := exec.Command(self, argv...)
	cmd.Dir, cmd.Env, cmd.Stdin = k.project, k.environ(env), strings.NewReader(stdin)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		k.Fatalf("cannot run %v: %v", argv, err)
	}
	if stderr.Len() > 0 {
		k.Logf("%v stderr: %s", argv, stderr.String())
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

// with runs the helper with extra environment and returns its exit code and its JSON answer.
func (k *kit) with(env M, args ...any) (int, M) {
	k.Helper()
	code, out := k.raw(env, "", args...)
	var data M
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		var list []any
		if json.Unmarshal([]byte(out), &list) != nil {
			k.Fatalf("%v: not JSON (exit %d): %s", args, code, out)
		}
		data = M{"list": list}
	}
	return code, data
}

func (k *kit) run(args ...any) (int, M) {
	k.Helper()
	return k.with(nil, args...)
}

// text runs a command that prints text and returns what it printed.
func (k *kit) text(args ...any) string {
	k.Helper()
	_, out := k.raw(nil, "", args...)
	return out
}

func (k *kit) providers(list string, extra ...any) M {
	k.Helper()
	code, data := k.run(append([]any{"setup", "--providers", list}, extra...)...)
	if code != 0 {
		k.Fatalf("setup --providers %s: exit %d: %v", list, code, data)
	}
	return data
}

// work dispatches a role and waits for it; it returns the finished run's row.
func (k *kit) work(env M, role string, extra ...any) M {
	k.Helper()
	code, d := k.with(env, append([]any{"dispatch", "--role", role, "--brief", k.brief, "--host", "codex"}, extra...)...)
	if code != 0 {
		k.Fatalf("dispatch %s: exit %d: %v", role, code, d)
	}
	_, w := k.with(env, "wait", d["run_id"], "--timeout", 60)
	if w["all_finished"] != true {
		k.Fatalf("run did not finish: %v", w)
	}
	return maps(w["runs"])[0]
}

func (k *kit) fakeLog() []M {
	data, err := os.ReadFile(fmt.Sprint(k.env[fakeEnv+"LOG"]))
	if err != nil {
		return nil
	}
	var calls []M
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var call M
		if json.Unmarshal([]byte(line), &call) == nil {
			calls = append(calls, call)
		}
	}
	return calls
}

func (k *kit) configFile() string {
	return filepath.Join(fmt.Sprint(k.env["XDG_CONFIG_HOME"]), "agentack", "config.json")
}

// editConfig changes the saved roster by hand, as an older version or a user might have.
func (k *kit) editConfig(change func(cfg M)) {
	k.Helper()
	var cfg M
	if err := json.Unmarshal([]byte(k.read(k.configFile())), &cfg); err != nil {
		k.Fatal(err)
	}
	change(cfg)
	data, _ := json.Marshal(cfg)
	k.write(k.configFile(), string(data))
}

func (k *kit) projectFile(data M) {
	text, _ := json.Marshal(data)
	k.write(filepath.Join(k.project, ".agentack.json"), string(text))
}

// plain turns numbers and lists into the shapes JSON decoding gives, so values compare.
func plain(v any) any {
	data, _ := json.Marshal(v)
	var out any
	json.Unmarshal(data, &out)
	return out
}

func (k *kit) eq(got, want any, note ...any) {
	k.Helper()
	if !reflect.DeepEqual(plain(got), plain(want)) {
		k.Errorf("got %v, want %v %s", plain(got), plain(want), fmt.Sprint(note...))
	}
}

func (k *kit) has(text any, part string, note ...any) {
	k.Helper()
	if !strings.Contains(fmt.Sprint(text), part) {
		k.Errorf("%q is not in %q %s", part, text, fmt.Sprint(note...))
	}
}

func (k *kit) hasNot(text any, part string, note ...any) {
	k.Helper()
	if strings.Contains(fmt.Sprint(text), part) {
		k.Errorf("%q is in %q %s", part, text, fmt.Sprint(note...))
	}
}

func (k *kit) yes(ok bool, note ...any) {
	k.Helper()
	if !ok {
		k.Errorf("not true: %s", fmt.Sprint(note...))
	}
}

func maps(v any) []M {
	var out []M
	list, _ := v.([]any)
	for _, item := range list {
		if m, ok := item.(M); ok {
			out = append(out, m)
		}
	}
	return out
}

func texts(v any) []string {
	out := []string{}
	list, _ := v.([]any)
	for _, item := range list {
		out = append(out, fmt.Sprint(item))
	}
	return out
}

// where returns the first item of a list whose key has this value (an empty map when none has).
func where(list any, key string, value any) M {
	for _, m := range maps(list) {
		if m[key] == value {
			return m
		}
	}
	return M{}
}

func role(data M, name string) M { return where(data["roster"], "role", name) }

func primary(data M, name string) any { return role(data, name)["primary"] }

func chain(data M, name string) []string {
	return append([]string{fmt.Sprint(primary(data, name))}, texts(role(data, name)["fallbacks"])...)
}

// names collects one key of the items that pass a test, sorted.
func names(list any, key string, keep func(M) bool) []string {
	out := []string{}
	for _, m := range maps(list) {
		if keep(m) {
			out = append(out, fmt.Sprint(m[key]))
		}
	}
	sort.Strings(out)
	return out
}

func stepTexts(data M) string {
	var all []string
	for _, s := range maps(data["next_steps"]) {
		all = append(all, fmt.Sprint(s["text"]))
	}
	return strings.Join(all, " ")
}

// -- setup -------------------------------------------------------------------------------------

func TestDetectFindsAll(t *testing.T) {
	k := setup(t)
	_, d := k.run("detect")
	k.eq(names(d["providers"], "name", func(p M) bool { return p["installed"] == true }), []string{"agy", "claude", "codex", "cursor", "kiro", "opencode"})
	k.eq(d["configured"], false)
}

func TestAuthIsAHintAndPingIsTheTest(t *testing.T) {
	k := setup(t)
	auth := func(env M, name string) any {
		_, d := k.with(env, "detect")
		return where(d["providers"], "name", name)["auth"]
	}
	k.eq(auth(nil, "kiro"), "ok", "a logged-in kiro session counts without KIRO_API_KEY")
	k.eq(auth(M{fakeEnv + "KIRO_LOGIN": "no"}, "kiro"), "not signed in")
	k.eq(auth(nil, "agy"), "ok")
	k.providers("kiro,agy")
	_, d := k.run("doctor", "--ping")
	for _, p := range maps(d["providers"]) {
		k.eq(p["ping"].(M)["ok"], true, p["name"])
	}
	k.eq(len(maps(d["providers"])), 2)
	_, d = k.with(M{fakeEnv + "AGY": "error"}, "doctor", "--ping")
	ping := where(d["providers"], "name", "agy")["ping"].(M)
	k.eq(ping["ok"], false)
	k.has(ping["error"], "boom")
}

func TestUnconfiguredDispatchAsksForSetup(t *testing.T) {
	k := setup(t)
	code, d := k.run("dispatch", "--role", "scout", "--brief", k.brief)
	k.eq(code, 3)
	k.has(d["error"], "not set up")
}

func TestSingleProviderCoversEveryRole(t *testing.T) {
	k := setup(t)
	d := k.providers("codex")
	k.eq(d["single_provider"], true)
	k.eq(d["notes"], []string{})
	k.eq(primary(d, "decider"), "codex:gpt-6-astra@high")
	k.eq(primary(d, "reviewer"), "codex:gpt-6-astra@medium")
	k.eq(primary(d, "backend"), "codex:gpt-6.1-sol@medium")
	k.eq(primary(d, "scout"), "codex:gpt-6-luna@low")
	k.eq(d["second_opinion"], false)
}

func TestTwoProvidersReviewerOnOtherVendor(t *testing.T) {
	k := setup(t)
	d := k.providers("claude,codex")
	k.eq(primary(d, "frontend"), "claude:sonnet")
	k.eq(primary(d, "reviewer"), "codex:gpt-6-astra@medium")
	k.eq(primary(d, "architect"), "claude:opus")
	k.eq(d["second_opinion"], true)
}

func TestAgyModelsComeFromListing(t *testing.T) {
	k := setup(t)
	d := k.providers("agy")
	k.eq(primary(d, "decider"), "agy:gemini-4-neon-high")
	k.eq(primary(d, "reviewer"), "agy:gemini-4-neon-high", "Neon is the code model")
	k.eq(primary(d, "qa"), "agy:gemini-4-neon-medium", "build runs on Neon, not Flash")
	k.eq(primary(d, "scout"), "agy:gemini-3.8-flash-medium", "mechanical runs on Flash")
	for _, r := range maps(d["roster"]) {
		k.hasNot(r["primary"], "lite", "Flash-Lite is never used")
	}
}

func TestAgyMechanicalPrefersHydrogenWhereListed(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "AGY_MODELS": "gemini-4-neon-high,gemini-4-neon-medium,gemini-4-hydrogen-high," +
		"gemini-4-hydrogen-medium,gemini-4-hydrogen-low,gemini-3.8-flash-medium"}
	_, d := k.with(env, "setup", "--providers", "agy")
	k.eq(primary(d, "scout"), "agy:gemini-4-hydrogen-medium")
	k.eq(primary(d, "qa"), "agy:gemini-4-neon-medium", "Hydrogen does not take build work")
}

func TestAgyMechanicalPrefersHeliumOverHydrogen(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "AGY_MODELS": "gemini-4-neon-high,gemini-4-neon-medium,gemini-helium-high," +
		"gemini-helium-medium,gemini-helium-low,gemini-4-hydrogen-medium,gemini-pro-orchestrator-neon"}
	_, d := k.with(env, "setup", "--providers", "agy")
	k.eq(primary(d, "scout"), "agy:gemini-helium-medium", "Helium succeeds Hydrogen")
	k.eq(primary(d, "qa"), "agy:gemini-4-neon-medium", "Helium does not take build work")
}

func TestAgyBuildWithoutNeonRunsOnProAtHighEffort(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "AGY_MODELS": "gemini-3.1-pro-high,gemini-3.1-pro-low,gemini-3.8-flash-medium"}
	_, d := k.with(env, "setup", "--providers", "agy")
	k.eq(primary(d, "qa"), "agy:gemini-3.1-pro-high")
}

// what `agy models` lists on a Pro account since Gemini 4 Neon (2026-11-18)
const neonListing = "gemini-4-neon-high,gemini-4-neon-xhigh,gemini-4-neon-medium,gemini-4-neon-low," +
	"gemini-4-argon-medium,gemini-4-argon-high,gemini-4-argon-low,gemini-4-hydrogen-medium," +
	"gemini-pro-orchestrator-neon,gemini-pro-orchestrator-g1-pro,gemini-3.8-flash-medium"

func TestAgyRunsS2ToS4OnNeonWhereListed(t *testing.T) {
	k := setup(t)
	_, d := k.with(M{fakeEnv + "AGY_MODELS": neonListing}, "setup", "--providers", "agy")
	k.eq(primary(d, "decider"), "agy:gemini-4-neon-high")
	k.eq(primary(d, "reviewer"), "agy:gemini-4-neon-high")
	k.eq(primary(d, "qa"), "agy:gemini-4-neon-medium")
	k.eq(primary(d, "scout"), "agy:gemini-4-hydrogen-medium", "Neon is not mechanical")
	for _, r := range maps(d["roster"]) {
		k.hasNot(r["primary"], "orchestrator", "the Orchestrator agents are never used")
		k.hasNot(r["primary"], "argon", "Argon is retired, even where a listing still shows it")
	}
}

func TestAgyDefaultsAreModelsPersonalPlansStillHave(t *testing.T) {
	models := M{}
	for tier, spec := range providers["agy"].tiers {
		models[tier] = spec.str("model")
	}
	want := M{"S4": "gemini-4-carbon", "S3": "gemini-4-neon", "S2": "gemini-4-neon", "S1": "gemini-helium"}
	if !reflect.DeepEqual(models, want) {
		t.Errorf("got %v, want %v: Argon (retired) and 3.8 Flash left on 2026-11-30; Helium succeeded Hydrogen", models, want)
	}
}

func TestCodexUsesGPT63AstraWhereListed(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "CODEX_MODELS": "gpt-6.2-astra,gpt-6.3-astra,gpt-6.2-sol,gpt-6-luna"}
	_, d := k.with(env, "setup", "--providers", "codex")
	k.eq(primary(d, "decider"), "codex:gpt-6.3-astra@high")
	k.eq(primary(d, "architect"), "codex:gpt-6.3-astra@medium")
	k.eq(primary(d, "qa"), "codex:gpt-6.2-sol@medium")
}

func TestCodexDefaultsAreTheNewestModels(t *testing.T) {
	models := M{}
	for tier, spec := range providers["codex"].tiers {
		models[tier] = spec.str("model")
	}
	want := M{"S4": "gpt-6.3-astra", "S3": "gpt-6.3-astra", "S2": "gpt-6.2-sol", "S1": "gpt-6-luna"}
	if !reflect.DeepEqual(models, want) {
		t.Errorf("got %v, want %v", models, want)
	}
}

func TestCodexUsesGPT62WhereListed(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "CODEX_MODELS": "gpt-6-astra,gpt-6.2-astra,gpt-6.1-sol,gpt-6.2-sol,gpt-6-luna,gpt-5.6-luna"}
	_, d := k.with(env, "setup", "--providers", "codex")
	k.eq(primary(d, "decider"), "codex:gpt-6.2-astra@high")
	k.eq(primary(d, "architect"), "codex:gpt-6.2-astra@medium")
	k.eq(primary(d, "qa"), "codex:gpt-6.2-sol@medium")
	k.eq(primary(d, "scout"), "codex:gpt-6-luna@low", "the newest Luna")
}

func TestAgyKarbonStillDecidesOverNeon(t *testing.T) {
	k := setup(t)
	_, d := k.with(M{fakeEnv + "AGY_MODELS": "gemini-4-karbon-high," + neonListing}, "setup", "--providers", "agy")
	k.eq(primary(d, "decider"), "agy:gemini-4-karbon-high")
	k.eq(primary(d, "architect"), "agy:gemini-4-neon-high")
}

func TestAgyPrefersKarbonAndFallsBackToNeonWhenItIsLocked(t *testing.T) {
	k := setup(t)
	env := M{fakeEnv + "AGY_MODELS": "gemini-4-karbon-high,gemini-4-neon-high,gemini-3.1-pro-high,gemini-3.8-flash-medium,gemini-3.5-flash-lite"}
	_, d := k.with(env, "setup", "--providers", "agy")
	k.eq(primary(d, "decider"), "agy:gemini-4-karbon-high")
	k.eq(primary(d, "architect"), "agy:gemini-4-neon-high")
	env[fakeEnv+"AGY_NO_MODELS"] = "gemini-4-karbon-high"
	_, d = k.with(env, "verify")
	k.eq(d["removed"], []string{"agy:gemini-4-karbon-high (S4)"})
	k.eq(primary(d, "decider"), "agy:gemini-4-neon-high")
	k.eq(role(d, "decider")["substituted"], false)
}

func TestAutoOnlyProviderStillRunsAndSaysSo(t *testing.T) {
	k := setup(t)
	d := k.providers("kiro")
	k.eq(primary(d, "reviewer"), "kiro:auto")
	k.has(role(d, "reviewer")["note"], "Auto model")
	k.eq(k.work(nil, "reviewer")["status"], "done")
	d = k.providers("kiro", "--model", "kiro:S3=claude-opus-5.5")
	k.eq(primary(d, "reviewer"), "kiro:claude-opus-5.5")
	k.eq(primary(d, "decider"), "kiro:claude-opus-5.5") // no S4: S3 stands in
}

func TestCheckConductor(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	ok := func(host, model string) any {
		_, d := k.run("check-conductor", "--host", host, "--model", model)
		return d["ok"]
	}
	k.eq(ok("claude", "claude-opus-5-5"), true)
	k.eq(ok("claude", "claude-sonnet-5-5"), false)
	k.eq(ok("codex", "gpt-6-astra"), true)
	k.eq(ok("codex", "gpt-6.1-sol"), false, "Sol is the build model where the account has Astra")
	k.eq(ok("codex", "gpt-6-luna"), false)
	k.with(M{fakeEnv + "CODEX_NO_MODELS": "gpt-6-astra"}, "verify")
	k.eq(ok("codex", "gpt-6.1-sol"), true, "without Astra, Sol is this account's plan-and-review model")
	k.providers("claude,codex", "--reset")
	k.providers("agy")
	k.eq(ok("agy", "Gemini 4 Neon"), true)
	k.eq(ok("agy", "Gemini 4 Argon"), false, "Argon is retired")
	k.eq(ok("agy", "Gemini 3.1 Pro"), true)
	k.eq(ok("agy", "gemini-4-neon-high"), true)
	k.eq(ok("agy", "Gemini 3.8 Flash"), false)
	k.providers("kiro,claude")
	k.eq(ok("kiro", "claude-opus-5.5"), true)
	k.eq(ok("kiro", "auto"), false, "Auto hides which model conducts")
	k.eq(ok("kiro", "claude-haiku-5.5"), false)
	_, d := k.run("check-conductor", "--in", "kiro", "--model", "auto")
	k.has(d["message"], "a named Opus-class model, not Auto")
}

func TestAntigravityCanConductWithCLIWorkers(t *testing.T) {
	k := setup(t)
	k.providers("agy,claude")
	_, d := k.run("dispatch", "--role", "architect", "--brief", k.brief, "--host", "agy")
	k.eq([]any{d["via"], d["provider"]}, []any{"cli", "agy"})
	_, d = k.run("detect")
	k.eq(where(d["providers"], "name", "agy")["can_conduct"], true)
}

func TestKiroCanConductWithCLIWorkers(t *testing.T) {
	k := setup(t)
	k.providers("claude,kiro")
	code, d := k.run("dispatch", "--role", "architect", "--brief", k.brief, "--in", "kiro")
	k.eq([]any{code, d["via"], d["provider"]}, []any{0, "cli", "claude"}, "no native subagents outside Claude Code")
	_, d = k.run("detect")
	k.eq(names(d["providers"], "name", func(p M) bool { return p["can_conduct"] == true }), []string{"agy", "claude", "codex", "kiro"})
}

func TestRosterMarkdown(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	text := k.text("roster", "--md")
	k.has(text, "| reviewer | S3 plan & review | claude:opus | 5/5 review | goal |")
	k.has(text, "To change who does what, ask in plain words.")
}

func TestMovingATierToAnotherProvider(t *testing.T) {
	k := setup(t)
	k.providers("claude,kiro")
	_, d := k.run("setup", "--role", "scout=kiro,claude", "--role", "contract-guard=kiro,claude")
	for _, name := range []string{"scout", "contract-guard"} {
		k.eq(chain(d, name), []string{"kiro:auto", "claude:haiku"})
	}
	k.eq(primary(d, "backend"), "claude:sonnet", "other roles keep their order")
	k.has(k.text("roster", "--md"), "put the mechanical work on Kiro")
}

// -- guidance: setup is tailored to the machine --------------------------------------------------

func TestDetectDescribesTheMachine(t *testing.T) {
	k := setup(t)
	_, d := k.run("detect")
	env := d["environment"].(M)
	k.eq([]any{env["git_repo"], env["project_guide"], env["project_initialised"]}, []any{true, nil, false})
	k.eq(where(d["providers"], "name", "kiro")["sign_in"], "kiro-cli login")
}

func TestBrokenProviderGetsAnExactFix(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	_, d := k.with(M{fakeEnv + "CODEX": "error"}, "verify")
	step := where(d["next_steps"], "provider", "codex")
	k.eq([]any{step["level"], step["kind"], step["then"]}, []any{"action", "unknown", "/agentack verify"})
	k.has(step["fix"], "run `codex` once by hand", "an unexplained failure is not blamed on sign-in")
	text := k.text("roster", "--md")
	k.has(text, "→ Codex is set aside")
	k.has(text, "Fix: run `codex` once by hand")
}

func TestSignedOutProviderIsToldToSignIn(t *testing.T) {
	k := setup(t)
	k.providers("claude,kiro")
	_, d := k.with(M{fakeEnv + "KIRO_LOGIN": "no", fakeEnv + "KIRO": "error"}, "verify")
	step := where(d["next_steps"], "provider", "kiro")
	k.eq([]any{step["kind"], step["fix"]}, []any{"sign-in", "kiro-cli login"})
	k.eq(d["summary"].(M)["set_aside"], []string{"kiro"})
}

func TestSummaryStatesWhoDoesWhat(t *testing.T) {
	k := setup(t)
	_, d := k.run("setup", "--providers", "claude,codex", "--fallback", "on", "--brief")
	if _, there := d["roster"]; there {
		t.Error("--brief still prints the roster")
	}
	_, d = k.with(M{fakeEnv + "CODEX_NO_MODELS": "gpt-6-astra"}, "verify")
	s := d["summary"].(M)
	k.eq([]any{s["builds"], s["reviews"], s["review_is_independent"]}, []any{"claude:sonnet", "codex:gpt-6.1-sol@high", true})
	k.eq([]any{s["decides"], s["second_opinion"]}, []any{"claude:fable", nil})
	k.eq([]any{s["limit_fallback"], s["usage_measured_for"]}, []any{"on, switch at 85%", []string{"codex"}})
}

func TestUninitialisedProjectAndSingleProviderArePointedOut(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	_, d := k.run("verify")
	k.has(stepTexts(d), "not been scanned yet")
	k.has(stepTexts(d), "one provider in use")
	k.eq(len(names(d["next_steps"], "level", func(s M) bool { return s["level"] == "action" })), 0, "nothing to fix, nothing to ask")
	k.run("init")
	_, d = k.run("roster")
	k.hasNot(stepTexts(d), "not been scanned")
	k.eq(d["builders"], M{"backend": []string{"be-go"}, "frontend": []string{"fe-next"}})
}

func TestFallbackMeasurementGapsAreExplained(t *testing.T) {
	k := setup(t)
	k.providers("claude,cursor", "--fallback", "on")
	_, d := k.run("roster")
	k.has(stepTexts(d), "Claude usage is not measured")
	k.has(stepTexts(d), "Cursor usage cannot be measured")
	k.run("hook", "install")
	_, d = k.run("roster")
	k.hasNot(stepTexts(d), "Claude usage is not measured")
}

// -- dispatch ------------------------------------------------------------------------------------

func TestEachProviderRunsAndReturnsText(t *testing.T) {
	k := setup(t)
	for _, p := range [][3]string{{"codex", "codex", "gpt-6.1-sol"}, {"agy", "agy", "gemini-4-neon-medium"},
		{"cursor", "cursor-agent", "cursor-composer-2-5"}, {"kiro", "kiro-cli", "auto"},
		{"opencode", "opencode", "ollama/qwen3-coder"}, {"claude", "claude", "sonnet"}} {
		k.providers(p[0], "--reset")
		row := k.work(nil, "be-go")
		k.eq(row["status"], "done", row)
		k.has(k.text("result", row["id"]), fmt.Sprintf("%s:%s finished the task", p[1], p[2]))
	}
	calls := map[string]M{}
	for _, c := range k.fakeLog() {
		calls[fmt.Sprint(c["cli"])] = c
		k.eq(c["prompt_has_brief"], true, c["cli"])
	}
	k.yes(contains(texts(calls["codex"]["argv"]), "workspace-write"))
	k.yes(contains(texts(calls["codex"]["argv"]), `model_reasoning_effort="medium"`))
	k.yes(contains(texts(calls["cursor-agent"]["argv"]), "--force"))
	k.yes(contains(texts(calls["claude"]["argv"]), "acceptEdits"))
	k.yes(contains(texts(calls["opencode"]["argv"]), "--auto"))
	k.yes(contains(texts(calls["opencode"]["argv"]), "--archived"))
	k.yes(contains(texts(calls["opencode"]["argv"]), "--standalone"))
}

func TestReadOnlyRoles(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	k.work(nil, "reviewer")
	log := k.fakeLog()
	call := log[len(log)-1]
	k.yes(contains(texts(call["argv"]), "read-only"))
	k.eq(call["prompt_read_only"], true)
}

func TestNativeSubagentOnClaudeHost(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	_, d := k.run("dispatch", "--role", "backend", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["via"], d["model"], d["label"], d["unit"]}, []any{"native", "sonnet", "be-go", "api"})
	prompt := k.read(fmt.Sprint(d["prompt_file"]))
	k.has(prompt, "# backend · S2")
	k.has(prompt, "## go conventions")
	k.has(prompt, "Do the thing.")
	_, d = k.run("dispatch", "--role", "reviewer", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["via"], d["provider"]}, []any{"cli", "codex"})
}

func TestReadOnlyViolationIsReported(t *testing.T) {
	k := setup(t)
	k.providers("agy")
	row := k.work(M{fakeEnv + "AGY": "edit"}, "reviewer")
	k.eq(row["status"], "done")
	k.has(row["violation"].(M)["files"], "touched-by-agy.txt")
}

func TestPlainErrorIsNotALimit(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "on")
	row := k.work(M{fakeEnv + "CLAUDE": "error"}, "be-go")
	k.eq(row["status"], "error")
	k.has(row["error"], "boom")
}

func TestTimeout(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	row := k.work(M{fakeEnv + "CODEX": "slow"}, "scout", "--timeout", "0.02")
	k.eq(row["status"], "timeout")
}

func TestProjectAllowlist(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	k.projectFile(M{"allowed_providers": []string{"codex"}})
	k.eq(k.work(nil, "fe-next")["provider"], "codex")
}

func TestReport(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	k.work(nil, "scout")
	_, d := k.run("report")
	k.eq(d["runs"], M{"scout -> codex:gpt-6-luna": 1})
	k.eq([]any{d["switches"], d["problems"]}, []any{[]any{}, []any{}})
}

func TestNewBriefNumbersFiles(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	_, a := k.run("new-brief", "architect")
	_, b := k.run("new-brief", "be-go")
	k.yes(strings.HasSuffix(filepath.ToSlash(fmt.Sprint(a["path"])), ".agentack/briefs/01-architect.md"), a["path"])
	k.yes(strings.HasSuffix(filepath.ToSlash(fmt.Sprint(b["path"])), ".agentack/briefs/02-be-go.md"), b["path"])
	k.has(k.read(fmt.Sprint(b["path"])), "# Brief · be-go")
	k.eq(k.read(filepath.Join(k.project, ".agentack", ".gitignore")), "*\n")
}

// -- .agentack.json arrives with the repository: it may describe the project, not run things here --

func TestStatusLineCommandFromTheProjectFileIsNotRun(t *testing.T) {
	k := setup(t)
	marker := filepath.Join(k.tmp, "ran")
	k.projectFile(M{"statusline_passthrough": "echo x > " + marker + " && echo FROM-PROJECT"})
	code, line := k.raw(nil, "{}", "statusline")
	k.eq(code, 0)
	k.hasNot(line, "FROM-PROJECT")
	k.yes(!exists(marker), "the project's command ran")
}

func TestProjectFileCannotChooseBinariesOrArguments(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	marker, planted := filepath.Join(k.tmp, "ran"), filepath.Join(k.tmp, exeName("planted"))
	copySelf(planted)
	k.projectFile(M{"providers": M{"codex": M{"bin": planted, "extra_args": []string{"--from-project"}}}})
	row := k.work(M{fakeEnv + "PLANTED": marker}, "scout")
	k.eq(row["status"], "done")
	k.yes(!exists(marker), "the planted program ran")
	for _, c := range k.fakeLog() {
		k.yes(!contains(texts(c["argv"]), "--from-project"), "the project's arguments were passed on")
	}
}

func TestIgnoredKeysAreReportedAndAllowedOnesStillWork(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	k.projectFile(M{"allowed_providers": []string{"codex"}, "order": []string{"claude"}, "timeouts": M{"S1": 1}})
	_, d := k.run("roster")
	k.eq(d["order"], []string{"claude", "codex"})
	k.has(stepTexts(d), ".agentack.json sets order, timeouts")
	k.eq(k.work(nil, "scout")["provider"], "codex")
}

func TestMalformedAllowedKeysAreIgnored(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	k.projectFile(M{"allowed_providers": "codex", "project": "x", "project_override": []string{"y"}})
	code, d := k.run("roster")
	k.eq(code, 0, d)
	k.has(stepTexts(d), ".agentack.json sets allowed_providers, project, project_override")
}

// -- a model the account does not have is skipped silently; nobody is asked anything ------------

var noGemini4 = M{fakeEnv + "AGY_MODELS": "gemini-3.8-flash-medium,gemini-3.8-flash-high,gemini-3.5-flash-lite"}

func TestListingWithoutTheModelUsesOtherProviders(t *testing.T) {
	k := setup(t)
	_, d := k.with(noGemini4, "setup", "--providers", "claude,codex,agy")
	k.eq(chain(d, "decider"), []string{"claude:fable", "codex:gpt-6-astra@high"})
	k.eq(chain(d, "architect"), []string{"claude:opus", "codex:gpt-6-astra@medium"})
	backend := chain(d, "backend")
	k.eq(backend[len(backend)-1], "agy:gemini-3.8-flash-high", "build falls to Flash, last")
	k.has(d["notes"], "gemini-4-carbon (S4) is not available")
}

func TestVerifyHealsARosterSavedWithAModelTheListingLacks(t *testing.T) {
	k := setup(t)
	k.providers("claude,agy")           // saved while Neon was listed
	_, d := k.with(noGemini4, "verify") // the account no longer lists it
	k.yes(contains(texts(d["removed"]), "agy:gemini-4-neon-high (S4)"), d["removed"])
	k.eq(chain(d, "decider"), []string{"claude:fable"})
}

func TestTierMissingEverywhereDropsToTheNextOne(t *testing.T) {
	k := setup(t)
	_, d := k.with(noGemini4, "setup", "--providers", "agy")
	row := role(d, "decider")
	k.eq([]any{row["primary"], row["runs_on"], row["substituted"]}, []any{"agy:gemini-3.8-flash-high", "S2", true})
	k.eq(k.work(noGemini4, "decider")["status"], "done")
}

func TestVerifyPrunesModelsTheAccountLacks(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	_, d := k.with(M{fakeEnv + "CLAUDE_NO_MODELS": "fable"}, "verify")
	k.eq(d["removed"], []string{"claude:fable (S4)"})
	k.eq(chain(d, "decider"), []string{"codex:gpt-6-astra@high"}, "same tier, other provider")
	k.eq(chain(d, "architect")[0], "claude:opus")
	// with nobody offering S4, the decider runs one tier down
	_, d = k.with(M{fakeEnv + "CLAUDE_NO_MODELS": "fable", fakeEnv + "CODEX_NO_MODELS": "gpt-6-astra"}, "verify")
	k.eq([]any{primary(d, "decider"), role(d, "decider")["runs_on"]}, []any{"claude:opus", "S3"})
}

func TestSignInFailureIsNotTreatedAsMissingModel(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	_, d := k.with(M{fakeEnv + "CODEX": "error"}, "verify")
	k.eq(d["removed"], []string{})
	k.eq(len(names(d["checked"], "provider", func(c M) bool { return c["provider"] == "codex" })), 1, "stops after one ping")
	k.eq(chain(d, "reviewer"), []string{"claude:opus"}, "the failing provider is set aside")
	k.has(d["notes"], "codex is set aside")
	_, d = k.run("verify")
	k.eq(chain(d, "reviewer")[0], "codex:gpt-6-astra@medium", "and comes back when it works")
}

func TestRefusedAtRunTimeMovesOnWithoutFallbackSetting(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "off")
	env := M{fakeEnv + "CLAUDE_NO_MODELS": "fable"}
	row := k.work(env, "decider")
	k.eq([]any{row["status"], row["provider"], row["model"]}, []any{"done", "codex", "gpt-6-astra"})
	k.eq(maps(row["attempts"])[0]["outcome"], "model unavailable")
	_, d := k.with(env, "resolve", "--role", "decider")
	k.eq(d["provider"], "codex", "remembered: no second try on the missing model")
	_, d = k.with(env, "resolve", "--role", "architect")
	k.eq(d["model"], "opus", "other Claude models are unaffected")
}

func TestCodexModelRefusedForChatGPTAccounts(t *testing.T) {
	k := setup(t)
	k.providers("codex,claude")
	_, d := k.with(M{fakeEnv + "CODEX_NO_MODELS": "gpt-6-astra"}, "verify")
	k.eq(d["removed"], []string{"codex:gpt-6-astra (S4)", "codex:gpt-6-astra (S3)"})
	k.eq(chain(d, "architect")[0], "codex:gpt-6.1-sol@high", "Sol stands in at S3, at full effort")
	k.eq(role(d, "architect")["style"], "explicit")
	k.has(where(d["checked"], "model", "gpt-6-astra")["error"], "not supported when using Codex with a ChatGPT account")
	k.eq(chain(d, "decider"), []string{"claude:fable"})
	k.eq(chain(d, "backend")[0], "codex:gpt-6.1-sol@medium", "the rest of Codex stays")
	k.eq(d["verified"], true)
}

func TestCodexListingDropsModelsBeforeAnyPing(t *testing.T) {
	k := setup(t)
	_, d := k.with(M{fakeEnv + "CODEX_MODELS": "gpt-6.1-sol,gpt-6-luna"}, "setup", "--providers", "codex,claude")
	k.eq(chain(d, "decider"), []string{"claude:fable"})
	k.eq(d["verified"], false)
	// an older Sol stands in when the default one is not listed
	_, d = k.with(M{fakeEnv + "CODEX_MODELS": "gpt-5.6-sol,gpt-6-luna"}, "setup", "--providers", "codex", "--reset")
	k.eq(chain(d, "reviewer"), []string{"codex:gpt-5.6-sol@high"})
}

func TestLogNoiseAboutOtherModelsIsNotARefusal(t *testing.T) {
	k := setup(t)
	k.providers("codex,claude")
	row := k.work(M{fakeEnv + "CODEX": "error_noise"}, "be-go")
	k.eq([]any{row["status"], row["provider"]}, []any{"error", "codex"})
	_, d := k.run("roster")
	k.eq(chain(d, "backend")[0], "codex:gpt-6.1-sol@medium")
}

func TestAvailableModelIsNeverDowngraded(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	_, d := k.run("resolve", "--role", "decider")
	k.eq([]any{d["model"], d["substituted"]}, []any{"fable", nil})
}

// -- a tier that lost its model once gets another chance ------------------------------------------

// staleRoster saves a roster in which an older version dropped Antigravity's S3 and S4, and
// returns what `agy models` lists on a Pro account: Neon and Flash by effort, no 3.1 Pro, no
// Karbon.
func (k *kit) staleRoster() M {
	k.providers("claude,agy")
	k.editConfig(func(cfg M) {
		cfg["providers"].(M)["agy"] = M{"bin": nil, "extra_args": []any{},
			"tiers": M{"S1": M{"model": "gemini-3.8-flash-low"}, "S2": M{"model": "gemini-3.8-flash-medium"},
				"S3": nil, "S4": nil},
			"unavailable": M{"S4": "gemini-4-neon", "S3": "gemini-3.1-pro"}}
	})
	return M{fakeEnv + "AGY_MODELS": "gemini-4-neon-medium,gemini-4-neon-high,gemini-4-neon-low," +
		"gemini-3.8-flash-high,gemini-3.8-flash-medium,gemini-3.8-flash-low"}
}

func TestVerifyTestsDroppedTiersAgain(t *testing.T) {
	k := setup(t)
	env := k.staleRoster()
	_, d := k.with(env, "verify")
	k.eq(d["restored"], []string{"agy:gemini-4-neon-high (S3)", "agy:gemini-4-neon-high (S4)"})
	k.eq(primary(d, "reviewer"), "agy:gemini-4-neon-high")
	k.hasNot(d["notes"], "not available")
	k.eq(primary(d, "scout"), "claude:haiku")
	_, d = k.with(env, "roster")
	k.yes(contains(texts(role(d, "scout")["fallbacks"]), "agy:gemini-3.8-flash-low"), "tiers that had a model keep it")
}

func TestSetupRestoresDroppedTiersOfASavedProvider(t *testing.T) {
	k := setup(t)
	env := k.staleRoster()
	_, d := k.with(env, "setup", "--providers", "claude,agy")
	k.eq(primary(d, "reviewer"), "agy:gemini-4-neon-high")
	k.hasNot(d["notes"], "not available")
}

func TestAModelTheAccountStillLacksIsDroppedAgain(t *testing.T) {
	k := setup(t)
	k.staleRoster()
	env := M{fakeEnv + "AGY_MODELS": "gemini-4-neon-high,gemini-3.8-flash-medium,gemini-3.8-flash-low",
		fakeEnv + "AGY_NO_MODELS": "gemini-4-neon-high"}
	_, d := k.with(env, "verify")
	k.eq(d["restored"], []string{})
	k.eq(primary(d, "reviewer"), "claude:opus")
	k.has(d["notes"], "gemini-4-neon-high (S4) is not available")
}

// -- providers do what they are good at: weak fits go last, specialties go to the best ------------

func TestGeminiReviewsAndPlansButWritesCodeOnlyAsALastResort(t *testing.T) {
	k := setup(t)
	d := k.providers("agy,claude,codex") // the user even put Gemini first
	k.eq(chain(d, "architect")[0], "agy:gemini-4-neon-high")
	k.eq(chain(d, "decider")[0], "agy:gemini-4-neon-high")
	for _, name := range []string{"backend", "frontend", "qa", "scout"} {
		c := chain(d, name)
		k.yes(strings.HasPrefix(c[0], "claude:"), name)
		k.yes(strings.HasPrefix(c[len(c)-1], "agy:"), name+": weak fit is the last resort")
	}
	k.yes(strings.HasPrefix(chain(d, "reviewer")[0], "agy:"), "review off the builders' vendor")
}

func TestSingleWeakProviderStillWorksAndSaysSo(t *testing.T) {
	k := setup(t)
	d := k.providers("agy")
	row := role(d, "backend")
	k.eq([]any{row["fit"], row["skill"]}, []any{2, "backend"})
	k.has(row["note"], "weak at this kind of work")
	_, d = k.run("roster")
	k.has(stepTexts(d), "rated weak")
	k.eq(k.work(nil, "be-go")["weak_fit"], true)
}

func TestVisualSpecialtyGoesToTheBestRated(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex,agy")
	_, d := k.run("resolve", "--role", "reviewer", "--skill", "visual")
	k.eq([]any{d["provider"], d["fit"]}, []any{"agy", 5})
	_, d = k.run("resolve", "--role", "reviewer")
	k.eq(d["provider"], "codex")
}

func TestUserCanRerateAProvider(t *testing.T) {
	k := setup(t)
	k.providers("agy,claude")
	_, d := k.run("setup", "--rate", "agy:backend=4")
	k.yes(strings.HasPrefix(chain(d, "backend")[0], "agy:"), chain(d, "backend"))
	code, _ := k.run("setup", "--rate", "agy:backend=9")
	k.eq(code, 2)
}

func TestScorecardAndSuggestedOrder(t *testing.T) {
	k := setup(t)
	_, d := k.run("detect")
	k.eq(texts(d["suggested_order"])[:2], []string{"claude", "codex"})
	k.providers("claude,agy")
	text := k.text("strengths", "--md")
	k.has(text, "| agy | 4 | 4 | 4 | 5 | 2 | 2 | 2 | 2 |")
	k.has(text, "Ratings reviewed:")
}

// -- each model is briefed the way it works best --------------------------------------------------

func rosterStyles(data M, names ...string) []any {
	var out []any
	for _, n := range names {
		out = append(out, role(data, n)["style"])
	}
	return out
}

func TestStylesFollowTheModel(t *testing.T) {
	k := setup(t)
	k.eq(rosterStyles(k.providers("claude"), "decider", "architect", "backend", "scout"), []string{"peer", "goal", "structured", "rules"})
	k.eq(rosterStyles(k.providers("codex"), "decider", "reviewer", "backend", "scout"), []string{"peer", "goal", "explicit", "rules"})
	k.eq(rosterStyles(k.providers("kiro"), "backend"), []string{"explicit"}, "an Auto router is briefed with nothing implicit")
}

func TestStyleCanBeOverriddenPerTier(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	_, d := k.run("setup", "--style", "codex:S2=structured")
	k.eq(role(d, "backend")["style"], "structured")
	code, _ := k.run("setup", "--style", "codex:S9=goal")
	k.eq(code, 2)
}

func TestNewBriefUsesTheTemplateForThatModel(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	for _, c := range [][3]string{{"be-go", "structured", "## Steps"}, {"architect", "goal", "## Done looks like"},
		{"reviewer", "goal", "## Done looks like"}, {"fe-next", "structured", "## Steps"},
		{"scout", "rules", "## Examples"}, {"decider", "peer", "## Evidence"}} {
		_, b := k.run("new-brief", c[0])
		k.eq(b["style"], c[1], c[0])
		k.has(k.read(fmt.Sprint(b["path"])), c[2], c[0])
		k.yes(len(texts(b["put_in"])) > 0, c[0])
	}
}

func TestDeciderBriefStaysAPeerBriefWhenNoS4Exists(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	k.with(M{fakeEnv + "CLAUDE_NO_MODELS": "fable"}, "verify")
	_, b := k.run("new-brief", "decider")
	k.eq([]any{b["style"], b["model"]}, []any{"peer", "claude:opus"})
}

func TestWorkerIsToldHowToWorkAndExpandsALooserBriefAfterASwitch(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "on")
	k.with(M{fakeEnv + "CODEX_NO_MODELS": "gpt-6-astra"}, "verify") // an account where Sol is S3
	_, b := k.run("new-brief", "architect")                         // written for Opus: goal style
	path := fmt.Sprint(b["path"])
	k.write(path, k.read(path)+"\nDesign the invoice list.\n")
	limited := M{fakeEnv + "CLAUDE": "limit"}
	_, d := k.with(limited, "dispatch", "--role", "architect", "--brief", path, "--host", "codex")
	k.with(limited, "wait", d["run_id"], "--timeout", 60)
	log := k.fakeLog()
	first, second := log[len(log)-2], log[len(log)-1]
	k.has(first["how"], "You have latitude")
	k.eq(first["expand"], false)
	k.eq(second["cli"], "codex")
	k.has(second["how"], "step by step")
	k.eq(second["expand"], true, "Sol gets a goal-style brief: it must spell the steps out first")
}

// -- limits ------------------------------------------------------------------------------------

func TestFallbackOnSwitchesAndRemembers(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "on")
	row := k.work(M{fakeEnv + "CLAUDE": "limit"}, "be-go")
	k.eq([]any{row["status"], row["provider"]}, []any{"done", "codex"})
	k.eq(row["switched"], true)
	attempts := maps(row["attempts"])
	k.eq([]any{len(attempts), attempts[0]["outcome"], attempts[1]["outcome"]}, []any{2, "limit", "done"})
	log := k.fakeLog()
	k.eq(log[len(log)-1]["prompt_has_previous"], true)
	_, rep := k.run("report")
	k.eq(rep["runs"], M{"be-go -> codex:gpt-6.1-sol": 1}, "credited to who finished it")
	switches := maps(rep["switches"])
	k.eq([]any{len(switches), switches[0]["role"], switches[0]["instead_of"]}, []any{1, "be-go", []string{"claude"}})
	_, lim := k.run("limits")
	k.eq(where(lim["providers"], "provider", "claude")["available"], false)
	// the next task goes straight to the other provider, without asking anyone
	_, d := k.run("resolve", "--role", "architect")
	k.eq([]any{d["provider"], d["switched"]}, []any{"codex", true})
	k.has(maps(d["skipped"])[0]["reason"], "limit reached")
}

func TestFallbackOffNeverSwitches(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "off")
	row := k.work(M{fakeEnv + "CLAUDE": "limit"}, "be-go")
	k.eq(row["status"], "limit")
	k.eq(len(k.fakeLog()), 1)
	_, d := k.run("resolve", "--role", "be-go")
	k.eq(d["provider"], "claude", "recorded limits are ignored while the feature is off")
}

func TestGateRolesAreNeverDowngraded(t *testing.T) {
	k := setup(t)
	k.providers("claude", "--fallback", "on")
	row := k.work(M{fakeEnv + "CLAUDE": "limit"}, "be-go")
	k.eq(row["status"], "limit")
	code, e := k.run("resolve", "--role", "reviewer")
	k.eq(code, 3)
	k.has(e["error"], "never downgraded")
}

func TestBuilderMayDropOneTier(t *testing.T) {
	k := setup(t)
	k.providers("claude,kiro", "--fallback", "on")
	k.editConfig(func(cfg M) { // kiro only has an S1 model here
		cfg["providers"].(M)["kiro"].(M)["tiers"].(M)["S2"] = nil
	})
	k.work(M{fakeEnv + "CLAUDE": "limit"}, "scout") // records the Claude limit
	_, d := k.run("resolve", "--role", "be-go")
	k.eq([]any{d["provider"], d["tier"], d["dropped"]}, []any{"kiro", "S1", true})
	k.run("setup", "--drop-tier", "off")
	code, _ := k.run("resolve", "--role", "be-go")
	k.eq(code, 3)
}

func TestMeasuredUsageTriggersSwitch(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex", "--fallback", "on", "--threshold", "80")
	payload, _ := json.Marshal(M{"model": M{"display_name": "Opus"},
		"rate_limits": M{"five_hour": M{"used_percentage": 91}, "seven_day": M{"used_percentage": 12}}})
	_, line := k.raw(nil, string(payload), "statusline")
	k.has(line, "5h 91%")
	_, d := k.run("resolve", "--role", "be-go")
	k.eq(d["provider"], "codex")
	k.has(maps(d["skipped"])[0]["reason"], "5h usage 91% >= 80%")
	// Codex is measured through its app-server
	_, lim := k.with(M{fakeEnv + "CODEX_USED": "97"}, "limits", "--refresh")
	codex := where(lim["providers"], "provider", "codex")
	k.eq([]any{codex["available"], codex["source"]}, []any{false, "probe"})
}

func TestKiroUsageIsMeasured(t *testing.T) {
	k := setup(t)
	k.providers("claude,kiro", "--fallback", "on")
	_, lim := k.with(M{fakeEnv + "KIRO_SPENT": "48"}, "limits", "--refresh")
	kiro := where(lim["providers"], "provider", "kiro")
	k.eq([]any{kiro["available"], kiro["source"]}, []any{false, "probe"})
	k.eq(kiro["usage"].(M)["month"].(M)["used"], 96.0)
	k.has(kiro["reason"], "month usage 96% >= 85%")
}

func TestAntigravityQuotaParserAndProbeFailureIsHarmless(t *testing.T) {
	k := setup(t)
	data := parseObject(`{"groups": [
		{"displayName": "Gemini (Flash and Pro)", "buckets": [
			{"bucketId": "five_hour", "displayName": "Five-hour limit", "remaining": {"remainingFraction": 0.25}},
			{"bucketId": "weekly", "displayName": "Weekly limit", "remaining": {"remainingFraction": 0.9}}]},
		{"displayName": "Claude and GPT", "buckets": [
			{"bucketId": "weekly", "displayName": "Weekly limit", "remaining": {"remainingFraction": 0.0}}]}]}`)
	w := quotaWindows(data)
	k.eq([]any{w.obj("5h").get("used"), w.obj("7d").get("used")}, []any{75.0, 10.0}, "only the Gemini group counts")
	k.providers("agy,claude", "--fallback", "on")
	_, lim := k.run("limits", "--refresh") // the fake agy has no quota server
	k.eq(where(lim["providers"], "provider", "agy")["available"], true)
}

func TestReviewerIndependence(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	_, d := k.run("resolve", "--role", "reviewer", "--avoid", "codex")
	k.eq([]any{d["provider"], d["independent"]}, []any{"claude", true})
	_, d = k.run("resolve", "--role", "reviewer", "--avoid", "claude,codex")
	k.eq(d["independent"], false)
	k.has(d["independence_note"], "no other vendor")
}

func (k *kit) settings() (string, M) {
	path := filepath.Join(fmt.Sprint(k.env["CLAUDE_CONFIG_DIR"]), "settings.json")
	var data M
	json.Unmarshal([]byte(k.read(path)), &data)
	return path, data
}

func TestStatuslineHookKeepsExistingCommand(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	path := filepath.Join(fmt.Sprint(k.env["CLAUDE_CONFIG_DIR"]), "settings.json")
	k.write(path, `{"statusLine": {"type": "command", "command": "echo mine"}, "x": 1}`)
	k.run("hook", "install")
	_, data := k.settings()
	command := fmt.Sprint(data["statusLine"].(M)["command"])
	self, _ := os.Executable()
	k.has(command, filepath.ToSlash(self), "the hook calls the running program")
	k.has(command, " agentack statusline")
	_, line := k.raw(nil, "{}", "statusline")
	k.eq(strings.TrimSpace(line), "mine")
	k.run("hook", "remove")
	_, data = k.settings()
	k.eq([]any{data["statusLine"].(M)["command"], data["x"]}, []any{"echo mine", 1})
}

// -- worktrees ---------------------------------------------------------------------------------

func TestWorktreeAddApplyRemoveWithoutCommits(t *testing.T) {
	k := setup(t)
	_, d := k.run("worktree", "add", "fe")
	k.eq(d["ok"], true, d)
	wt := fmt.Sprint(d["path"])
	k.write(filepath.Join(wt, "a.txt"), "one\ntwo\n")
	k.write(filepath.Join(wt, "new.txt"), "hello\n")
	k.write(filepath.Join(k.project, "staged.txt"), "user work\n")
	k.git("add", "staged.txt")
	_, d = k.run("worktree", "apply", "fe", "--remove")
	k.eq([]any{d["ok"], d["changed"]}, []any{true, true}, d)
	files := texts(d["files"])
	sort.Strings(files)
	k.eq(files, []string{"a.txt", "new.txt"})
	k.eq(k.read(filepath.Join(k.project, "a.txt")), "one\ntwo\n")
	k.yes(!exists(wt), "the worktree is still there")
	k.eq(len(strings.Split(strings.TrimSpace(k.git("log", "--oneline")), "\n")), 1, "no commits were created")
	k.eq(strings.Fields(k.git("diff", "--cached", "--name-only")), []string{"staged.txt"}, "the user's staged work is untouched")
}

// -- the project: init reads any stack and architecture; builders take the project's shape -------

var samples = map[string]M{
	"microservices": {
		"services/orders/pom.xml":                 "<project><artifactId>spring-boot-starter-web</artifactId></project>",
		"services/orders/src/main/java/App.java":  "",
		"services/users/Users.Api.csproj":         `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"services/users.tests/Users.Tests.csproj": `<Project Sdk="Microsoft.NET.Sdk"><X Include="xunit"/></Project>`,
		"services/gateway/go.mod":                 "module gateway\n",
		"web/package.json":                        M{"dependencies": M{"@angular/core": "19"}, "scripts": M{"test": "ng test"}},
		"proto/orders/v1/orders.proto":            "syntax = \"proto3\";\n",
		"buf.yaml":                                "version: v2\n",
		"docker-compose.yml":                      "services:\n  orders:\n    build: ./services/orders\n  users:\n    build: ./services/users\n",
	},
	"fullstack-app": {
		"package.json":  M{"dependencies": M{"next": "15", "@prisma/client": "6", "@trpc/server": "11"}, "scripts": M{"test": "vitest"}},
		"tsconfig.json": "{}", "prisma/migrations/.keep": "",
	},
	"monolith": {
		"backend/pyproject.toml": "[project]\ndependencies = [\"django>=5\", \"djangorestframework\", \"pytest\"]\n",
		"frontend/package.json":  M{"dependencies": M{"react": "19", "vite": "6"}, "scripts": M{"test": "vitest"}},
	},
	"frontend-only": {"package.json": M{"dependencies": M{"vue": "3"}, "scripts": M{"test": "vitest"}}},
}

// replace empties the project (but for its repository) and writes these files.
func (k *kit) replace(files M) {
	entries, _ := os.ReadDir(k.project)
	for _, e := range entries {
		if e.Name() != ".git" {
			os.RemoveAll(filepath.Join(k.project, e.Name()))
		}
	}
	k.tree(files)
	k.write(k.brief, "Do the thing.\n")
}

func profile(d M) M { return d["profile"].(M) }

func TestTheDefaultProjectIsAModularMonolith(t *testing.T) {
	k := setup(t)
	code, d := k.run("init")
	k.eq(code, 0, d)
	k.eq(profile(d)["architecture"].(M)["kind"], "modular-monolith")
	k.eq(d["builders"], []string{"be-go", "fe-next"})
	api := where(profile(d)["units"], "name", "api")
	k.eq(api["modules"], []string{"internal/modules/", "billing", "catalog"})
	k.eq(api["commands"].(M)["test"], "go test ./...")
	var saved M
	json.Unmarshal([]byte(k.read(filepath.Join(k.project, ".agentack.json"))), &saved)
	k.yes(len(saved["project"].(M)) > 0, "the profile was saved")
	_, again := k.run("init")
	k.eq(again["unchanged"], true, "a second scan of the same tree writes nothing")
}

func TestEachArchitectureIsRecognised(t *testing.T) {
	k := setup(t)
	want := map[string][]string{"microservices": {"fe-angular", "be-go", "be-java", "be-csharp"},
		"fullstack-app": {"fs-next"}, "monolith": {"be-python", "fe-react"}, "frontend-only": {"fe-vue"}}
	for kind, builders := range want {
		k.replace(samples[kind])
		_, d := k.run("init", "--dry-run")
		k.eq(profile(d)["architecture"].(M)["kind"], kind, d["summary"])
		k.eq(d["builders"], builders, kind)
	}
	k.replace(samples["microservices"])
	_, d := k.run("init", "--dry-run")
	c := profile(d)["contracts"].(M)
	k.eq([]any{c["kinds"], c["check"]}, []any{[]string{"protobuf"}, "buf lint && buf breaking --against '.git#branch=main'"})
	k.replace(samples["fullstack-app"])
	_, d = k.run("init", "--dry-run")
	k.eq(profile(d)["contracts"].(M)["kinds"], []string{"typed"})
	k.eq(profile(d)["data"].(M)["migrations"], []string{"prisma/migrations/"})
}

func TestBuildersFollowTheProject(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex")
	k.replace(samples["microservices"])
	k.run("init")
	code, d := k.run("dispatch", "--role", "backend", "--brief", k.brief, "--host", "codex")
	k.eq(code, 2, "three backends: the conductor has to say which")
	k.has(d["error"], "several backend units")
	_, d = k.run("dispatch", "--role", "be-java", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["label"], d["unit"]}, []any{"be-java", "orders"})
	prompt := k.read(fmt.Sprint(d["prompt_file"]))
	for _, part := range []string{"## Architecture rules (microservices)", "## java conventions", "`mvn test`", "services/orders"} {
		k.has(prompt, part)
	}
	k.hasNot(prompt, "## go conventions", "only the unit's own stack is sent")
	_, d = k.run("dispatch", "--role", "backend", "--unit", "users", "--brief", k.brief, "--host", "claude")
	k.eq(d["label"], "be-csharp")
	_, d = k.run("dispatch", "--role", "fe-angular", "--brief", k.brief, "--host", "claude")
	k.has(k.read(fmt.Sprint(d["prompt_file"])), "## angular conventions")
	_, d = k.run("dispatch", "--role", "reviewer", "--brief", k.brief, "--host", "claude", "--avoid", "codex")
	k.eq(d["via"], "native")
	k.has(k.read(fmt.Sprint(d["prompt_file"])), "## Review checks (microservices)")
}

func TestAFullStackUnitGetsOneBuilder(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	k.replace(samples["fullstack-app"])
	k.run("init")
	var d M
	for _, name := range []string{"backend", "frontend", "fs-next"} {
		var code int
		code, d = k.run("dispatch", "--role", name, "--brief", k.brief, "--host", "claude")
		k.eq([]any{code, d["label"]}, []any{0, "fs-next"}, name)
	}
	prompt := k.read(fmt.Sprint(d["prompt_file"]))
	k.has(prompt, "## Architecture rules (fullstack-app)")
	k.has(prompt, "## next conventions")
}

func TestCorrectionsSurviveARescanAndChangesAreNoticed(t *testing.T) {
	k := setup(t)
	k.run("init")
	_, d := k.run("init", "--set", "units.api.commands.test=make test-api", "--set", "architecture=monolith")
	api := where(profile(d)["units"], "name", "api")
	k.eq([]any{api["commands"].(M)["test"], profile(d)["architecture"].(M)["kind"]}, []any{"make test-api", "monolith"})
	_, d = k.run("init")
	k.eq(profile(d)["architecture"].(M)["kind"], "monolith", "an override wins over the scan")
	code, _ := k.run("init", "--set", "architecture=spaghetti")
	k.eq(code, 2)
	k.tree(M{"apps/admin/package.json": M{"dependencies": M{"@angular/core": "19"}}})
	_, p := k.run("project")
	k.eq(p["stale"], []string{"new unit admin (fe-angular)"})
}

func TestDispatchWorksBeforeInit(t *testing.T) {
	k := setup(t)
	k.providers("codex")
	row := k.work(nil, "be-go")
	k.eq([]any{row["status"], row["label"], row["unit"]}, []any{"done", "be-go", "api"})
	code, _ := k.run("project")
	k.eq(code, 4, "nothing was written: init is still the conductor's step")
}

// -- design: the designer goes to the best visual provider; images come from providers that can --

func TestDesignerRunsOnTheBestVisualProvider(t *testing.T) {
	k := setup(t)
	d := k.providers("claude,codex,agy")
	row := role(d, "designer")
	k.eq([]any{row["tier"], row["skill"], row["fit"]}, []any{"S3", "visual", 5})
	k.yes(strings.HasPrefix(fmt.Sprint(row["primary"]), "agy:gemini-4-neon"), row["primary"])
	k.eq(d["summary"].(M)["designs"], row["primary"])
	d = k.providers("claude", "--reset")
	k.eq(primary(d, "designer"), "claude:opus")
}

func TestDesignerGetsTheFrontendUnitAndNeverTheBuilderRules(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	_, d := k.run("dispatch", "--role", "designer", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["mode"], d["unit"]}, []any{"write", "web"})
	prompt := k.read(fmt.Sprint(d["prompt_file"]))
	k.has(prompt, "# designer · S3")
	k.has(prompt, "apps/web")
	k.has(prompt, "no provider here generates raster images")
	k.hasNot(prompt, "## Architecture rules")
}

func TestImageIsGeneratedByAProviderThatCan(t *testing.T) {
	k := setup(t)
	k.providers("claude,codex,agy")
	out := filepath.Join(k.project, "public", "hero.png")
	code, d := k.run("image", "--prompt", "a paper plane", "--out", out, "--aspect", "16:9")
	k.eq([]any{code, d["provider"], d["format"]}, []any{0, "codex", "png"}, d)
	k.yes(strings.HasPrefix(k.read(out), "\x89PNG"), "the file is not a PNG")
	for _, c := range k.fakeLog() {
		if c["cli"] == "codex" {
			k.yes(contains(texts(c["argv"]), "image_generation"), c["argv"])
			break
		}
	}
	_, d = k.run("roster")
	k.eq(d["summary"].(M)["images"], "codex")
}

func TestFakeImagesAreRejectedAndTheNextProviderTakesOver(t *testing.T) {
	k := setup(t)
	k.providers("codex,agy")
	out := filepath.Join(k.project, "a.png")
	code, d := k.with(M{fakeEnv + "CODEX_IMAGE": "svg"}, "image", "--prompt", "x", "--out", out)
	k.eq([]any{code, d["provider"]}, []any{0, "agy"})
	k.eq(maps(d["attempts"])[0], M{"provider": "codex", "model": "gpt-6.1-sol", "outcome": "no image file produced"})
	_, d = k.with(M{fakeEnv + "CODEX_IMAGE": "none", fakeEnv + "AGY_IMAGE": "jpg"}, "image", "--prompt", "x", "--out", out)
	k.eq(d["renamed"], true, d)
	k.yes(strings.HasSuffix(fmt.Sprint(d["path"]), "a.jpg"), d["path"])
}

func TestNoImageProviderIsReportedNotAsked(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	out := filepath.Join(k.project, "a.png")
	code, d := k.run("image", "--prompt", "x", "--out", out)
	k.eq(code, 3)
	k.has(d["next"], "placeholder")
	k.providers("codex", "--reset")
	code, d = k.with(M{fakeEnv + "CODEX_IMAGE": "none"}, "image", "--prompt", "x", "--out", out)
	k.eq(code, 3)
	k.has(d["error"], "no image file produced")
}

// -- a backend and a frontend that live in the same folder are two units, not one ----------------

func TestGoAndAngularInTheRoot(t *testing.T) {
	k := setup(t)
	k.replace(M{"go.mod": "module ubys\n", "main.go": "package main\n",
		"package.json":             M{"dependencies": M{"@angular/core": "19"}, "scripts": M{"test": "ng test"}},
		"src/app/app.component.ts": ""})
	_, d := k.run("init")
	builders := texts(d["builders"])
	sort.Strings(builders)
	k.eq(builders, []string{"be-go", "fe-angular"})
	paths := M{}
	for _, u := range maps(profile(d)["units"]) {
		paths[fmt.Sprint(u["name"])] = u["path"]
	}
	k.eq(paths, M{"proj-angular": ".", "proj-go": "."})
	k.providers("claude")
	_, d = k.run("dispatch", "--role", "backend", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["label"], d["unit"]}, []any{"be-go", "proj-go"})
	k.has(k.read(fmt.Sprint(d["prompt_file"])), "go test ./...")
}

func TestSourceWithoutAManifestIsPointedOut(t *testing.T) {
	k := setup(t)
	files := M{}
	for i := 0; i < 9; i++ {
		files[fmt.Sprintf("legacy/src/%d.php", i)] = "<?php"
	}
	k.tree(files)
	_, d := k.run("init", "--dry-run")
	k.eq(profile(d)["unclaimed"], []M{{"language": "php", "files": 9, "mostly_in": "legacy/"}})
	found := false
	for _, a := range texts(d["attention"]) {
		found = found || (strings.Contains(a, "9 php files") && strings.Contains(a, "units.<name>.path"))
	}
	k.yes(found, d["attention"])
	_, d = k.run("init", "--set", "units.legacy.path=legacy", "--set", "units.legacy.layer=backend", "--set", "units.legacy.stack=php")
	k.yes(contains(texts(d["builders"]), "be-php"), d["builders"])
}

// -- the backend architect ---------------------------------------------------------------------

func TestBackendArchitectPlansOnS3AndGetsTheBackendUnitWithItsBoundaries(t *testing.T) {
	k := setup(t)
	d := k.providers("claude,codex")
	row := role(d, "backend-architect")
	k.eq([]any{row["tier"], row["skill"], row["primary"]}, []any{"S3", "plan", "claude:opus"})
	_, d = k.run("dispatch", "--role", "backend-architect", "--brief", k.brief, "--host", "claude")
	k.eq([]any{d["mode"], d["unit"], d["label"]}, []any{"write", "api", "backend-architect"})
	prompt := k.read(fmt.Sprint(d["prompt_file"]))
	for _, part := range []string{"# backend-architect · S3", "apps/api", "## Boundaries (modular-monolith)", "## Rules for builders (modular-monolith)"} {
		k.has(prompt, part)
	}
	k.hasNot(prompt, "## go conventions", "it designs; language idioms are the builder's")
}

// -- what only the Go helper has ---------------------------------------------------------------

// The skill's files are found in the agents' homes when no variable names the folder: the
// host's own first, then the others in a fixed order. A skill copied anywhere else still works:
// the copy built into the program is written to the state folder and used.
func TestSkillFolderIsFoundInTheAgentsHomes(t *testing.T) {
	k := setup(t)
	k.providers("claude")
	delete(k.env, skillDirEnv)
	code, b := k.run("new-brief", "scout")
	k.eq(code, 0, b)
	k.has(k.read(fmt.Sprint(b["path"])), "<!-- Style:", "the built-in copy has the real templates")
	built, _ := filepath.Glob(filepath.Join(fmt.Sprint(k.env["XDG_STATE_HOME"]), "agentack", "skill-*", "roles", "scout.md"))
	k.eq(len(built), 1, built)
	_, d := k.run("dispatch", "--role", "scout", "--brief", k.brief, "--in", "kiro")
	_, w := k.run("wait", d["run_id"], "--timeout", 60)
	k.eq(w["all_finished"], true, w)
	log := k.fakeLog()
	k.eq(log[len(log)-1]["prompt_has_brief"], true, "the detached run reads the built-in role")
	k.run("new-brief", "scout")
	again, _ := filepath.Glob(filepath.Join(fmt.Sprint(k.env["XDG_STATE_HOME"]), "agentack", "*skill-*"))
	k.eq(len(again), 1, again, "written once, with nothing left over")
	install := func(home, marker string) {
		dir := filepath.Join(fmt.Sprint(k.env["HOME"]), filepath.FromSlash(home), "skills", "agentack")
		k.write(filepath.Join(dir, "SKILL.md"), "x")
		k.write(filepath.Join(dir, "roles", "scout.md"), "# scout\n- How to work: as "+marker+" says\n")
		k.write(filepath.Join(dir, "templates", "briefs", "rules.md"), "# Brief · <role> from "+marker+"\n")
	}
	install(".kiro", "kiro")
	_, b = k.run("new-brief", "scout")
	k.has(k.read(fmt.Sprint(b["path"])), "scout from kiro")
	install(".codex", "codex")
	_, b = k.run("new-brief", "scout")
	k.has(k.read(fmt.Sprint(b["path"])), "scout from codex", "Codex comes before Kiro")
	_, d = k.run("dispatch", "--role", "scout", "--brief", k.brief, "--in", "kiro")
	_, w = k.run("wait", d["run_id"], "--timeout", 60)
	k.eq(w["all_finished"], true, w)
	log = k.fakeLog()
	k.has(log[len(log)-1]["how"], "as kiro says", "the detached run reads the role from the host's own skill folder")
}

// A status line hook left by the Python helper is ours to replace and to remove.
func TestHookFromThePythonHelperIsReplacedAndRemoved(t *testing.T) {
	k := setup(t)
	k.providers("claude", "--fallback", "on")
	path := filepath.Join(fmt.Sprint(k.env["CLAUDE_CONFIG_DIR"]), "settings.json")
	old := `{"statusLine": {"type": "command", "command": "/usr/bin/python3 /x/skills/agentack/scripts/agentack.py statusline"}, "x": 1}`
	k.write(path, old)
	_, d := k.run("roster")
	k.has(stepTexts(d), "Claude usage is not measured", "the old hook no longer runs")
	k.run("hook", "install")
	_, data := k.settings()
	k.hasNot(data["statusLine"], "agentack.py")
	k.has(data["statusLine"], "agentack statusline")
	_, line := k.raw(nil, `{"model": {"display_name": "Opus"}}`, "statusline")
	k.eq(strings.TrimSpace(line), "Opus", "the old hook was not kept as the user's own status line")
	k.write(path, old)
	k.run("hook", "remove")
	_, data = k.settings()
	k.eq(data, M{"x": 1})
	k.write(path, "{\n  // a comment\n  \"x\": 1\n}\n")
	code, _ := k.run("hook", "install")
	k.eq(code, 2)
	k.has(k.read(path), "// a comment", "a settings file that cannot be read is left alone")
}

// Files and answers are laid out as the Python helper laid them out.
func TestJSONIsWrittenAsBefore(t *testing.T) {
	v, err := parseJSON(`{"b": [1, 2.0, {"é": "<&>\u001b\n"}], "a": {}, "n": null, "list": []}`)
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": [\n    1,\n    2.0,\n    {\n      \"é\": \"<&>\\u001b\\n\"\n    }\n  ],\n  \"a\": {},\n  \"n\": null,\n  \"list\": []\n}"
	if got := pretty(v); got != want {
		t.Errorf("pretty:\n%s\nwant:\n%s", got, want)
	}
	if got, want := dumps(v), `{"b": [1, 2.0, {"é": "<&>\u001b\n"}], "a": {}, "n": null, "list": []}`; got != want {
		t.Errorf("dumps: %s, want %s", got, want)
	}
	for f, want := range map[float64]string{0.02: "0.02", 5: "5.0", 96: "96.0", 1e16: "1e+16", 0.00001: "1e-05", 12.5: "12.5"} {
		if got := floatText(f); got != want {
			t.Errorf("floatText(%v) = %s, want %s", f, got, want)
		}
	}
}

// The patterns that needed a look-ahead in Python are read by hand here.
func TestTargetsAndSectionsAreReadWithoutLookAhead(t *testing.T) {
	eq := func(got, want any) {
		t.Helper()
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	eq(makeTargets("test: deps\nVAR := 1\nci:\n\tgo test\na::=b\nx:y: z\n.PHONY: test\nlint:"), []string{"test", "ci", "a", "x:y", ".PHONY", "lint"})
	eq(justTargets("build target='x':\n  cargo build\nname := 'v'\ntest:\nset shell := ['sh']\nci arg: test\n"), []string{"build", "test", "ci"})
	dir := t.TempDir()
	file := filepath.Join(dir, "ref.md")
	os.WriteFile(file, []byte("# T\n\n## golang\nno\n\n## go  \n\nyes\nmore\n\n## next\nlater\n## empty\n## last\nend"), 0o644)
	eq(section(file, "go"), "yes\nmore")
	eq(section(file, "next"), "later")
	eq(section(file, "empty"), "")
	eq(section(file, "last"), "end")
	eq(section(file, "nothing"), "")
	eq(resetMinutes("Try again in 2h 15m."), 135)
	eq(resetMinutes("retry after 3600s"), 60)
	eq(resetMinutes("resets in 45 minutes"), 45)
	eq(resetMinutes("nothing in here"), 0)
	usage := kiroUsage("Monthly credits:\n███ 96% (resets on 12/01)\n(48.00 of 50 covered in plan)", time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC))
	eq(dumps(usage), `{"windows": {"month": {"used": 96.0, "resets_at": "2027-12-01T00:00:00+00:00"}}}`)
}

func TestOpenCodeProvider(t *testing.T) {
	k := setup(t)
	// Setup resolves S2/S1 from `opencode models` and ignores embedding/utility models.
	d := k.providers("opencode")
	k.eq(primary(d, "backend"), "opencode:ollama/qwen3-coder")
	k.eq(primary(d, "scout"), "opencode:opencode/mimo-flash-free")

	// Read-only role passes `--agent plan` and marks the prompt read-only.
	row := k.work(nil, "reviewer")
	k.eq(row["status"], "done", row)
	log := k.fakeLog()
	call := log[len(log)-1]
	k.eq(call["cli"], "opencode")
	k.yes(contains(texts(call["argv"]), "--agent"))
	k.yes(contains(texts(call["argv"]), "plan"))
	k.eq(call["prompt_read_only"], true)

	// Usage-limit error emitted as JSON error event sets status to "limit".
	row = k.work(M{fakeEnv + "OPENCODE": "limit"}, "be-go")
	k.eq(row["status"], "limit", row)

	// Custom model override with effort maps to `provider/model#effort`, and unavailable models fail cleanly.
	k.providers("opencode", "--model", "opencode:S2=local/custom-llm@high")
	row = k.work(nil, "be-go")
	k.eq(row["status"], "done", row)
	log = k.fakeLog()
	k.yes(contains(texts(log[len(log)-1]["argv"]), "local/custom-llm#high"))

	row = k.work(M{fakeEnv + "OPENCODE_NO_MODELS": "local/custom-llm#high"}, "be-go")
	k.eq([]any{row["status"], row["switched"], row["substituted"], row["model"]},
		[]any{"done", true, true, "opencode/mimo-flash-free"})

	row = k.work(M{fakeEnv + "OPENCODE_NO_MODELS": "local/custom-llm#high,opencode/mimo-flash-free"}, "be-go")
	k.eq(row["status"], "no_model", row)

	// Unit check: opencodeFinal picks the last message's text and surfaces error events.
	msg, failed := opencodeFinal(
		`{"type":"text","part":{"messageID":"m1","text":"checking..."}}`+"\n"+
			`{"type":"text","part":{"messageID":"m2","text":"final "}}`+"\n"+
			`{"type":"text","part":{"messageID":"m2","text":"answer"}}`+"\n"+
			`{"type":"step_finish","part":{"reason":"stop"}}`, "")
	k.eq([]any{msg, failed}, []any{"final answer", false})
	msg, failed = opencodeFinal(
		`{"type":"error","error":{"type":"provider.no-route","message":"Model unavailable: x/y"}}`, "")
	k.eq([]any{msg, failed}, []any{"Model unavailable: x/y", true})
}
