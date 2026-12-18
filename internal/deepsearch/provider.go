package deepsearch

import (
	"bufio"
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

var (
	unknownFlag = regexp.MustCompile(`(?i)unknown (option|argument|flag)|unexpected argument|unrecogni[sz]ed|invalid option|` +
		`no such option|flag provided but not defined`)
	limitSaid = regexp.MustCompile(`(?i)(usage|rate|weekly|session|daily|hourly)[\s_-]*limit|limit (was |has been )?(reached|exceeded|hit)|` +
		`quota[\s_]*(exceeded|exhausted|reached)|out of (credits|quota)|insufficient (credits|quota)|` +
		`too many requests|\b429\b|resource[_ ]exhausted|credit balance is too low`)
	modelSaid = regexp.MustCompile(`(?i)model[^\n]{0,60}(not found|does not exist|doesn't exist|not available|unavailable|not supported|` +
		`unsupported|not allowed|no access|not have access|not enabled|unknown|invalid)|` +
		`(unknown|invalid|unsupported|unrecognized) model|model_not_found|no such model|` +
		`not supported (when using|with|on|for) [^\n]{0,60}(account|plan|subscription)`)
	accountSaid = regexp.MustCompile(`account|plan|subscription|access`)
	modelSlug   = regexp.MustCompile(`^[a-z][a-z0-9.]*-[a-z0-9.\-]*\d[a-z0-9.\-]*$`)
	versionIn   = regexp.MustCompile(`\d+(?:\.\d+)*`)
	previewWord = regexp.MustCompile(`(?i)experimental|preview`)
	kiroPrompt  = regexp.MustCompile(`^>` + ws + `+`)
	fenced      = regexp.MustCompile("(?s)^```(?:markdown|md)?" + ws + "*\\n(.*)\\n```" + ws + "*$")
	titleLine   = regexp.MustCompile(`(?m)^# \S`)
)

// findCLI is the path of a provider's CLI: the binary the user configured, else the usual
// name on PATH (on Windows that includes its .exe and .cmd forms). "" when it is not installed.
func findCLI(name string, cfg *config) string {
	var names []string
	if custom := cfg.providers().sub(name).str("bin"); custom != "" {
		names = append(names, expandUser(custom))
	}
	if p := providerOf(name); p != nil {
		names = append(names, p.bins...)
	}
	for _, n := range names {
		if path, err := exec.LookPath(n); err == nil {
			return path
		}
	}
	return ""
}

// childEnv: a nested Claude Code would otherwise think it runs inside the caller's session.
func childEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if key, _, _ := strings.Cut(kv, "="); key != "CLAUDECODE" && key != "CLAUDE_CODE_ENTRYPOINT" {
			env = append(env, kv)
		}
	}
	return env
}

// quick asks a CLI something it answers at once (its version, its models).
func quick(argv []string, timeout time.Duration) (int, string) {
	code, stdout, _, _ := runCLI(argv, nil, os.TempDir(), timeout)
	return code, stdout
}

