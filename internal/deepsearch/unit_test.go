package deepsearch

// Checks of the parts that a whole run does not pin down: how JSON is printed, how a topic
// becomes a folder name, where the skill's own files are found.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestJSONKeepsItsOrderAndStaysReadable(t *testing.T) {
	text := `{"zeta": 1, "alpha": {"b": null, "a": [1.5, 2, "x"]}, "text": "<ş & \"quoted\">\n", "since": 0.0, "none": [], "empty": {}}`
	value, err := parseJSON(text)
	if err != nil {
		t.Fatal(err)
	}
	want := `{
  "zeta": 1,
  "alpha": {
    "b": null,
    "a": [
      1.5,
      2,
      "x"
    ]
  },
  "text": "<ş & \"quoted\">\n",
  "since": 0.0,
  "none": [],
  "empty": {}
}`
	if got := toJSON(value); got != want {
		t.Errorf("printed as:\n%s", got)
	}
	if got := inline(value); got != text {
		t.Errorf("on one line: %s", got)
	}
	if got := toJSON(obj("list", []string{}, "agents", []*dict{}, "nobody", (*dict)(nil), "big", 1765372800.25)); got !=
		"{\n  \"list\": [],\n  \"agents\": [],\n  \"nobody\": null,\n  \"big\": 1765372800.25\n}" {
		t.Errorf("printed as:\n%s", got)
	}
	if parseObject(`{"a": 1} trailing`) != nil || parseObject(`[1]`) != nil {
		t.Error("only one JSON object counts as one")
	}
}

func TestATopicBecomesAPlainFolderName(t *testing.T) {
	for topic, want := range map[string]string{
		"Türkiye'de güneş enerjisi yatırımı":  "turkiye-de-gunes-enerjisi-yatirimi",
		"  İstanbul & Iğdır: ﬁyat ½ ™ ① Ǆ  ":  "istanbul-igdir-fiyat-12-tm-1-dz",
		"Straße — naïve café":                 "strasse-naive-cafe",
		"日本語":                                 "research",
		strings.Repeat("abcdefgh ", 10) + "x": "abcdefgh-abcdefgh-abcdefgh-abcdefgh-abcdefgh-abc",
	} {
		if got := slugify(topic); got != want {
			t.Errorf("%q became %q, want %q", topic, got, want)
		}
	}
}

func TestAnAnswerIsStrippedToTheDocument(t *testing.T) {
	for text, want := range map[string]string{
		"```markdown\n# Title\nBody\n```":              "# Title\nBody",
		"Research done, writing now.\n\n# Title\nBody": "# Title\nBody",
		"Intro\n## Part\nx\n# Title\nBody":             "Intro\n## Part\nx\n# Title\nBody",
		"No heading at all":                            "No heading at all",
	} {
		if got := stripFence(text); got != want {
			t.Errorf("%q became %q, want %q", text, got, want)
		}
	}
}

func TestVerdictsAreReadWhateverSurroundsThem(t *testing.T) {
	run := t.TempDir()
	os.MkdirAll(filepath.Join(run, "reviews"), 0o755)
	os.WriteFile(filepath.Join(run, "reviews", "reviewer-1.md"), []byte("**VERDICT researcher-1 — Accept**\r\n"+
		"- verdict: researcher-2: revise.\nKarar VERDICT researcher-3: accept\nVERDICT researcher-4: accepted\n"), 0o644)
	os.WriteFile(filepath.Join(run, "reviews", "reviewer-2.md"), []byte("VERDICT researcher-1: revise\nVERDICT researcher-2: accept\n"), 0o644)
	researchers := []string{"researcher-1", "researcher-2", "researcher-3", "researcher-4"}
	one := verdicts(run, []string{"reviewer-1"}, researchers)
	if got := inline(one); got != `{"researcher-1": "accept", "researcher-2": "revise", "researcher-3": "revise", "researcher-4": "revise"}` {
		t.Errorf("one reviewer: %s (a line that does not start with the verdict, or says another word, is no ruling)", got)
	}
	both := verdicts(run, []string{"reviewer-1", "reviewer-2", "reviewer-9"}, researchers[:2])
	if got := inline(both); got != `{"researcher-1": "revise", "researcher-2": "revise"}` {
		t.Errorf("two reviewers: %s (one asking for a revision is enough)", got)
	}
	if got := verdicts(run, []string{"reviewer-9"}, researchers); len(got.names()) != 0 {
		t.Errorf("no review was written, yet: %s", inline(got))
	}
}

func TestRolesComeFromTheNamedFolderTheInstalledSkillOrTheBinary(t *testing.T) {
	home := t.TempDir()
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"DEEPSEARCH_SKILL_DIR", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "KIRO_HOME"} {
		t.Setenv(name, "")
	}
	built, err := roleText("reviewer")
	if err != nil || !strings.HasPrefix(built, "# Reviewer") {
		t.Fatalf("nothing is installed, so the copy in the binary is used: %q, %v", built, err)
	}
	put := func(dir, text string) {
		os.MkdirAll(filepath.Join(dir, "roles"), 0o755)
		os.WriteFile(filepath.Join(dir, "roles", "reviewer.md"), []byte(text), 0o644)
	}
	put(filepath.Join(home, ".kiro", "skills", "deepsearch"), "# Kiro's copy\r\n")
	if got, _ := roleText("reviewer"); got != "# Kiro's copy" {
		t.Errorf("an installed copy is used: %q", got)
	}
	codex := filepath.Join(home, "elsewhere")
	t.Setenv("CODEX_HOME", codex)
	put(filepath.Join(codex, "skills", "deepsearch"), "# Codex's copy\n")
	if got, _ := roleText("reviewer"); got != "# Codex's copy" {
		t.Errorf("the agents are looked at in the installer's order, and CODEX_HOME counts: %q", got)
	}
	named := filepath.Join(home, "named")
	t.Setenv("DEEPSEARCH_SKILL_DIR", named)
	if _, err := roleText("reviewer"); err == nil || !strings.Contains(err.Error(), "DEEPSEARCH_SKILL_DIR") {
		t.Errorf("a named folder without the file is an error that says so, got %v", err)
	}
	put(named, "# Named\n")
	if got, _ := roleText("reviewer"); got != "# Named" {
		t.Errorf("the named folder wins: %q", got)
	}
}

func TestAProjectMayNotSendRunsOutsideItself(t *testing.T) {
	for folder, out := range map[string]bool{"research": false, "docs/research": false, "../up": true, "a/../../b": true, "/abs": true} {
		if outside(folder) != out {
			t.Errorf("outside(%q) is %v", folder, !out)
		}
	}
}
