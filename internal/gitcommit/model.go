package gitcommit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Writing a commit plan is small work: a few subjects and which paths go together. It does not
// need the model the user is working with. `run` hands it to the smallest current model of the
// provider the user is already on, through that provider's own CLI, as one question with one
// answer: no tools, no permissions, an empty folder. Everything else is this program.

var (
	hosts    = []string{"claude", "codex", "agy", "kiro"}
	binaries = map[string][]string{"claude": {"claude"}, "codex": {"codex"}, "agy": {"agy"}, "kiro": {"kiro-cli", "kiro"}}
	// Words that mark a provider's small and fast family, best first. The newest version of the
	// first family the account lists is used, so a new release needs no change here.
	small = map[string][]string{"claude": {"haiku"}, "codex": {"luna", "nano", "mini"},
		"agy":  {"flash-lite", "hydrogen", "flash"},
		"kiro": {"haiku", "luna", "flash-lite", "flash", "nano", "mini"}}
	efforts = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

	ansi        = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	unknownFlag = regexp.MustCompile(`(?i)unknown (option|argument|flag)|unexpected argument|unrecogni[sz]ed|invalid option|` +
		`no such option|flag provided but not defined`)
	modelSlug   = regexp.MustCompile(`^[a-z][a-z0-9.]*-[a-z0-9.\-]*\d[a-z0-9.\-]*$`)
	versionIn   = regexp.MustCompile(`\d+(?:\.\d+)*`)
	previewWord = regexp.MustCompile(`(?i)experimental|preview`)
)

const systemPrompt = "You write git commit plans. Answer with one JSON object and nothing else."

func isHost(name string) bool {
	for _, h := range hosts {
		if h == name {
			return true
		}
	}
	return false
}

func detectHost() string {
	has := func(prefix, except string) bool {
		for _, kv := range os.Environ() {
			key, _, _ := strings.Cut(kv, "=")
			if strings.HasPrefix(key, prefix) && key != except {
				return true
			}
		}
		return false
	}
	switch {
	case os.Getenv("CLAUDECODE") != "" || os.Getenv("CLAUDE_CODE_ENTRYPOINT") != "":
		return "claude"
	case has("CODEX_", "CODEX_HOME"):
		return "codex"
	case has("ANTIGRAVITY_", ""):
		return "agy"
	case has("KIRO_", "KIRO_HOME"):
		return "kiro"
	}
	return ""
}

func findCLI(host string) string {
	for _, b := range binaries[host] {
		if p, err := exec.LookPath(b); err == nil {
			return p
		}
	}
	return ""
}

// childEnv: a provider CLI started from inside the same provider must not think it is nested.
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); key != "CLAUDECODE" && key != "CLAUDE_CODE_ENTRYPOINT" {
			env = append(env, kv)
		}
	}
	return env
}

func child(argv []string, stdin *string, dir string, timeout time.Duration) (int, string, string) {
	code, stdout, stderr := execute(argv, dir, childEnv(), stdin, timeout)
	if code == 124 {
		stderr = fmt.Sprintf("no answer within %d seconds", int(timeout.Seconds()))
	}
	return code, stdout, stderr
}

type model struct {
	ID      string
	Rate    *float64
	Preview bool
}

