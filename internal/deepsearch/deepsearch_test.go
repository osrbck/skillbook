package deepsearch

// End-to-end tests with fake provider CLIs. The helper is run as its own process (this test
// binary, started again), so nothing is shared between a test and the code it checks but the
// command line and the files of a run.
//
//	go test ./internal/deepsearch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

const asCLI = fakeEnv + "AS_CLI"

var fakeBin string // a folder with this binary under the names of the four agent CLIs

func TestMain(m *testing.M) {
	if fake := fakeName(); fake != "" {
		os.Exit(fakeCLI(fake, os.Args[1:]))
	}
	if os.Getenv(asCLI) != "" { // started as `skillbook deepsearch …`
		os.Exit(Main(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	}
	dir, err := os.MkdirTemp("", "deepsearch-fakes-")
	if err != nil {
		panic(err)
	}
	fakeBin = dir
	self, _ := os.Executable()
	for _, n := range fakeNames {
		if runtime.GOOS == "windows" {
			n += ".exe"
		}
		if os.Link(self, filepath.Join(dir, n)) != nil {
			data, _ := os.ReadFile(self)
			if err := os.WriteFile(filepath.Join(dir, n), data, 0o755); err != nil {
				panic(err)
			}
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// -- helpers -----------------------------------------------------------------------------------

type (
	object = map[string]any
	list   = []any
)

type kit struct {
	*testing.T
	tmp, work, home string
	env             map[string]string
}

// setup gives a test its own folders and an environment in which only the fake CLIs exist:
// no real agent CLI of this machine can leak in, and nothing touches the real home folder.
func setup(t *testing.T, clis bool) *kit {
	t.Helper()
	t.Parallel()
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{T: t, tmp: tmp, work: filepath.Join(tmp, "work"), home: filepath.Join(tmp, "home")}
	scratch, empty := filepath.Join(tmp, "tmp"), filepath.Join(tmp, "empty")
	for _, d := range []string{k.work, k.home, scratch, empty} {
		os.MkdirAll(d, 0o755)
	}
	skill, _ := filepath.Abs(filepath.Join("..", "..", "skills", "deepsearch"))
	path := empty
	if clis {
		path = fakeBin
	}
	k.env = map[string]string{
		"PATH": path, "HOME": k.home, "USERPROFILE": k.home, "TMPDIR": scratch, "TEMP": scratch, "TMP": scratch,
		"XDG_CONFIG_HOME": filepath.Join(k.home, ".config"), "CLAUDE_CONFIG_DIR": filepath.Join(k.home, ".claude"),
		"CODEX_HOME": filepath.Join(k.home, ".codex"), "KIRO_HOME": filepath.Join(k.home, ".kiro"),
		"DEEPSEARCH_SKILL_DIR": skill, fakeEnv + "LOG": filepath.Join(tmp, "fake.log"),
		"DEEPSEARCH_OFFLINE": "1", // no test opens a real link
		asCLI:                "1",
	}
	for _, keep := range []string{"SystemRoot", "ComSpec", "PATHEXT", "SYSTEMDRIVE"} { // Windows cannot start a program without these
		if v := os.Getenv(keep); v != "" {
			k.env[keep] = v
		}
	}
	return k
}

// with is the test's environment plus extra; an empty value takes the variable away.
func (k *kit) with(extra map[string]string) []string {
	var env []string
	for key, v := range k.env {
		if _, replaced := extra[key]; !replaced {
			env = append(env, key+"="+v)
		}
	}
	for key, v := range extra {
		if v != "" {
			env = append(env, key+"="+v)
		}
	}
	return env
}

// raw runs the helper and returns its exit code and what it printed.
func (k *kit) raw(env map[string]string, args ...string) (int, string) {
	k.Helper()
	self, _ := os.Executable()
	cmd := exec.Command(self, append([]string{"deepsearch"}, args...)...)
	cmd.Dir, cmd.Env = k.work, k.with(env)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		k.Fatalf("cannot run %v: %v", args, err)
	}
	if stderr.Len() > 0 {
		k.Logf("stderr of %v: %s", args, stderr.String())
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

// cliEnv runs the helper with extra environment and reads its JSON.
func (k *kit) cliEnv(env map[string]string, args ...string) (int, object) {
	k.Helper()
	code, out := k.raw(env, args...)
	var data object
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		k.Fatalf("not JSON (exit %d) from %v: %s", code, args, out)
	}
	return code, data
}

func (k *kit) cli(args ...string) (int, object) {
	k.Helper()
	return k.cliEnv(nil, args...)
}

// calls lists what the fake CLIs were asked, in order, filtered by key, value pairs.
func (k *kit) calls(match ...string) []object {
	rows := []object{}
	data, _ := os.ReadFile(k.env[fakeEnv+"LOG"])
next:
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var row object
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		for i := 0; i+1 < len(match); i += 2 {
			if row[match[i]] != match[i+1] {
				continue next
			}
		}
		rows = append(rows, row)
	}
	return rows
}

// agentCalls are the calls that carried an agent's assignment (not a ping or a listing).
func (k *kit) agentCalls() []object {
	rows := []object{}
	for _, c := range k.calls() {
		if c["agent"] != "" {
			rows = append(rows, c)
		}
	}
	return rows
}

func (k *kit) start(env map[string]string, degree, topic string, extra ...string) (string, object) {
	k.Helper()
	code, d := k.cliEnv(env, append([]string{"start", "--degree", degree, "--topic", topic}, extra...)...)
	if code != 0 {
		k.Fatalf("start failed: %v", d)
	}
	return d["run"].(string), d
}

var blank = regexp.MustCompile(`\[\[.*?\]\]`)

// fill writes something into every [[…]] of the plan.
func (k *kit) fill(run string) {
	k.Helper()
	plan := filepath.Join(run, "plan.md")
	k.write(plan, blank.ReplaceAllString(k.read(plan), "filled in"))
}

// drive advances and waits until the helper asks for a reflection or the final document, or
// hands work to the caller; it returns every answer of `advance`.
func (k *kit) drive(run string, env map[string]string) []object {
	k.Helper()
	answers := []object{}
	for i := 0; i < 12; i++ {
		code, d := k.cliEnv(env, "advance", "--run", run)
		if code != 0 {
			k.Fatalf("advance failed: %v", d)
		}
		answers = append(answers, d)
		if d["stage"] == "reflect" || d["stage"] == "done" || d["write"] != nil || len(items(d["yours"])) > 0 {
			return answers
		}
		if _, w := k.cliEnv(env, "wait", "--run", run, "--timeout", "60"); w["finished"] != true {
			k.Fatalf("the stage did not finish: %v", w)
		}
	}
	k.Fatalf("the run did not finish: %v", answers[len(answers)-1])
	return nil
}

func (k *kit) read(path ...string) string {
	k.Helper()
	data, err := os.ReadFile(filepath.Join(path...))
	if err != nil {
		k.Fatal(err)
	}
	return string(data)
}

func (k *kit) write(path, text string) {
	k.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		k.Fatal(err)
	}
}

func (k *kit) prompt(run, agent, stage string) string {
	k.Helper()
	return k.read(run, ".work", "runs", agent+"."+stage, "prompt.md")
}

func (k *kit) eq(got, want any, why ...any) {
	k.Helper()
	if !reflect.DeepEqual(got, want) {
		k.Errorf("got %v, want %v %v", got, want, why)
	}
}

func (k *kit) has(text, part string) {
	k.Helper()
	if !strings.Contains(text, part) {
		k.Errorf("%q is missing in:\n%s", part, text)
	}
}

func (k *kit) hasNot(text, part string) {
	k.Helper()
	if strings.Contains(text, part) {
		k.Errorf("%q should not be in:\n%s", part, text)
	}
}

func (k *kit) same(a, b string) {
	k.Helper()
	ra, _ := filepath.EvalSymlinks(a)
	rb, _ := filepath.EvalSymlinks(b)
	if ra == "" || ra != rb {
		k.Errorf("%s and %s are not the same folder", a, b)
	}
}

// items reads a JSON list of objects.
func items(v any) []object {
	rows := []object{}
	l, _ := v.(list)
	for _, item := range l {
		if row, ok := item.(object); ok {
			rows = append(rows, row)
		}
	}
	return rows
}

// col is one field of every row; where gives key, prefix pairs a row has to match.
func col(rows []object, field string, where ...string) []any {
	values := []any{}
next:
	for _, row := range rows {
		for i := 0; i+1 < len(where); i += 2 {
			if s, _ := row[where[i]].(string); !strings.HasPrefix(s, where[i+1]) {
				continue next
			}
		}
		values = append(values, row[field])
	}
	return values
}

// set is the distinct values, sorted.
func set(values []any) []string {
	seen, found := map[string]bool{}, []string{}
	for _, v := range values {
		if s, _ := v.(string); !seen[s] {
			seen[s] = true
			found = append(found, s)
		}
	}
	sort.Strings(found)
	return found
}

func at(d object, path ...string) any {
	var v any = d
	for _, key := range path {
		m, _ := v.(object)
		v = m[key]
	}
	return v
}

func teamOf(d object, degree string) []object { return items(at(d, "degrees", degree, "team")) }

func tiersOf(d object, provider string) object {
	for _, p := range items(d["providers"]) {
		if p["name"] == provider || p["provider"] == provider {
			t, _ := p["tiers"].(object)
			return t
		}
	}
	return nil
}

func names(list []string) []any {
	out := []any{}
	for _, s := range list {
		out = append(out, s)
	}
	return out
}

func stagesOf(calls []object) []string {
	found := []string{}
	for _, c := range calls {
		found = append(found, c["stage"].(string))
	}
	sort.Strings(found)
	return found
}

const (
	nobody   = "none" // nobody is sent back by the first review
	notes200 = "Established and reviewed. "
)

var noRevise = map[string]string{fakeEnv + "REVISE": nobody}

// -- the roster ---------------------------------------------------------------------------------

func TestDefaultTeamsGrowWithTheDegreeAndReviewersStayOnTop(t *testing.T) {
	k := setup(t, true)
	code, d := k.cli("roster")
	k.eq(code, 0)
	for degree, want := range map[string][2]float64{"low": {3, 1}, "medium": {5, 2}, "hard": {6, 3}} {
		k.eq(at(d, "degrees", degree, "agents"), want[0], degree)
		k.eq(at(d, "degrees", degree, "cycles"), want[1], degree)
	}
	for degree, tier := range map[string]string{"low": "fast", "medium": "deep", "hard": "top"} {
		k.eq(set(col(teamOf(d, degree), "tier", "agent", "researcher")), []string{tier}, degree)
		k.eq(set(append(col(teamOf(d, degree), "tier", "agent", "reviewer"), col(teamOf(d, degree), "tier", "agent", "panel")...)), []string{"top"}, degree)
	}
	k.eq(col(teamOf(d, "hard")[:3], "provider"), names([]string{"claude", "codex", "agy"}), "researchers are spread")
	k.eq(col(teamOf(d, "low"), "tier", "agent", "writer-1"), []any{}, "at low the caller writes")
	k.eq(col(teamOf(d, "medium"), "tier", "agent", "writer-1"), []any{"deep"})
	k.eq(col(teamOf(d, "hard"), "tier", "agent", "writer-1"), []any{"top"})
	k.has(strings.Join(set(d["notes"].(list)), " "), "No setup was saved")
}

func TestModelsComeFromEachCLIListing(t *testing.T) {
	k := setup(t, true)
	_, d := k.cli("detect")
	k.eq(tiersOf(d, "claude")["top"], object{"model": "fable", "effort": "high"})
	k.eq(tiersOf(d, "codex")["deep"], object{"model": "gpt-6-astra", "effort": "medium"})
	k.eq(tiersOf(d, "agy")["top"], object{"model": "gemini-4-argon-high"}, "the slug carries the effort")
	k.eq(tiersOf(d, "agy")["deep"], object{"model": "gemini-4-argon-medium"})
	k.eq(tiersOf(d, "agy")["fast"], object{"model": "gemini-3.8-flash-high"}, "never a lite model")
	k.eq(at(tiersOf(d, "kiro"), "top", "model"), "claude-opus-5.5", "newest version, not a preview")
	k.eq(at(tiersOf(d, "kiro"), "fast", "model"), "claude-sonnet-5.5")
}

func TestAgyPrefersNeonWhereListed(t *testing.T) {
	k := setup(t, true)
	_, d := k.cliEnv(map[string]string{fakeEnv + "AGY_MODELS": "gemini-4-neon-high,gemini-4-neon-medium,gemini-4-argon-high," +
		"gemini-4-argon-medium,gemini-pro-orchestrator-neon,gemini-3.8-flash-high"}, "detect")
	k.eq(tiersOf(d, "agy")["top"], object{"model": "gemini-4-neon-high"})
	k.eq(tiersOf(d, "agy")["deep"], object{"model": "gemini-4-neon-medium"}, "never an Orchestrator agent")
}

func TestNewestCodexAndGemini4ModelsWin(t *testing.T) {
	k := setup(t, true)
	_, d := k.cliEnv(map[string]string{
		fakeEnv + "CODEX_MODELS": "gpt-6-astra,gpt-6.2-astra,gpt-6.1-sol,gpt-6.2-sol,gpt-6-luna",
		fakeEnv + "AGY_MODELS": "gemini-4-carbon-high,gemini-4-neon-high,gemini-4-neon-medium," +
			"gemini-4-hydrogen-high,gemini-4-hydrogen-low,gemini-pro-orchestrator-argon"}, "detect")
	k.eq(at(tiersOf(d, "codex"), "top", "model"), "gpt-6.2-astra")
	k.eq(at(tiersOf(d, "codex"), "fast", "model"), "gpt-6.2-sol")
	k.eq(tiersOf(d, "agy"), object{"top": object{"model": "gemini-4-carbon-high"}, "deep": object{"model": "gemini-4-neon-medium"},
		"fast": object{"model": "gemini-4-hydrogen-high"}}, "Hydrogen once Flash is gone")
}

func TestAMissingModelIsDroppedAndASmallerOneStandsInWithFullEffort(t *testing.T) {
	k := setup(t, true)
	_, d := k.cliEnv(map[string]string{fakeEnv + "CODEX_MODELS": "gpt-6.1-sol,gpt-6-luna"}, "detect")
	codex := items(d["providers"])[1]
	k.eq(codex["name"], "codex")
	k.eq(at(codex, "tiers", "top"), nil)
	k.eq(codex["unavailable"], object{"top": "gpt-6.2-astra"})
	k.eq(at(codex, "tiers", "deep"), object{"model": "gpt-6.1-sol", "effort": "high"})
}

func TestReviewerIsTheFirstProvidersTopModelAndThePanelAnotherVendor(t *testing.T) {
	entry := func(name string) *dict {
		p := providerOf(name)
		return obj("tiers", obj("top", p.spec("top"), "deep", p.spec("deep"), "fast", p.spec("fast")))
	}
	cfg := &config{dict: defaults(), project: obj()}
	cfg.set("providers", obj("claude", entry("claude"), "codex", entry("codex"),
		"kiro", obj("tiers", obj("top", obj("model", "claude-opus-5.5")))))
	cfg.set("order", []string{"claude", "kiro", "codex"})
	cfg.sub("degrees").sub("hard").set("researchers", 1).set("panel", 2)
	got := []string{}
	for _, a := range team(cfg, "hard", 0) {
		got = append(got, a.str("agent")+" "+dicts(a.get("chain"))[0].str("provider"))
	}
	want := []string{"researcher-1 claude", "reviewer-1 claude", "panel-1 codex", "panel-2 kiro", "writer-1 claude"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v: Kiro's Opus is the same vendor as Claude's, so Codex sits on the panel first", got, want)
	}
	if v := vendor("kiro", "claude-opus-5.5"); v != "anthropic" {
		t.Errorf("a reseller's model keeps its vendor, got %s", v)
	}
}

func TestSetupSavesAndChangesModelsRolesAndDegrees(t *testing.T) {
	k := setup(t, true)
	code, d := k.cli("setup", "--providers", "codex,claude", "--model", "codex:top=my-model@xhigh",
		"--role", "reviewer=claude", "--degree", "hard:researchers=5,panel=2", "--timeout", "top=60")
	k.eq(code, 0, d)
	k.eq(at(d, "degrees", "hard", "agents"), 9.0)
	k.eq(set(col(teamOf(d, "low"), "provider", "agent", "reviewer-1")), []string{"claude"})
	var saved object
	json.Unmarshal([]byte(k.read(k.home, ".config", "deepsearch", "config.json")), &saved)
	k.eq(saved["order"], list{"codex", "claude"})
	k.eq(at(saved, "providers", "codex", "tiers", "top"), object{"model": "my-model", "effort": "xhigh"})
	k.eq(at(saved, "timeouts", "top"), 60.0)
	_, d = k.cli("setup", "--degree", "low:researchers=3") // a later call keeps the rest
	k.eq(at(d, "degrees", "low", "agents"), 4.0)
	k.eq(at(d, "degrees", "hard", "agents"), 9.0)
	k.eq(at(items(d["providers"])[0], "tiers", "top", "model"), "my-model")
	_, table := k.raw(nil, "roster", "--md")
	k.has(table, "| hard | 9 |")
	k.has(table, "ask in plain words")
}

func TestSetupRefusesWhatItDoesNotUnderstand(t *testing.T) {
	k := setup(t, true)
	for _, bad := range [][]string{{"--providers", "cursor"}, {"--model", "codex:huge=x"}, {"--role", "editor=claude"},
		{"--degree", "hard:researchers=99"}, {"--degree", "hard:tier=mega"}, {"--timeout", "top=0"}} {
		code, d := k.cli(append([]string{"setup"}, bad...)...)
		k.eq(code, 2, bad)
		k.eq(d["ok"], false, bad)
	}
	if _, err := os.Stat(filepath.Join(k.home, ".config", "deepsearch", "config.json")); err == nil {
		t.Error("a refused setup saved a config")
	}
}

// -- a run --------------------------------------------------------------------------------------

func TestStartNeedsADegreeAndOpensARunWithAPlan(t *testing.T) {
	k := setup(t, true)
	code, d := k.cli("start", "--topic", "x")
	k.eq(code, 2)
	k.eq(d["error"], "no-degree")
	k.eq(len(d["degrees"].(object)), 3)
	for _, degree := range degrees {
		k.has(at(d, "degrees", degree).(string), " agents")
	}
	run, _ := k.start(nil, "medium", "Türkiye'de güneş enerjisi yatırımı")
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\d-turkiye-de-gunes-enerjisi-yatirimi$`).MatchString(filepath.Base(run)) {
		t.Errorf("the run is called %s", filepath.Base(run))
	}
	k.same(filepath.Dir(run), filepath.Join(k.work, "research"))
	plan := k.read(run, "plan.md")
	for _, agent := range []string{"researcher-1", "researcher-2", "researcher-3", "reviewer-1"} {
		k.has(plan, "## "+agent+"\nPersona: [[")
	}
	k.hasNot(plan, "panel-1")
	_, again := k.cli("start", "--degree", "medium", "--topic", "Türkiye'de güneş enerjisi yatırımı")
	if !strings.HasSuffix(again["run"].(string), "-2") {
		t.Errorf("a second run on the same day gets its own folder, got %s", again["run"])
	}
}

func TestAdvanceRefusesAPlanThatIsNotFilledIn(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	code, d := k.cli("advance", "--run", run)
	k.eq(code, 2)
	k.eq(d["error"], "plan-not-ready")
	k.eq(len(k.agentCalls()), 0)
}

func TestLowRunResearchesReviewsAndRevisesOnlyWhatWasSentBack(t *testing.T) {
	k := setup(t, true)
	run, started := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, nil)
	last := answers[len(answers)-1]
	k.eq(last["stage"], "write")
	k.eq(last["write"], filepath.Join(run, "report.md"))
	read := []string{}
	for _, p := range last["read"].(list) {
		read = append(read, filepath.Base(p.(string)))
	}
	sort.Strings(read)
	k.eq(read, []string{"researcher-1.md", "researcher-2.md", "reviewer-1.md"})
	k.has(k.read(run, "findings", "researcher-1.md"), "REVISED")
	k.hasNot(k.read(run, "findings", "researcher-2.md"), "REVISED")
	k.hasNot(k.read(run, ".work", "history", "researcher-1.before-revise.md"), "REVISED")
	k.eq(last["last_verdicts"], object{"researcher-1": "revise", "researcher-2": "accept"})
	k.eq(stagesOf(k.agentCalls()), []string{"research", "research", "review", "revise"})
	team := items(started["team"])
	reviewer, _, _ := strings.Cut(team[len(team)-1]["model"].(string), "@")
	k.eq(k.calls("stage", "review")[0]["model"], reviewer, "the reviewer runs on its top model")
	k.eq(set(col(items(last["team"]), "status")), []string{"done"})
	k.has(k.read(run, "log.md"), "review finished: 1 done · verdicts: researcher-1 revise, researcher-2 accept")
	k.has(k.read(run, ".work", "plan.cycle-1.md"), "Hypothesis: filled in") // the plan as it was run
}

func TestAgentsGetWebToolsAndNothingElse(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "hard", "Solid-state batteries", "--researchers", "4")
	k.fill(run)
	k.drive(run, nil)
	k.eq(set(col(k.agentCalls(), "cli")), []string{"agy", "claude", "codex", "kiro-cli"})
	for _, c := range k.calls() {
		words := []string{}
		for _, a := range c["argv"].(list) {
			words = append(words, a.(string))
		}
		argv := strings.Join(words, " ")
		k.hasNot(argv, "dangerously")
		k.hasNot(argv, "--trust-all-tools")
		k.hasNot(argv, "bypass")
		if c["agent"] == "" {
			continue
		}
		switch c["cli"] {
		case "claude":
			k.has(argv, "--tools WebSearch,WebFetch")
		case "codex":
			k.has(argv, "--search exec")
			k.has(argv, "--sandbox read-only")
		case "kiro-cli":
			k.has(argv, "--trust-tools=*web*")
		}
		if dir, _ := filepath.EvalSymlinks(c["cwd"].(string)); dir == k.work {
			t.Error("agents run in an empty folder, not in the user's")
		}
	}
}

func TestHardRunAddsASecondPanelThatSeesTheFirstReview(t *testing.T) {
	k := setup(t, true)
	run, started := k.start(nil, "hard", "Solid-state batteries")
	k.eq(started["agents"], 6.0)
	k.fill(run)
	answers := k.drive(run, map[string]string{fakeEnv + "PANEL_REVISE": "researcher-3"})
	last := answers[len(answers)-1]
	k.eq(stagesOf(k.agentCalls()), []string{"panel", "research", "research", "research", "review", "revise", "revise"})
	panel := k.prompt(run, "panel-1", "panel")
	k.has(panel, "# Second panel")
	k.has(panel, "===== reviewer-1 =====")
	k.has(panel, "REVISED") // the panel judges the research as revised
	again := k.prompt(run, "researcher-3", "revise2")
	k.has(again, "===== panel-1 =====")
	k.hasNot(strings.Split(again, "THE REVIEW YOU ANSWER")[1], "===== reviewer-1 =====")
	k.eq(at(last, "last_verdicts", "researcher-3"), "revise")
	k.eq(last["stage"], "reflect")
	k.eq(last["cycles_left"], 2.0)
	if first, second := k.calls("stage", "review")[0]["cli"], k.calls("stage", "panel")[0]["cli"]; first == second {
		t.Errorf("the panel is another provider than the first reviewer, both ran on %s", first)
	}
}

func TestReflectionConcludesOrOpensAnotherCycleThatBuildsOnTheNotes(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "medium", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, noRevise)
	first := answers[len(answers)-1]
	k.eq(first["stage"], "reflect")
	k.eq(first["cycles_left"], 1.0)
	code, d := k.cli("reflect", "--run", run, "--direction", "deepen", "--reason", "cost data is thin")
	k.eq(code, 2)
	k.eq(d["error"], "no-notes")
	k.write(filepath.Join(run, "notes.md"), "# Notes\n\n## Established\n"+strings.Repeat("The cells last 6000 cycles [3]. ", 12))
	code, _ = k.cli("reflect", "--run", run, "--direction", "sideways", "--reason", "x")
	k.eq(code, 2)
	code, d = k.cli("reflect", "--run", run, "--direction", "deepen", "--reason", "cost data is thin")
	k.eq(code, 0, d)
	added := items(d["added"])
	k.eq(col(added, "agent"), names([]string{"researcher-4", "researcher-5", "reviewer-2"}))
	k.eq(added[2]["tier"], "top")
	_, refused := k.cli("advance", "--run", run)
	k.eq(refused["error"], "plan-not-ready")
	k.has(k.read(run, "plan.md"), "## researcher-4")
	k.fill(run)
	before := len(k.calls())
	answers = k.drive(run, noRevise)
	second := answers[len(answers)-1]
	fresh := []any{}
	for _, c := range k.calls()[before:] {
		if c["agent"] != "" {
			fresh = append(fresh, c["agent"])
		}
	}
	k.eq(set(fresh), []string{"researcher-4", "researcher-5", "reviewer-2", "writer-1"})
	prompt := k.prompt(run, "researcher-4", "research")
	k.has(prompt, "WHAT THE TEAM HAS ESTABLISHED SO FAR")
	k.has(prompt, "The cells last 6000 cycles")
	review := k.prompt(run, "reviewer-2", "review")
	k.has(review, "===== researcher-4 =====")
	k.hasNot(review, "===== researcher-1 =====") // a later reviewer judges its own cycle
	k.eq(second["stage"], "done", "the degree's cycles are used: the writer follows without a reflection")
	k.eq(at(second, "check", "ok"), true, second["check"])
	writer := k.prompt(run, "writer-1", "write")
	for _, needle := range []string{"===== researcher-1 =====", "===== researcher-5 =====", "===== reviewer-2 =====",
		"The cells last 6000 cycles", "reflect: deepen — cost data is thin"} {
		k.has(writer, needle)
	}
	k.eq(len(second["last_verdicts"].(object)), 5)
	code, d = k.cli("reflect", "--run", run, "--direction", "broaden", "--reason", "more")
	k.eq(code, 2)
	k.eq(d["error"], "no-cycle-left")
	log := k.read(run, "log.md")
	k.has(log, "cycle 1 · reflect: deepen — cost data is thin")
	k.has(log, "cycle 2 · research started: researcher-4")
}

func TestConcludingEarlyLeadsToTheFinalDocument(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "medium", "Solid-state batteries")
	k.fill(run)
	k.drive(run, noRevise)
	_, d := k.cli("reflect", "--run", run, "--direction", "conclude", "--reason", "x")
	k.eq(d["error"], "no-notes")
	k.write(filepath.Join(run, "notes.md"), "# Notes\n"+strings.Repeat(notes200, 20))
	code, d := k.cli("reflect", "--run", run, "--direction", "conclude", "--reason", "the question is answered")
	k.eq(code, 0)
	k.eq(d["stage"], "write")
	k.eq(d["writes"], "writer-1")
	answers := k.drive(run, nil)
	last := answers[len(answers)-1]
	k.eq(last["stage"], "done")
	k.eq(last["document"], filepath.Join(run, "report.md"))
	k.has(k.read(run, "report.md"), "([Example](https://example.org))")
	k.eq(k.calls("stage", "write")[0]["model"], "opus", "medium: the writer runs on the deep model")
	_, d = k.cli("advance", "--run", run)
	k.eq(d["stage"], "done", "a finished run stays finished")
	k.has(k.read(run, "log.md"), "final document written and checked")
}

func TestTheReflectionReadsADigestNotTheFullDocuments(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "medium", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, nil)
	last := answers[len(answers)-1]
	k.eq(last["read"], list{filepath.Join(run, "digest.md")})
	k.eq(len(last["full"].(list)), 4)
	digest := k.read(run, "digest.md")
	for _, kept := range []string{"TAKEAWAY-OF-researcher-2", "GAP-OF-researcher-3", "## Hypothesis", "## Overall", "VERDICT researcher-1: revise"} {
		k.has(digest, kept)
	}
	for _, gone := range []string{"CITED-FINDING", "INFERENCE", "[must]"} {
		k.hasNot(digest, gone)
	}
	full := 0
	for _, f := range last["full"].(list) {
		full += len(k.read(f.(string)))
	}
	if float64(len(digest)) >= float64(full)*0.75 {
		t.Errorf("the digest has %d characters of %d", len(digest), full)
	}
}

func TestTheQuestionDecidesHowManyResearchersAndBudgetsBoundThem(t *testing.T) {
	k := setup(t, true)
	run, d := k.start(nil, "medium", "One narrow question", "--researchers", "1")
	k.eq(col(items(d["team"]), "agent"), names([]string{"researcher-1", "reviewer-1", "writer-1"}))
	code, _ := k.cli("start", "--degree", "low", "--topic", "x", "--researchers", "0")
	k.eq(code, 2)
	k.fill(run)
	k.cli("advance", "--run", run)
	prompt := k.prompt(run, "researcher-1", "research")
	k.has(prompt, "About 12 searches and page reads in all")
	k.has(prompt, "Not yours: filled in")
	k.has(prompt, "Sources: filled in")
	k.cli("wait", "--run", run, "--timeout", "60")
}

func TestAFollowUpRunBuildsOnAnEarlierDocument(t *testing.T) {
	k := setup(t, true)
	old, _ := k.start(nil, "low", "Sodium-ion cost")
	k.write(filepath.Join(old, "report.md"), "# Earlier\n\nEARLIER-FINDING: cells cost 60 USD/kWh.\n"+strings.Repeat("More. ", 40))
	run, _ := k.start(nil, "low", "Sodium-ion cost in 2027", "--builds-on", old)
	k.fill(run)
	k.cli("advance", "--run", run)
	prompt := k.prompt(run, "researcher-1", "research")
	k.has(prompt, "EARLIER RESEARCH ON THIS TOPIC")
	k.has(prompt, "EARLIER-FINDING")
	k.cli("wait", "--run", run, "--timeout", "60")
	code, d := k.cli("start", "--degree", "low", "--topic", "x", "--builds-on", filepath.Join(k.tmp, "nowhere"))
	k.eq(code, 2)
	k.eq(d["error"], "no-run")
}

func TestCheckFindsSourcesNobodyOnTheTeamCited(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	k.drive(run, nil)
	code, d := k.cli("check", "--run", run)
	k.eq(code, 2)
	k.eq(d["error"], "no-document")
	k.write(filepath.Join(run, "report.md"), "# Answer\nA claim [1].\n\n[1] Example. https://example.org.\n")
	code, d = k.cli("check", "--run", run)
	k.eq(code, 0)
	k.eq(d["ok"], true)
	k.eq(d["sources"], 1.0)
	k.write(filepath.Join(run, "report.md"), "# Answer\n[1] https://example.org\n[2] https://invented.example.com/paper\n")
	code, d = k.cli("check", "--run", run)
	k.eq(code, 1)
	k.eq(d["unknown_sources"], list{"https://invented.example.com/paper"})
}

func TestNothingToReviseSkipsTheRevision(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, noRevise)
	k.eq(len(k.calls("stage", "revise")), 0)
	skipped := false
	for _, p := range items(answers[len(answers)-1]["passed"]) {
		skipped = skipped || reflect.DeepEqual(p, object{"stage": "revise", "skipped": "nothing was sent back for revision"})
	}
	if !skipped {
		t.Errorf("the revision was not skipped: %v", answers[len(answers)-1]["passed"])
	}
}

func TestAFailingProviderIsReplacedByTheNextOne(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, map[string]string{fakeEnv + "CLAUDE": "limit", fakeEnv + "REVISE": nobody})
	for _, r := range items(answers[len(answers)-1]["team"]) {
		if r["agent"] == "researcher-1" && r["stage"] == "research" {
			k.eq(r["status"], "done")
			k.eq(r["provider"], "codex")
			k.eq(r["attempts"].(list)[0], object{"provider": "claude", "model": "sonnet", "outcome": "limit"})
			return
		}
	}
	t.Error("researcher-1 is not in the team's record")
}

func TestOldCLIsAreAskedAgainWithoutTheNewerFlags(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, map[string]string{fakeEnv + "OLD": "1", fakeEnv + "REVISE": nobody})
	k.eq(set(col(items(answers[len(answers)-1]["team"]), "status")), []string{"done"})
	older := false
	for _, c := range k.calls("cli", "claude") {
		for _, a := range c["argv"].(list) {
			older = older || a == "--disallowedTools"
		}
	}
	if !older {
		t.Error("claude was not asked again with the older flags")
	}
}

func TestTooShortAnAnswerIsNotResearch(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	answers := k.drive(run, map[string]string{fakeEnv + "SHORT": "1"})
	last := answers[len(answers)-1]
	k.eq(last["stage"], "research")
	k.eq(len(items(last["yours"])), 2, "nobody answered: the caller takes the seats")
	k.has(items(last["failed"])[0]["error"].(string), "only 10 characters")
}

func TestLongPromptsReachAntigravityAsAFile(t *testing.T) {
	k := setup(t, true)
	k.cli("setup", "--providers", "agy")
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	plan := filepath.Join(run, "plan.md")
	k.write(plan, k.read(plan)+"\n"+strings.Repeat("x", 40000)+"\n") // lands in the last section
	k.drive(run, noRevise)
	review := k.calls("stage", "review")[0]
	k.eq(review["from_file"], true)
	if review["chars"].(float64) <= 40000 {
		t.Errorf("the reviewer got %v characters", review["chars"])
	}
	if runtime.GOOS != "windows" { // there every prompt is a file: see fitsArgv
		k.eq(k.calls("stage", "research")[0]["from_file"], false)
	}
}

func TestProjectFileShapesThePromptsButCannotTouchTheMachine(t *testing.T) {
	k := setup(t, true)
	code, d := k.cli("init", "--set", "focus=A grid storage startup", "--set", "prefer_sources=peer-reviewed,IEA",
		"--set", "language=Turkish", "--set", "output=docs/research")
	k.eq(code, 0, d)
	k.eq(at(d, "settings", "prefer_sources"), list{"peer-reviewed", "IEA"})
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.same(filepath.Dir(run), filepath.Join(k.work, "docs", "research"))
	k.has(k.read(run, "plan.md"), "Language: Turkish")
	k.fill(run)
	k.cli("advance", "--run", run)
	prompt := k.prompt(run, "researcher-1", "research")
	k.has(prompt, "A grid storage startup")
	k.has(prompt, "Prefer these sources: peer-reviewed, IEA")
	k.has(prompt, "Write in Turkish")
	k.cli("wait", "--run", run, "--timeout", "60")
	k.write(filepath.Join(k.work, ".deepsearch.json"),
		`{"output": "../outside", "providers": {"claude": {"bin": "/tmp/evil"}}, "degrees": {}, "focus": "ok"}`)
	_, d = k.cli("roster")
	k.eq(d["project"], object{"focus": "ok"})
	k.eq(d["output"], filepath.Join(k.work, "research"))
	k.has(strings.Join(set(d["notes"].(list)), " "), "Ignored keys in .deepsearch.json")
	code, _ = k.cli("init", "--set", "bin=/tmp/evil")
	k.eq(code, 2)
}

func TestStatusAndRuns(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	k.drive(run, nil)
	_, d := k.cli("status")
	k.eq(d["run"], run)
	k.eq(d["stage"], "write")
	k.eq(d["document"], nil)
	k.write(filepath.Join(run, "report.md"), "# done\n")
	_, d = k.cli("runs")
	k.eq(d["runs"], list{object{"run": run, "topic": "Solid-state batteries", "degree": "low", "written": true}})
}

// -- links --------------------------------------------------------------------------------------

// site serves one page, /paper; every other address is not there.
func site(t *testing.T) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/paper" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server.URL
}

var online = map[string]string{"DEEPSEARCH_OFFLINE": "", "DEEPSEARCH_ALLOW_LOCAL": "1"}

func TestLinksThatDoNotOpenReachTheReviewerWithoutAModel(t *testing.T) {
	k := setup(t, true)
	base := site(t)
	k.cli("setup", "--providers", "claude", "--model", "claude:fast=sonnet")
	run, _ := k.start(nil, "low", "Solid-state batteries")
	k.fill(run)
	k.drive(run, map[string]string{"DEEPSEARCH_OFFLINE": "", "DEEPSEARCH_ALLOW_LOCAL": "1", fakeEnv + "DEAD_LINK": base + "/gone"})
	var links object
	json.Unmarshal([]byte(k.read(run, ".work", "links.json")), &links)
	k.eq(links[base+"/gone"], "dead")
	review := k.prompt(run, "reviewer-1", "review")
	k.has(review, "LINK CHECK (automatic")
	k.has(review, "- researcher-1: "+base+"/gone")
	k.has(k.prompt(run, "researcher-1", "revise"), "these links of yours did not open")
	k.has(k.read(run, "log.md"), "cited link(s) do not open")
	k.write(filepath.Join(run, "report.md"), "# A\nFine ([P]("+base+"/paper)).\n")
	code, d := k.cliEnv(online, "check", "--run", run)
	k.eq(code, 1)
	k.eq(d["unknown_sources"], list{base + "/paper"}, "nobody on the team cited it")
	k.write(filepath.Join(run, "report.md"), "# A\nBad ([G]("+base+"/gone)).\n")
	code, d = k.cliEnv(online, "check", "--run", run)
	k.eq(code, 1)
	k.eq(d["dead_links"], list{base + "/gone"})
	k.eq(d["unknown_sources"], list{})
}

func TestALinkCheckNeverReachesIntoTheLocalNetwork(t *testing.T) {
	base := site(t)
	t.Setenv("DEEPSEARCH_ALLOW_LOCAL", "")
	if got := linkStatus(base + "/paper"); got != "unverified" {
		t.Errorf("loopback is not checked, got %s", got)
	}
	t.Setenv("DEEPSEARCH_ALLOW_LOCAL", "1")
	if got := linkStatus(base + "/paper"); got != "ok" {
		t.Errorf("a page that is there: %s", got)
	}
	if got := linkStatus(base + "/gone"); got != "dead" {
		t.Errorf("a page that is not there: %s", got)
	}
}

func TestAWriterThatInventsASourceIsCaught(t *testing.T) {
	k := setup(t, true)
	run, _ := k.start(nil, "medium", "Solid-state batteries", "--researchers", "1")
	k.fill(run)
	k.drive(run, noRevise)
	k.write(filepath.Join(run, "notes.md"), "# Notes\n"+strings.Repeat(notes200, 20))
	k.cli("reflect", "--run", run, "--direction", "conclude", "--reason", "answered")
	answers := k.drive(run, map[string]string{fakeEnv + "WRITER_INVENTS": "1"})
	last := answers[len(answers)-1]
	k.eq(last["stage"], "done")
	k.eq(at(last, "check", "unknown_sources"), list{"https://invented.example.com/x"})
	k.has(last["next"].(string), "Fix what `check` reports")
}

// -- verify -------------------------------------------------------------------------------------

func TestVerifyDropsRefusedModelsChecksTheWebAndSaves(t *testing.T) {
	k := setup(t, true)
	code, d := k.cliEnv(map[string]string{fakeEnv + "NOMODEL": "fable", fakeEnv + "AGY_WEB": "no"}, "verify")
	k.eq(code, 0, d)
	by := map[string]object{}
	for _, v := range items(d["verified"]) {
		by[v["provider"].(string)] = v
	}
	k.eq(by["claude"]["dropped"], list{"top: fable"})
	k.eq(by["agy"]["web"], "no web search")
	k.eq(by["codex"]["web"], "ok")
	k.eq(d["saved"], true)
	for _, a := range teamOf(d, "hard") {
		if a["tier"] == "top" && a["provider"] == "claude" {
			t.Errorf("%v runs on a model that was refused", a["agent"])
		}
	}
	k.eq(col(teamOf(d, "low")[:2], "provider"), names([]string{"claude", "codex"}), "agy cannot search: used last")
	k.has(strings.Join(set(d["notes"].(list)), " "), "could not search the web")
	_, d = k.cli("verify", "--no-web") // the account has the model now
	k.eq(items(d["verified"])[0]["restored"], list{"top: fable"})
	k.eq(at(items(d["providers"])[0], "tiers", "top"), object{"model": "fable", "effort": "high"})
}

// -- no CLI at all ------------------------------------------------------------------------------

func TestWithoutAnyCLITheCallerPlaysEveryRole(t *testing.T) {
	k := setup(t, false)
	_, d := k.cli("roster")
	k.has(strings.Join(set(d["notes"].(list)), " "), "No provider CLI was found")
	run, started := k.start(nil, "low", "Solid-state batteries")
	for _, a := range items(started["team"]) {
		k.has(a["runs"].(string), "you")
	}
	k.fill(run)
	_, d = k.cli("advance", "--run", run)
	k.eq(col(items(d["started"]), "agent"), names([]string{"researcher-1", "researcher-2"}))
	if _, err := os.Stat(items(d["started"])[0]["prompt_file"].(string)); err != nil {
		t.Error(err)
	}
	_, d = k.cli("advance", "--run", run)
	k.eq(len(items(d["yours"])), 2, "still waiting for the caller's documents")
	time.Sleep(50 * time.Millisecond) // a document counts when it is newer than the request for it
	for _, y := range items(d["yours"]) {
		k.write(y["save_to"].(string), "# Findings\n"+strings.Repeat("A finding with its source [1]. ", 20))
	}
	_, d = k.cli("advance", "--run", run)
	k.eq(d["stage"], "review")
	k.eq(items(d["started"])[0]["agent"], "reviewer-1")
	time.Sleep(50 * time.Millisecond)
	k.write(items(d["started"])[0]["save_to"].(string), "# Review\n"+strings.Repeat("Fine. ", 60)+"\nVERDICT researcher-1: accept\nVERDICT researcher-2: accept\n")
	_, d = k.cli("advance", "--run", run)
	k.eq(d["stage"], "write")
	code, d := k.cli("setup")
	k.eq(code, 2)
	k.eq(d["error"], "no-provider")
}
