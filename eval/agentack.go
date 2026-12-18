package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/osrbck/skillbook/internal/provider"
)

// The conductor and the reviewer run on each provider's S3 model, as the skill sets them
// (internal/agentack/adapters.go): Opus on Claude, Gemini 4 Neon at high effort on Antigravity.
var s3 = map[string]string{"claude": "opus", "agy": "gemini-4-neon-high"}

type sizingTask struct {
	ID, Task, Lookups, Label, Why string
}

type sizingCases struct {
	Tasks []sizingTask `json:"tasks"`
}

type reviewDiff struct {
	ID, File, Brief, Defect string
	Keywords                []string
}

type reviewCases struct {
	BuilderVendor string       `json:"builder_vendor"`
	Diffs         []reviewDiff `json:"diffs"`
}

// section returns a level-2 section of a markdown file, from its heading to the next one.
func section(text, heading string) (string, error) {
	start := strings.Index(text, "\n"+heading)
	if start < 0 {
		return "", fmt.Errorf("no section %q", heading)
	}
	rest := text[start+1:]
	if end := strings.Index(rest[len(heading):], "\n## "); end >= 0 {
		rest = rest[:len(heading)+end]
	}
	return strings.TrimSpace(rest), nil
}

const sizingHeading = "## 2. Measure, then size"

func sizingPrompt(root string, t sizingTask) (string, error) {
	skill, err := os.ReadFile(filepath.Join(root, "skills", "agentack", "SKILL.md"))
	if err != nil {
		return "", err
	}
	sec, err := section(string(skill), sizingHeading)
	if err != nil {
		return "", err
	}
	ref, err := os.ReadFile(filepath.Join(root, "skills", "agentack", "references", "sizing.md"))
	if err != nil {
		return "", err
	}
	return "You are the conductor of the agentack workflow. Below are your rules for sizing a task (section 2 of " +
		"the skill) and the reference file that section points to.\n\n<skill-section>\n" + sec + "\n</skill-section>\n\n" +
		"<references/sizing.md>\n" + strings.TrimSpace(string(ref)) + "\n</references/sizing.md>\n\n" +
		"Your lookups for this task are already done; their result is given below. Size the task and pick the path.\n\n" +
		"TASK: " + t.Task + "\nLOOKUPS: " + t.Lookups + "\n\n" +
		`Answer with one JSON object and nothing else: {"size":"S|M|L","contract":"none|additive|breaking",` +
		`"risk":"normal|high","path":"Direct|Fast|Standard|Heavy","why":"one short sentence"}` + "\n", nil
}

func reviewPrompt(root, dir string, d reviewDiff) (string, error) {
	role, err := os.ReadFile(filepath.Join(root, "skills", "agentack", "roles", "reviewer.md"))
	if err != nil {
		return "", err
	}
	diff, err := os.ReadFile(filepath.Join(dir, "cases", d.File))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(role)) + "\n\n---\n\n" +
		"Run context: this run has no shell and no repository. The diff below is all you get; judge it from the " +
		"code. There is no plan document and no contract file for this change.\n\n" +
		"BRIEF (what the change must do): " + d.Brief + "\n\nDIFF:\n```diff\n" + string(diff) + "```\n\n" +
		"Answer in the return format of your role.\n", nil
}

type sizingRun struct {
	Task     string  `json:"task"`
	Provider string  `json:"provider"`
	Model    string  `json:"model"`
	Status   string  `json:"status"` // answered, failed, skipped
	Problem  string  `json:"problem,omitempty"`
	Path     string  `json:"path,omitempty"`
	Size     string  `json:"size,omitempty"`
	Contract string  `json:"contract,omitempty"`
	Risk     string  `json:"risk,omitempty"`
	Why      string  `json:"why,omitempty"`
	Seconds  float64 `json:"seconds"`
}

type reviewRun struct {
	Diff     string   `json:"diff"`
	Provider string   `json:"provider"`
	Model    string   `json:"model"`
	Vendor   string   `json:"vendor"` // same or other, relative to the builder
	Status   string   `json:"status"`
	Problem  string   `json:"problem,omitempty"`
	Verdict  string   `json:"verdict,omitempty"`
	Findings []string `json:"findings,omitempty"` // the [blocker], [major] and [minor] lines as written
	Seconds  float64  `json:"seconds"`
}

var (
	verdictRx  = regexp.MustCompile(`(?i)VERDICT\W*(APPROVE|CHANGES[ _]REQUIRED)`)
	severityRx = regexp.MustCompile(`(?i)\[(blocker|major|minor)\]`)
)

func parseSizing(answer string) (sizingRun, bool) {
	var r sizingRun
	start, end := strings.Index(answer, "{"), strings.LastIndex(answer, "}")
	if start < 0 || end < start {
		return r, false
	}
	var data map[string]any
	if json.Unmarshal([]byte(answer[start:end+1]), &data) != nil {
		return r, false
	}
	get := func(k string) string { s, _ := data[k].(string); return strings.TrimSpace(s) }
	r.Path, r.Size, r.Contract, r.Risk, r.Why = get("path"), get("size"), get("contract"), get("risk"), cutRunes(get("why"), 300)
	return r, r.Path != ""
}

// parseReview reads the verdict and the finding lines of a reviewer's answer.
func parseReview(answer string) (verdict string, findings []string) {
	if m := verdictRx.FindStringSubmatch(answer); m != nil {
		verdict = strings.ToUpper(strings.ReplaceAll(m[1], "_", " "))
	}
	for _, ln := range strings.Split(answer, "\n") {
		if severityRx.MatchString(ln) {
			findings = append(findings, cutRunes(strings.TrimSpace(ln), 600))
		}
	}
	return verdict, findings
}

// severity of a finding line: blocker, major or minor.
func severity(line string) string {
	if m := severityRx.FindStringSubmatch(line); m != nil {
		return strings.ToLower(m[1])
	}
	return ""
}

// found: does a blocker or major finding name the seeded defect?
func found(findings []string, keywords []string) bool {
	for _, f := range findings {
		if s := severity(f); s != "blocker" && s != "major" {
			continue
		}
		low := strings.ToLower(f)
		for _, k := range keywords {
			if strings.Contains(low, strings.ToLower(k)) {
				return true
			}
		}
	}
	return false
}

// asker puts one question to a provider's model through the shim, so that it is counted.
type asker struct {
	shims  string // folder of the shim links
	failed map[string]int
}

func (a *asker) ask(host, model, system, prompt string, timeout time.Duration) (string, string, float64) {
	name := map[string]string{"claude": "claude", "agy": "agy", "kiro": "kiro-cli"}[host]
	start := time.Now()
	answer, why := provider.Ask(host, filepath.Join(a.shims, name), model, system, prompt, timeout)
	return answer, why, float64(time.Since(start).Milliseconds()) / 1000
}