// codexModels asks the Codex app-server which models this login has (one JSON-RPC call over
// stdio).
func codexModels(binary string) []model {
	cmd := exec.Command(binary, "app-server")
	cmd.Env = childEnv()
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil || cmd.Start() != nil {
		return nil
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	for i, method := range []string{"initialize", "model/list"} {
		params := M{}
		if method == "initialize" {
			params = M{"clientInfo": M{"name": "gitcommit", "version": Version}}
		}
		line, _ := json.Marshal(M{"jsonrpc": "2.0", "id": i + 1, "method": method, "params": params})
		if _, err := stdin.Write(append(line, '\n')); err != nil {
			return nil
		}
	}
	found := make(chan []model, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			var msg struct {
				ID     any                        `json:"id"`
				Result map[string]json.RawMessage `json:"result"`
			}
			if json.Unmarshal(scanner.Bytes(), &msg) != nil || msg.ID != float64(2) || msg.Result == nil {
				continue
			}
			var models []model
			for _, value := range msg.Result {
				var items []map[string]any
				if json.Unmarshal(value, &items) != nil {
					continue
				}
				for _, item := range items {
					if hidden, _ := item["hidden"].(bool); hidden {
						continue
					}
					id, _ := item["model"].(string)
					if id == "" {
						id, _ = item["id"].(string)
					}
					if id != "" {
						models = append(models, model{ID: id})
					}
				}
			}
			found <- models
			return
		}
		found <- nil
	}()
	select {
	case models := <-found:
		return models
	case <-time.After(8 * time.Second):
		return nil
	}
}

// listModels returns the models as the provider's own CLI lists them; nothing when it cannot
// say.
func listModels(host, binary string) []model {
	switch host {
	case "codex":
		return codexModels(binary)
	case "agy":
		code, stdout, _ := child([]string{binary, "models"}, nil, os.TempDir(), 20*time.Second)
		if code != 0 {
			return nil
		}
		var models []model
		for _, ln := range splitLines(ansi.ReplaceAllString(stdout, "")) {
			if words := strings.Fields(ln); len(words) > 0 && modelSlug.MatchString(words[0]) {
				models = append(models, model{ID: words[0]})
			}
		}
		return models
	case "kiro":
		code, stdout, _ := child([]string{binary, "chat", "--list-models", "-f", "json"}, nil, os.TempDir(), 30*time.Second)
		start := strings.Index(stdout, "{")
		if code != 0 || start < 0 {
			return nil
		}
		var data struct {
			Models []map[string]any `json:"models"`
		}
		if json.NewDecoder(strings.NewReader(stdout[start:])).Decode(&data) != nil {
			return nil
		}
		var models []model
		for _, m := range data.Models {
			id := ""
			for _, key := range []string{"model_id", "model_name", "id"} {
				if id, _ = m[key].(string); id != "" {
					break
				}
			}
			if id == "" {
				continue
			}
			row := model{ID: id, Preview: previewWord.MatchString(fmt.Sprint(m["description"]))}
			if rate, ok := m["rate_multiplier"].(float64); ok {
				row.Rate = &rate
			}
			models = append(models, row)
		}
		return models
	}
	return nil // claude: the `haiku` alias is always the current one
}