type model struct {
	id      string
	preview bool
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
		params := obj()
		if method == "initialize" {
			params = obj("clientInfo", obj("name", "deepsearch", "version", buildinfo.Version()))
		}
		line := inline(obj("jsonrpc", "2.0", "id", i+1, "method", method, "params", params))
		if _, err := stdin.Write([]byte(line + "\n")); err != nil {
			return nil
		}
	}
	found := make(chan []model, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 1024*1024), 16*1024*1024)
		for scanner.Scan() {
			msg := parseObject(scanner.Text())
			if result := msg.sub("result"); result != nil && msg.num("id", 0) == 2 {
				found <- listedByCodex(result)
				return
			}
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

func listedByCodex(result *dict) []model {
	var models []model
	for _, key := range result.names() {
		for _, item := range dicts(result.get(key)) {
			id := item.str("model")
			if id == "" {
				id = item.str("id")
			}
			if id != "" && !item.is("hidden") {
				models = append(models, model{id: id})
			}
		}
	}
	return models
}

// listModels returns the models as the provider's own CLI lists them; nothing when it cannot
// say.
func listModels(name, binary string) []model {
	switch name {
	case "codex":
		return codexModels(binary)
	case "agy":
		code, stdout := quick([]string{binary, "models"}, 20*time.Second)
		if code != 0 {
			return nil
		}
		var models []model
		for _, ln := range splitLines(ansi.ReplaceAllString(stdout, "")) {
			if words := strings.Fields(ln); len(words) > 0 && modelSlug.MatchString(words[0]) {
				models = append(models, model{id: words[0]})
			}
		}
		return models
	case "kiro":
		code, stdout := quick([]string{binary, "chat", "--list-models", "-f", "json"}, 30*time.Second)
		start := strings.Index(stdout, "{")
		if code != 0 || start < 0 {
			return nil
		}
		var models []model
		for _, m := range dicts(parseObject(stdout[start:]).get("models")) {
			for _, key := range []string{"model_id", "model_name", "id"} {
				if id := m.str(key); id != "" {
					description, _ := m.get("description").(string)
					models = append(models, model{id: id, preview: previewWord.MatchString(description)})
					break
				}
			}
		}
		return models
	}
	return nil // claude: its aliases always name the current model
}

// versionOf is the version a slug names (gpt-6.2-astra: 6, 2), for comparing.
func versionOf(id string) []int {
	var version []int
	for _, part := range strings.Split(versionIn.FindString(id), ".") {
		if n, err := strconv.Atoi(part); err == nil {
			version = append(version, n)
		}
	}
	return version
}

func older(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func namesEffort(slug string) bool {
	for _, e := range efforts {
		if strings.HasSuffix(strings.ToLower(slug), "-"+e) {
			return true
		}
	}
	return false
}

// pickModel is the newest listed model of the class this tier asks for, at the tier's effort
// where the slug carries one. "" when the listing has none.
func pickModel(p *provider, tier string, models []model) string {
	var ids []string
next:
	for _, m := range models {
		for _, word := range p.never {
			if strings.Contains(strings.ToLower(m.id), word) {
				continue next
			}
		}
		if !m.preview {
			ids = append(ids, m.id)
		}
	}
	effort := p.tiers[tier][1]
	for _, words := range p.match[tier] {
		var hits []string
		var newest []int
		for _, id := range ids {
			has := true
			for _, w := range words {
				has = has && strings.Contains(strings.ToLower(id), w)
			}
			if !has {
				continue
			}
			if v := versionOf(id); len(hits) == 0 || older(newest, v) {
				hits, newest = []string{id}, v
			} else if !older(v, newest) {
				hits = append(hits, id)
			}
		}
		if len(hits) == 0 {
			continue
		}
		var wanted []string
		for _, id := range hits {
			if effort != "" && strings.HasSuffix(strings.ToLower(id), "-"+effort) {
				wanted = append(wanted, id)
			}
		}
		if len(wanted) > 0 {
			hits = wanted
		}
		sort.Strings(hits)
		return hits[len(hits)-1]
	}
	return ""
}

// resolveModels returns the tiers of a provider and what is unavailable: the defaults, refined
// against the CLI's own model listing. A default the listing does not have is dropped; another
// provider covers that tier.
func resolveModels(name, binary string) (specs, unavailable *dict) {
	p := providerOf(name)
	specs, unavailable = obj(), obj()
	for _, t := range tiers {
		specs.set(t, p.spec(t))
	}
	var models []model
	if binary != "" {
		models = listModels(name, binary)
	}
	if len(models) == 0 {
		return specs, unavailable
	}
	listed := func(id string) bool {
		for _, m := range models {
			if m.id == id {
				return true
			}
		}
		return false
	}
	for _, t := range tiers {
		preset := specs.sub(t)
		if best := pickModel(p, t, models); best != "" {
			spec := obj("model", best)
			if effort := preset.str("effort"); effort != "" && !namesEffort(best) { // else the slug already says it
				spec.set("effort", effort)
			}
			if name == "codex" && t == "deep" && !strings.Contains(strings.ToLower(best), "astra") {
				spec.set("effort", "high") // a smaller model standing in: give it full effort
			}
			specs.set(t, spec)
		} else if preset != nil && !listed(preset.str("model")) && preset.str("model") != "auto" {
			unavailable.set(t, preset.str("model"))
			specs.set(t, nil)
		}
	}
	return specs, unavailable
}

// vendor says whose model this is, for the rule that a reviewer should not share a vendor with
// the researchers where there is a choice. Kiro and others resell models, so the slug decides.
func vendor(providerName, slug string) string {
	low := strings.ToLower(slug)
	for _, v := range vendorWords {
		for _, w := range v.words {
			if strings.Contains(low, w) {
				return v.name
			}
		}
	}
	return providerName
}

// modelAt is a model as people write it: slug@effort.
func modelAt(spec *dict) string {
	if effort := spec.str("effort"); effort != "" {
		return spec.str("model") + "@" + effort
	}
	return spec.str("model")
}

// -- one question, one answer -----------------------------------------------------------------

type try struct {
	argv  []string
	stdin *string
}

func join(parts ...[]string) []string {
	var argv []string
	for _, p := range parts {
		argv = append(argv, p...)
	}
	return argv
}

// fitsArgv: may this prompt travel as a command-line argument? Never on Windows: its command
// lines are short, and one that passes through a .cmd launcher is read again by cmd.exe, which
// must not see text that came from the web.
func fitsArgv(prompt string) bool {
	return runtime.GOOS != "windows" && runeLen(prompt) <= argvPrompt
}

// commands lists the ways to ask this CLI one question with web tools and nothing else, newest
// flags first. The next one is tried only when the CLI says it does not know a flag.
func commands(name, binary string, spec *dict, prompt, dir, outFile string) []try {
	slug, effort := spec.str("model"), spec.str("effort")
	if namesEffort(slug) || slug == "auto" {
		effort = ""
	}
	withEffort := func(flag ...string) []string {
		if effort == "" {
			return nil
		}
		return flag
	}
	switch name {
	case "claude":
		head := []string{binary, "-p", "--model", slug, "--output-format", "json"}
		web := []string{"--tools", "WebSearch,WebFetch", "--allowedTools", "WebSearch,WebFetch"}
		old := []string{"--allowedTools", "WebSearch,WebFetch", "--disallowedTools", "Bash,Edit,Write,MultiEdit,NotebookEdit"}
		return []try{{join(head, withEffort("--effort", effort), web), &prompt}, {join(head, web), &prompt}, {join(head, old), &prompt}}
	case "codex":
		rest := join([]string{"--model", slug}, withEffort("-c", fmt.Sprintf(`model_reasoning_effort="%s"`, effort)),
			[]string{"--sandbox", "read-only", "--skip-git-repo-check", "-C", dir, "-o", outFile, "-"})
		return []try{{join([]string{binary, "--search", "exec"}, rest), &prompt},
			{join([]string{binary, "exec", "-c", "tools.web_search=true"}, rest), &prompt},
			{join([]string{binary, "exec"}, rest), &prompt}}
	case "agy":
		text := prompt
		if !fitsArgv(prompt) { // hand it over as a file
			writeText(filepath.Join(dir, "PROMPT.md"), prompt)
			text = "Read the file PROMPT.md in the current folder and do exactly what it says. Your answer is the document it asks for."
		}
		head := []string{binary, "-p", text, "--model", slug, "--output-format", "json"}
		if effort == "" {
			return []try{{head, nil}}
		}
		return []try{{join(head, []string{"--effort", effort}), nil}, {head, nil}}
	case "kiro":
		head := []string{binary, "chat", "--no-interactive", "--model", slug}
		return []try{{join(head, withEffort("--effort", effort), []string{"--trust-tools=*web*,web_search,web_fetch"}), &prompt},
			{join(head, []string{"--trust-tools=web_search,web_fetch"}), &prompt}}
	}
	return nil
}

// lastJSON finds the JSON object a CLI printed: the whole output, or its last line that is one.
func lastJSON(text string) *dict {
	text = strings.TrimSpace(text)
	candidates := []string{text}
	lines := splitLines(text)
	for i := len(lines) - 1; i >= 0; i-- {
		candidates = append(candidates, lines[i])
	}
	for _, c := range candidates {
		if c = strings.TrimSpace(c); strings.HasPrefix(c, "{") {
			if data := parseObject(c); data != nil {
				return data
			}
		}
	}
	return nil
}

// said is a field of a CLI's answer as text; "" when it is missing or empty.
func said(data *dict, keys ...string) string {
	for _, key := range keys {
		if v := data.get(key); truthy(v) {
			if s, ok := v.(string); ok {
				return s
			}
			return inline(v)
		}
	}
	return ""
}

// final returns the CLI's final message, and whether it reported an error.
func final(name, stdout, outFile string) (string, bool) {
	switch name {
	case "codex":
		return strings.TrimSpace(readText(outFile)), false
	case "kiro":
		return kiroPrompt.ReplaceAllString(strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), ""), false
	}
	data := lastJSON(stdout)
	if data == nil {
		return strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), false
	}
	if name == "claude" {
		return strings.TrimSpace(said(data, "result")), data.is("is_error")
	}
	failed := strings.EqualFold(said(data, "status"), "ERROR")
	text := said(data, "response", "result")
	if failed && text == "" {
		if text = said(data, "error", "message"); text == "" {
			text = inline(data)
		}
	}
	return strings.TrimSpace(text), failed
}

