package installer

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"
)

type machine struct {
	Env
	out, errs *strings.Builder
	home      string
}

func newMachine(t *testing.T, env map[string]string) *machine {
	t.Helper()
	home := t.TempDir()
	download := filepath.Join(t.TempDir(), "skillbook-download")
	if err := os.WriteFile(download, []byte("the binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &machine{out: &strings.Builder{}, errs: &strings.Builder{}, home: home}
	m.Env = Env{
		Skills: fstest.MapFS{
			"alpha/SKILL.md":                 {Data: []byte("---\nname: alpha\ndescription: Does alpha things.\n---\n\nRun \"" + Placeholder + "\" alpha go\n")},
			"alpha/README.md":                {Data: []byte("for people")},
			"alpha/README.tr.md":             {Data: []byte("insanlar için")},
			"alpha/CHANGELOG.md":             {Data: []byte("changes")},
			"alpha/CONTRIBUTING.md":          {Data: []byte("how to help")},
			"alpha/install.hook.sh":          {Data: []byte("echo old")},
			"alpha/references/README.md":     {Data: []byte("a reference the agent reads; see " + Placeholder)},
			"beta/SKILL.md":                  {Data: []byte("---\nname: beta\ndescription: Does beta things.\n---\n")},
			"beta/scripts/beta.py":           {Data: []byte("print('beta')\n")},
			"beta/scripts/core/__init__.py":  {Data: []byte("")},
			"beta/scripts/__pycache__/x.pyc": {Data: []byte("junk")},
			"not-a-skill/notes.txt":          {Data: []byte("no SKILL.md here")},
		},
		Home:       home,
		Getenv:     func(k string) string { return env[k] },
		Executable: download,
		Stdout:     m.out,
		Stderr:     m.errs,
	}
	return m
}

func (m *machine) path(parts ...string) string {
	return filepath.Join(append([]string{m.home}, parts...)...)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInstallCopiesTheSkillAndPointsItAtTheBinary(t *testing.T) {
	m := newMachine(t, nil)
	if code := m.Install([]string{"alpha", "--claude", "--kiro"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	bin := m.BinPath()
	if read(t, bin) != "the binary" {
		t.Error("the binary is copied to a place that stays put")
	}
	for _, agent := range []string{".claude", ".kiro"} {
		dir := m.path(agent, "skills", "alpha")
		skill := read(t, filepath.Join(dir, "SKILL.md"))
		if want := `Run "` + filepath.ToSlash(bin) + `" alpha go`; !strings.Contains(skill, want) {
			t.Errorf("SKILL.md calls the installed binary: want %q in\n%s", want, skill)
		}
		if strings.Contains(skill, `\`) {
			t.Errorf("the path is written with / on every system: %s", skill)
		}
		for _, repoOnly := range []string{"README.md", "README.tr.md", "CHANGELOG.md", "CONTRIBUTING.md", "install.hook.sh"} {
			if exists(filepath.Join(dir, repoOnly)) {
				t.Errorf("%s stays in the repository", repoOnly)
			}
		}
		if got := read(t, filepath.Join(dir, "references", "README.md")); !strings.Contains(got, filepath.ToSlash(bin)) {
			t.Errorf("a README deeper in the skill is part of it: %q", got)
		}
	}
	for _, agent := range []string{".codex", filepath.Join(".gemini", "config")} {
		if exists(m.path(agent, "skills", "alpha")) {
			t.Errorf("%s was not asked for", agent)
		}
	}
	if exists(m.path(".claude", "skills", "beta")) {
		t.Error("beta was not asked for")
	}
}

func TestWithNothingNamedEverySkillGoesToTheAgentsThisMachineHas(t *testing.T) {
	m := newMachine(t, nil)
	os.MkdirAll(m.path(".codex"), 0o755)
	os.MkdirAll(m.path(".gemini", "config"), 0o755)
	if code := m.Install(nil); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	for _, skill := range []string{"alpha", "beta"} {
		for _, dir := range []string{m.path(".codex", "skills", skill), m.path(".gemini", "config", "skills", skill)} {
			if !exists(filepath.Join(dir, "SKILL.md")) {
				t.Errorf("missing %s", dir)
			}
		}
		if exists(m.path(".claude", "skills", skill)) || exists(m.path(".kiro", "skills", skill)) {
			t.Errorf("%s went to an agent this machine does not have", skill)
		}
	}
	if exists(m.path(".codex", "skills", "not-a-skill")) {
		t.Error("a folder without SKILL.md is not a skill")
	}
	beta := m.path(".codex", "skills", "beta", "scripts")
	if !exists(filepath.Join(beta, "core", "__init__.py")) {
		t.Error("files that start with an underscore are part of the skill")
	}
	if exists(filepath.Join(beta, "__pycache__")) {
		t.Error("caches are not")
	}
	if st, err := os.Stat(filepath.Join(beta, "beta.py")); err != nil || (runtime.GOOS != "windows" && st.Mode()&0o100 == 0) {
		t.Error("a helper script can be run")
	}
}

func TestOnAMachineWithNoAgentFolderClaudeCodeIsTheDefault(t *testing.T) {
	m := newMachine(t, nil)
	if code := m.Install([]string{"alpha"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	if !exists(m.path(".claude", "skills", "alpha", "SKILL.md")) {
		t.Error("installed for Claude Code")
	}
	if !strings.Contains(m.out.String(), "No agent folder found") {
		t.Errorf("and said so: %s", m.out)
	}
}

func TestTheAgentsOwnVariablesMoveTheFolders(t *testing.T) {
	custom := t.TempDir()
	m := newMachine(t, map[string]string{"CLAUDE_CONFIG_DIR": filepath.Join(custom, "claude"),
		"CODEX_HOME": filepath.Join(custom, "codex"), "KIRO_HOME": filepath.Join(custom, "kiro"),
		"SKILLBOOK_HOME": filepath.Join(custom, "sb")})
	if code := m.Install([]string{"alpha", "--all"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	for _, dir := range []string{filepath.Join(custom, "claude"), filepath.Join(custom, "codex"), filepath.Join(custom, "kiro"),
		m.path(".gemini", "config")} {
		if !exists(filepath.Join(dir, "skills", "alpha", "SKILL.md")) {
			t.Errorf("missing under %s", dir)
		}
	}
	if !strings.HasPrefix(m.BinPath(), filepath.Join(custom, "sb", "bin")) {
		t.Errorf("SKILLBOOK_HOME moves the binary: %s", m.BinPath())
	}
}

func TestInstallingAgainReplacesTheSkillAndTheBinary(t *testing.T) {
	m := newMachine(t, nil)
	m.Install([]string{"alpha", "--claude"})
	stale := m.path(".claude", "skills", "alpha", "stale.txt")
	os.WriteFile(stale, []byte("from an older version"), 0o644)
	os.WriteFile(m.Executable, []byte("a newer binary"), 0o755)
	if code := m.Install([]string{"alpha", "--claude"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	if exists(stale) {
		t.Error("files of the older version are gone")
	}
	if read(t, m.BinPath()) != "a newer binary" {
		t.Error("the binary is the newer one")
	}
	// run from where it was installed: nothing to copy, nothing to break
	m.Executable = m.BinPath()
	if code := m.Install([]string{"alpha", "--claude"}); code != 0 || read(t, m.BinPath()) != "a newer binary" {
		t.Errorf("the installed binary can install: exit %d, %s", code, m.errs)
	}
}

func TestWhatIsNotASkillIsRefusedBeforeAnythingIsTouched(t *testing.T) {
	for _, bad := range []string{"../alpha", "a/b", ".", "..", "gamma", `alpha\..`, "--gamma", "not-a-skill"} {
		m := newMachine(t, nil)
		keep := m.path(".claude", "skills", "mine", "SKILL.md")
		os.MkdirAll(filepath.Dir(keep), 0o755)
		os.WriteFile(keep, []byte("mine"), 0o644)
		for _, do := range []func([]string) int{m.Install, m.Uninstall} {
			if code := do([]string{"alpha", bad, "--claude"}); code != 2 {
				t.Errorf("%q: exit %d, want 2", bad, code)
			}
		}
		if exists(m.path(".claude", "skills", "alpha")) || !exists(keep) {
			t.Errorf("%q: nothing is installed or removed when a name is wrong", bad)
		}
	}
	m := newMachine(t, nil)
	m.Install([]string{"--alpha"})
	if !strings.Contains(m.errs.String(), "skill names take no dashes") {
		t.Errorf("a skill written as an option gets a hint: %s", m.errs)
	}
}

func TestUninstallRemovesOnlyWhatWasNamed(t *testing.T) {
	m := newMachine(t, nil)
	m.Install([]string{"--all"})
	if code := m.Uninstall([]string{"alpha", "--codex"}); code != 0 {
		t.Fatalf("exit %d: %s", code, m.errs)
	}
	if exists(m.path(".codex", "skills", "alpha")) {
		t.Error("removed from Codex")
	}
	if !exists(m.path(".claude", "skills", "alpha")) || !exists(m.path(".codex", "skills", "beta")) {
		t.Error("and from nowhere else")
	}
	if code := m.Uninstall([]string{"alpha"}); code != 0 {
		t.Fatalf("exit %d: %s", code, m.errs)
	}
	for _, agent := range []string{".claude", ".kiro", filepath.Join(".gemini", "config")} {
		if exists(m.path(agent, "skills", "alpha")) {
			t.Errorf("with no agent named, it is removed from all: %s", agent)
		}
	}
	if !exists(m.path(".claude", "skills", "beta")) {
		t.Error("the other skill stays")
	}
}

func TestListShowsTheSkillsInTheBinary(t *testing.T) {
	m := newMachine(t, nil)
	m.PrintList()
	for _, want := range []string{"alpha", "Does alpha things.", "beta", "skillbook install"} {
		if !strings.Contains(m.out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, m.out)
		}
	}
	if strings.Contains(m.out.String(), "not-a-skill") {
		t.Error("a folder without SKILL.md is not listed")
	}
}

func TestInstallingAgentackRetiresWhatOlderVersionsLeft(t *testing.T) {
	m := newMachine(t, nil)
	skills := m.Skills.(fstest.MapFS)
	skills["agentack/SKILL.md"] = &fstest.MapFile{Data: []byte("---\nname: agentack\ndescription: Conducts.\n---\n")}
	agents := m.path(".claude", "agents")
	os.MkdirAll(agents, 0o755)
	os.WriteFile(filepath.Join(agents, "scout.md"), []byte("role of the agentack workflow"), 0o644)
	os.WriteFile(filepath.Join(agents, "reviewer.md"), []byte("my own reviewer, nothing to do with it"), 0o644)
	os.MkdirAll(m.path(".claude", "skills", "agentack2"), 0o755)
	os.MkdirAll(m.path(".config", "agentack2"), 0o755)
	os.WriteFile(m.path(".config", "agentack2", "config.json"), []byte(`{"roster": 1}`), 0o644)
	if code := m.Install([]string{"agentack", "--claude"}); code != 0 {
		t.Fatalf("exit %d: %s%s", code, m.out, m.errs)
	}
	if exists(filepath.Join(agents, "scout.md")) {
		t.Error("a 0.1 subagent is moved away")
	}
	if backups, _ := filepath.Glob(m.path(".claude", "backups", "agentack-0.1-agents-*", "scout.md")); len(backups) != 1 {
		t.Error("to a backup, not deleted")
	}
	if !exists(filepath.Join(agents, "reviewer.md")) {
		t.Error("a subagent that is not agentack's is left alone")
	}
	if exists(m.path(".claude", "skills", "agentack2")) || exists(m.path(".config", "agentack2")) {
		t.Error("the preview is gone")
	}
	if read(t, m.path(".config", "agentack", "config.json")) != `{"roster": 1}` {
		t.Error("and its roster is kept under the current name")
	}
}