// newer: is model a to be preferred over b? The newest version first, then the lightest effort
// a slug names (…-low before …-high).
func newer(a, b string) bool {
	rank := func(id string) ([]int, int) {
		var version []int
		for _, part := range strings.Split(versionIn.FindString(id), ".") {
			if n, err := strconv.Atoi(part); err == nil {
				version = append(version, n)
			}
		}
		for i, e := range efforts {
			if strings.HasSuffix(strings.ToLower(id), "-"+e) {
				return version, i
			}
		}
		return version, 0
	}
	va, ea := rank(a)
	vb, eb := rank(b)
	for i := 0; i < len(va) && i < len(vb); i++ {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	if len(va) != len(vb) {
		return len(va) > len(vb)
	}
	return ea < eb
}

// pickModel names the small, current model of this provider. "" lets the CLI use its own
// default.
func pickModel(host string, models []model) string {
	var listed []model
	for _, m := range models {
		if !m.Preview {
			listed = append(listed, m)
		}
	}
	for _, word := range small[host] {
		best := ""
		for _, m := range listed {
			if strings.Contains(strings.ToLower(m.ID), word) && (best == "" || newer(m.ID, best)) {
				best = m.ID
			}
		}
		if best != "" {
			return best
		}
	}
	var cheapest *model
	for i, m := range listed {
		if m.Rate != nil && (cheapest == nil || *m.Rate < *cheapest.Rate) {
			cheapest = &listed[i]
		}
	}
	if cheapest != nil {
		return cheapest.ID
	}
	return map[string]string{"claude": "haiku", "kiro": "auto"}[host]
}

// lastJSON finds the JSON object a CLI printed: the whole output, or its last line that is one.
func lastJSON(text string) map[string]any {
	text = strings.TrimSpace(text)
	candidates := []string{text}
	lines := splitLines(text)
	for i := len(lines) - 1; i >= 0; i-- {
		candidates = append(candidates, lines[i])
	}
	for _, c := range candidates {
		if c = strings.TrimSpace(c); strings.HasPrefix(c, "{") {
			var data map[string]any
			if json.Unmarshal([]byte(c), &data) == nil && data != nil {
				return data
			}
		}
	}
	return nil
}

func namesEffort(model string) bool {
	for _, e := range efforts {
		if strings.HasSuffix(strings.ToLower(model), "-"+e) {
			return true
		}
	}
	return false
}

// askModel puts one question and returns the answer, or why there is none. The model works in
// an empty folder: nothing to read, run or change. Flags a CLI does not know yet are dropped
// and the call is repeated.
func askModel(host, binary, model, prompt string, timeout time.Duration) (answer, why string) {
	tmp, err := os.MkdirTemp("", "gitcommit-")
	if err != nil {
		return "", err.Error()
	}
	defer os.RemoveAll(tmp)
	last := filepath.Join(tmp, "answer.txt")
	var m []string
	if model != "" {
		m = []string{"--model", model}
	}
	join := func(parts ...[]string) []string {
		var argv []string
		for _, p := range parts {
			argv = append(argv, p...)
		}
		return argv
	}
	type try struct {
		argv  []string
		stdin *string
	}
	var tries []try
	switch host {
	case "claude":
		plain := join([]string{binary, "-p"}, m, []string{"--output-format", "json"})
		tries = []try{{join(plain, []string{"--no-session-persistence", "--tools", "", "--system-prompt", systemPrompt}), &prompt},
			{plain, &prompt}}
	case "codex":
		start := join([]string{binary, "exec"}, m, []string{"-c", `model_reasoning_effort="low"`, "--sandbox", "read-only",
			"--skip-git-repo-check"})
		end := []string{"-C", tmp, "-o", last, "-"}
		tries = []try{{join(start, []string{"--ephemeral"}, end), &prompt}, {join(start, end), &prompt}}
	case "agy":
		plain := join([]string{binary, "-p", prompt}, m, []string{"--output-format", "json"})
		tries = []try{{plain, nil}}
		if model != "" && !namesEffort(model) {
			tries = []try{{join(plain, []string{"--effort", "low"}), nil}, {plain, nil}}
		}
	default:
		plain := join([]string{binary, "chat", "--no-interactive"}, m)
		tries = []try{{join(plain, []string{"--trust-tools="}), &prompt}, {plain, &prompt}}
	}
	code, stdout, stderr := 1, "", "not run"
	for _, t := range tries {
		code, stdout, stderr = child(t.argv, t.stdin, tmp, timeout)
		if code == 0 || !unknownFlag.MatchString(stderr+stdout) {
			break
		}
	}
	if host == "codex" {
		data, _ := os.ReadFile(last)
		stdout = strings.ToValidUTF8(string(data), "�")
	}
	text, failed := strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), code != 0
	if host == "claude" || host == "agy" {
		if data := lastJSON(text); data != nil {
			isError, _ := data["is_error"].(bool)
			failed = failed || isError || strings.EqualFold(fmt.Sprint(data["status"]), "ERROR")
			text = ""
			for _, key := range []string{"result", "response"} {
				if s, ok := data[key].(string); ok && s != "" {
					text = strings.TrimSpace(s)
					break
				}
			}
		}
	}
	if failed || text == "" {
		why = strings.TrimSpace(ansi.ReplaceAllString(stderr, ""))
		if why == "" {
			why = text
		}
		if why == "" {
			why = "no answer"
		}
		return "", tail(oneLine(why), 300)
	}
	return text, ""
}