// stripFence: a model sometimes wraps the whole document in one code fence, or says a sentence
// before it ("Research done, writing the notes now"); the file should hold the document only.
func stripFence(text string) string {
	text = strings.TrimSpace(text)
	if m := fenced.FindStringSubmatch(text); m != nil {
		text = strings.TrimSpace(m[1])
	}
	if at := titleLine.FindStringIndex(text); at != nil && at[0] > 0 && runeLen(text[:at[0]]) < 600 &&
		!strings.Contains(text[:at[0]], "\n#") {
		text = text[at[0]:]
	}
	return strings.TrimSpace(text)
}

// answer is what came of one question: outcome is done, limit, model, timeout or error.
type answer struct{ outcome, text, err string }

func shown(argv []string) string {
	parts := []string{}
	for _, a := range argv {
		if runeLen(a) >= 200 {
			a = cut(a, 80) + "…"
		}
		parts = append(parts, a)
	}
	return strings.Join(parts, " ")
}

// ask puts one question to one model. The CLI's own words are kept in logFile when one is
// named.
func ask(name, binary string, spec *dict, prompt, dir string, timeout time.Duration, logFile string) answer {
	outFile := filepath.Join(dir, "last-message.txt")
	code, stdout, stderr, timedOut := 1, "", "", false
	for _, t := range commands(name, binary, spec, prompt, dir, outFile) {
		code, stdout, stderr, timedOut = runCLI(t.argv, t.stdin, dir, timeout)
		if logFile != "" {
			writeText(logFile, fmt.Sprintf("$ %s\n\n-- stdout --\n%s\n-- stderr --\n%s\n", shown(t.argv), tail(stdout, 20000), tail(stderr, 8000)))
		}
		if timedOut || code == 0 || !unknownFlag.MatchString(stderr+tail(stdout, 2000)) {
			break
		}
	}
	if timedOut {
		return answer{outcome: "timeout", err: fmt.Sprintf("no answer within %d minutes", int(timeout.Minutes()))}
	}
	text, reported := final(name, stdout, outFile)
	if code == 0 && !reported && text != "" {
		return answer{outcome: "done", text: stripFence(text)}
	}
	evidence := strings.Join([]string{tail(stderr, 3000), tail(stdout, 3000), cut(text, 2000)}, "\n")
	if hit := limitSaid.FindString(evidence); hit != "" {
		why := hit
		for _, ln := range splitLines(evidence) {
			if strings.Contains(ln, hit) {
				why = ln
				break
			}
		}
		return answer{outcome: "limit", err: cut(strings.TrimSpace(why), 300)}
	}
	lines := splitLines(evidence)
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-200; i-- {
		low := strings.ToLower(lines[i])
		if modelSaid.MatchString(lines[i]) && (strings.Contains(low, strings.ToLower(spec.str("model"))) || accountSaid.MatchString(low)) {
			return answer{outcome: "model", err: cut(strings.TrimSpace(lines[i]), 300)}
		}
	}
	why := strings.TrimSpace(ansi.ReplaceAllString(stderr, ""))
	for _, other := range []string{text, strings.TrimSpace(stdout), "no output"} {
		if why == "" {
			why = other
		}
	}
	label := name
	if p := providerOf(name); p != nil {
		label = p.label
	}
	return answer{outcome: "error", err: fmt.Sprintf("%s exited with code %d: %s", label, code, tail(oneLine(why), 400))}
}
