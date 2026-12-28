package agentack

import (
	"bufio"
	"io"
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

// The six agent CLIs: how each is found, run headless and read.

var providerNames = []string{"claude", "codex", "agy", "cursor", "kiro", "opencode"}

var providers = map[string]*provider{
	"claude": claude(), "codex": codex(), "agy": antigravity(), "cursor": cursor(), "kiro": kiro(), "opencode": opencode(),
}

func fileInHome(parts ...string) bool {
	return exists(filepath.Join(append([]string{homeDir()}, parts...)...))
}

func okWhen(yes bool) string {
	if yes {
		return "ok"
	}
	return "not checked"
}

// -- Claude Code -------------------------------------------------------------------------------

func claude() *provider {
	return &provider{
		name: "claude", label: "Claude Code", vendor: "anthropic",
		bins:      []string{"claude"},
		conductor: true,
		tiers: map[string]*Obj{"S4": obj("model", "fable"), "S3": obj("model", "opus"),
			"S2": obj("model", "sonnet"), "S1": obj("model", "haiku")},
		conductorKeywords: []string{"opus", "fable", "mythos"},
		ratings: map[string]int{"decide": 5, "plan": 5, "review": 5, "visual": 4, "backend": 5, "frontend": 4,
			"test": 5, "mechanical": 4},
		probeMinutes: 5,
		signIn:       "run `claude` and use /login",
		docs:         "https://docs.claude.com/en/docs/claude-code/overview",
		notes:        "Usage can be measured through the optional status line hook (`hook install`).",
		auth: func(string) string {
			return okWhen(os.Getenv("ANTHROPIC_API_KEY") != "" || fileInHome(".claude", ".credentials.json"))
		},
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			argv := []string{binary, "-p", "--model", spec.str("model"), "--output-format", "json"}
			if effort := spec.str("effort"); effort != "" {
				argv = append(argv, "--effort", effort)
			}
			if mode == "write" {
				argv = append(argv, "--permission-mode", "acceptEdits",
					"--allowedTools", "Bash,Read,Edit,Write,MultiEdit,NotebookEdit,Glob,Grep")
			} else {
				argv = append(argv, "--allowedTools", "Bash,Read,Glob,Grep",
					"--disallowedTools", "Edit,Write,MultiEdit,NotebookEdit")
			}
			return argv, &prompt
		},
		final: func(stdout, outFile string) (string, bool) {
			data := lastJSON(stdout)
			if data == nil {
				return strings.TrimSpace(stdout), false
			}
			return strings.TrimSpace(said(data.get("result"))), data.truthy("is_error")
		},
	}
}

// said is the text a CLI gave under a key of its JSON answer; "" when there is none.
func said(v any) string {
	if !truthy(v) {
		return ""
	}
	return show(v)
}

// -- Codex -------------------------------------------------------------------------------------

func codex() *provider {
	return &provider{
		name: "codex", label: "Codex", vendor: "openai",
		bins:      []string{"codex"},
		conductor: true,
		// GPT-6.3 Astra (2026-12-11) and GPT-6.2 Sol (2026-11-17) on paid plans; the listing picks the newest Astra,
		// Sol and Luna an account has, so an older one is still used where the newer is missing.
		tiers: map[string]*Obj{"S4": obj("model", "gpt-6.3-astra", "effort", "high"),
			"S3": obj("model", "gpt-6.3-astra", "effort", "medium"),
			"S2": obj("model", "gpt-6.2-sol", "effort", "medium"),
			"S1": obj("model", "gpt-6-luna", "effort", "low")},
		match:             map[string][][]string{"S4": {{"astra"}}, "S3": {{"astra"}, {"sol"}}, "S2": {{"sol"}}, "S1": {{"luna"}}},
		standIns:          map[string]string{"S3": "gpt-6.2-sol"},
		conductorKeywords: []string{"astra"}, // Sol counts only where it is the account's S3 (no Astra)
		ratings: map[string]int{"decide": 5, "plan": 4, "review": 4, "visual": 4, "backend": 4, "frontend": 4,
			"test": 4, "mechanical": 3},
		styles:       map[string]string{"S2": "explicit"}, // Sol wants every step spelled out
		image:        true,                                // built-in image_gen tool
		probeMinutes: 5,
		signIn:       "codex login",
		notes: "Write runs use the workspace-write sandbox (no network by default); add extra_args in the " +
			"config if your tests need more. Some models need an API key login rather than a ChatGPT " +
			"account; `verify` finds and drops those.",
		ownStyle: func(spec *Obj) string {
			if strings.Contains(strings.ToLower(spec.str("model")), "sol") {
				return "explicit" // also when Sol stands in for Astra at S3
			}
			return ""
		},
		adjust: func(tier string, spec *Obj) *Obj {
			if tier == "S3" && strings.Contains(strings.ToLower(spec.str("model")), "sol") {
				return spec.with("effort", "high") // Sol standing in for Astra: give it full effort
			}
			return spec
		},
		auth: func(string) string {
			return okWhen(os.Getenv("OPENAI_API_KEY") != "" || fileInHome(".codex", "auth.json"))
		},
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			argv := []string{binary, "exec", "--model", spec.str("model")}
			if effort := spec.str("effort"); effort != "" {
				argv = append(argv, "-c", `model_reasoning_effort="`+effort+`"`)
			}
			sandbox := "read-only"
			if mode == "write" {
				sandbox = "workspace-write"
			}
			return append(argv, "--sandbox", sandbox, "--skip-git-repo-check", "-C", cwd, "-o", outFile, "-"), &prompt
		},
		imageCommand: func(binary string, spec *Obj, prompt, cwd, outFile string) ([]string, *string) {
			return []string{binary, "exec", "--enable", "image_generation", "--model", spec.str("model"),
				"--sandbox", "workspace-write", "--skip-git-repo-check", "-C", cwd, "-o", outFile, "-"}, &prompt
		},
		imageDirs: func() []string {
			return []string{filepath.Join(envOr("CODEX_HOME", filepath.Join(homeDir(), ".codex")), "generated_images")}
		},
		final: func(stdout, outFile string) (string, bool) {
			text, _ := readText(outFile)
			return strings.TrimSpace(text), false
		},
		listModels: codexModels,
		limitProbe: codexUsage,
	}
}

// appServer makes one JSON-RPC call to `codex app-server` over stdio and returns the result
// (empty when there is none).
func appServer(binary, method string) *Obj {
	cmd := exec.Command(binary, "app-server")
	stdin, err1 := cmd.StdinPipe()
	stdout, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil || cmd.Start() != nil {
		return obj()
	}
	found := make(chan *Obj, 1)
	go func() {
		reader := bufio.NewReader(stdout)
		for {
			line, err := reader.ReadString('\n')
			msg := parseObject(line)
			if id, ok := number(msg.get("id")); ok && id == 2 && msg.obj("result") != nil {
				found <- msg.obj("result")
				return
			}
			if err != nil {
				return
			}
		}
	}()
	send := func(id int, method string, params *Obj) {
		io.WriteString(stdin, dumps(obj("jsonrpc", "2.0", "id", id, "method", method, "params", params))+"\n")
	}
	send(1, "initialize", obj("clientInfo", obj("name", "agentack", "version", "2")))
	time.Sleep(600 * time.Millisecond)
	send(2, method, obj())
	result := obj()
	select {
	case result = <-found:
	case <-time.After(6 * time.Second):
	}
	cmd.Process.Kill()
	cmd.Wait()
	return result
}

// codexModels: the models the app-server lists for this login. A listed model can still be
// refused for the account type (ChatGPT login vs API key), which `verify` finds by pinging.
func codexModels(binary string) []string {
	result := appServer(binary, "model/list")
	seen := map[string]bool{}
	var out []string
	for _, key := range result.names() {
		for _, item := range objs(result.get(key)) {
			id := text(item.get("model"))
			if id == "" {
				id = text(item.get("id"))
			}
			if id != "" && !item.truthy("hidden") && !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
	}
	sort.Strings(out)
	return out
}

func codexUsage(binary string) *Obj {
	found := appServer(binary, "account/rateLimits/read")
	limits := found.obj("rateLimits")
	if limits.size() == 0 {
		limits = found.obj("rate_limits")
	}
	windows := obj()
	for _, w := range [][2]string{{"primary", "5h"}, {"secondary", "7d"}} {
		window := limits.obj(w[0])
		if used, ok := number(window.first("usedPercent", "used_percent")); ok {
			windows.set(w[1], obj("used", used, "resets_at", window.first("resetsAt", "resets_at")))
		}
	}
	return measured(windows)
}

// measured wraps usage windows for the caller, or says there is nothing.
func measured(windows *Obj) *Obj {
	if windows.size() == 0 {
		return nil
	}
	return obj("windows", windows)
}

// -- Antigravity -------------------------------------------------------------------------------

var (
	geminiSlug = regexp.MustCompile(`\b(gemini-[a-z0-9.\-]+)`)
	fiveHour   = regexp.MustCompile(`five|5[ -]?h`)
)

func antigravity() *provider {
	p := &provider{
		name: "agy", label: "Antigravity", vendor: "google",
		bins:              []string{"agy"},
		conductor:         true, // as a skill in the Antigravity app, IDE or CLI
		image:             true, // Gemini image models through the agent
		conductorKeywords: []string{"karbon", "carbon", "neon", "3.1-pro", "gemini-pro"},
		// Gemini is used where it is strong: analysis, review, long context and anything visual
		// run on Gemini 4 Neon (released 2026-11-18); Carbon decides where the plan has it. Build
		// runs on Neon at medium effort (3.1 Pro left individual plans in October 2026),
		// mechanical work on Gemini Helium (released 2026-12-18, Hydrogen's successor) where listed,
		// else Gemini 4 Hydrogen, else 3.8 Flash, and both tiers are
		// rated as a last resort. Flash-Lite class models and the Orchestrator agents in
		// `agy models` are never used. Gemini 4 Argon was retired on 2026-11-30 and is never
		// used, even where a listing still shows it. The defaults (used when the listing cannot
		// be read) are Carbon for S4, Neon for S2-S3 and Helium for S1.
		tiers: map[string]*Obj{"S4": obj("model", "gemini-4-carbon", "effort", "high"),
			"S3": obj("model", "gemini-4-neon", "effort", "high"),
			"S2": obj("model", "gemini-4-neon", "effort", "medium"),
			"S1": obj("model", "gemini-helium", "effort", "medium")},
		match: map[string][][]string{
			"S4": {{"karbon"}, {"carbon"}, {"neon"}},
			"S3": {{"neon"}, {"3.1-pro"}},
			// build runs on Neon at medium; a Pro or Flash stand-in gets the high-effort variant
			"S2": {{"neon"}, {"3.1-pro", "high"}, {"3.1-pro"}, {"3.8-flash", "high"}, {"3.8-flash"}},
			"S1": {{"helium"}, {"hydrogen"}, {"3.8-flash"}, {"flash"}},
		},
		never: []string{"lite", "orchestrator", "argon"},
		ratings: map[string]int{"decide": 4, "plan": 4, "review": 4, "visual": 5, "backend": 2, "frontend": 2,
			"test": 2, "mechanical": 2},
		probeMinutes: 15,
		signIn:       "run `agy` once and sign in",
		docs:         "https://antigravity.google/docs/cli",
		notes: "Uses your existing `agy` login. Model slugs are read from `agy models`; usage is read " +
			"from the CLI's local quota endpoint (experimental).",
		listModels: func(binary string) []string {
			code, out := run(15*time.Second, binary, "models")
			if code != 0 {
				return nil
			}
			found := geminiSlug.FindAllString(strings.ToLower(ansi.ReplaceAllString(out, "")), -1)
			sort.Strings(found)
			return uniq(found)
		},
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			argv := []string{binary, "-p", prompt, "--model", spec.str("model"), "--output-format", "json",
				"--dangerously-skip-permissions"}
			if effort := spec.str("effort"); effort != "" && !effortSuffix.MatchString(spec.str("model")) {
				argv = append(argv, "--effort", effort)
			}
			return argv, nil
		},
		final: func(stdout, outFile string) (string, bool) {
			data := lastJSON(stdout)
			if data == nil {
				return strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), false
			}
			failed := strings.ToUpper(said(data.get("status"))) == "ERROR"
			text := said(data.get("response"))
			if text == "" {
				text = said(data.get("result"))
			}
			if failed && text == "" { // keep the CLI's own error text so it can be classified
				if text = said(data.get("error")); text == "" {
					text = or(said(data.get("message")), dumps(data))
				}
			}
			return strings.TrimSpace(text), failed
		},
		limitProbe: agyQuota,
	}
	// a working model listing is a good sign that the CLI can reach the account
	p.auth = func(binary string) string { return okWhen(len(p.models(binary)) > 0) }
	return p
}

// uniq drops repeats from a sorted list.
func uniq(sorted []string) []string {
	var out []string
	for i, s := range sorted {
		if i == 0 || s != sorted[i-1] {
			out = append(out, s)
		}
	}
	return out
}

// quotaWindows turns Antigravity's quota groups into {"5h": {"used": 40.0}, "7d": {...}}: the
// worst bucket per window, of the Gemini groups when there are any.
func quotaWindows(data *Obj) *Obj {
	groups := objs(data.get("groups"))
	if len(groups) == 0 {
		groups = objs(data.obj("response").get("groups"))
	}
	var chosen []*Obj
	for _, g := range groups {
		if strings.Contains(strings.ToLower(said(g.get("displayName"))), "gemini") {
			chosen = append(chosen, g)
		}
	}
	if len(chosen) == 0 {
		chosen = groups
	}
	windows := obj()
	for _, g := range chosen {
		for _, b := range objs(g.get("buckets")) {
			left, ok := number(b.obj("remaining").get("remainingFraction"))
			if !ok {
				continue
			}
			name := strings.ToLower(said(b.get("displayName")) + " " + said(b.get("bucketId")))
			label := or(said(b.get("displayName")), or(said(b.get("bucketId")), "quota"))
			if fiveHour.MatchString(name) {
				label = "5h"
			} else if strings.Contains(name, "week") {
				label = "7d"
			}
			used := round1((1 - left) * 100)
			if worst, seen := number(windows.obj(label).get("used")); !seen || used > worst {
				windows.set(label, obj("used", used, "resets_at", nil, "note", b.get("description")))
			}
		}
	}
	return windows
}

// -- Cursor ------------------------------------------------------------------------------------

func cursor() *provider {
	return &provider{
		name: "cursor", label: "Cursor", vendor: "cursor",
		bins:         []string{"cursor-agent", "agent"},
		tiers:        map[string]*Obj{"S2": obj("model", "cursor-composer-2-5"), "S1": obj("model", "auto")},
		ratings:      map[string]int{"backend": 3, "frontend": 3, "test": 3, "mechanical": 3}, // not yet rated
		probeMinutes: 5,
		signIn:       "cursor-agent login (or set CURSOR_API_KEY)",
		notes: "Composer and Auto cover build and mechanical work. For S3/S4 name a frontier model " +
			"your plan includes (setup: --model cursor:S3=<slug>). Uses CURSOR_API_KEY or your login.",
		acceptBinary: func(path string) bool {
			name := filepath.Base(path)
			if runtime.GOOS == "windows" {
				name = strings.TrimSuffix(name, filepath.Ext(name))
			}
			if name != "agent" {
				return true // `agent` is a generic name: require a sign that it is Cursor's
			}
			return strings.Contains(strings.ToLower(resolve(path)), "cursor") || fileInHome(".cursor")
		},
		auth: func(string) string { return okWhen(os.Getenv("CURSOR_API_KEY") != "") },
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			argv := []string{binary, "-p", prompt, "--model", spec.str("model"), "--output-format", "json"}
			if mode == "write" {
				argv = append(argv, "--force") // without --force the CLI only proposes changes
			}
			return argv, nil
		},
		final: func(stdout, outFile string) (string, bool) {
			data := lastJSON(stdout)
			if data == nil {
				return strings.TrimSpace(ansi.ReplaceAllString(stdout, "")), false
			}
			return strings.TrimSpace(or(said(data.get("result")), said(data.get("response")))), data.truthy("is_error")
		},
	}
}

// -- Kiro --------------------------------------------------------------------------------------

var (
	oldKiroFlag = regexp.MustCompile(`(?i)unexpected argument|unrecognized|unknown (option|argument)`)
	coveredRx   = regexp.MustCompile(`(?i)\(\s*([\d.,]+)\s+of\s+([\d.,]+)\s+covered in plan`)
	percentRx   = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*%`)
	resetsOnRx  = regexp.MustCompile(`(?i)resets on (\d{1,2})/(\d{1,2})`)
)

func kiro() *provider {
	return &provider{
		name: "kiro", label: "Kiro", vendor: "kiro",
		bins:      []string{"kiro-cli"},
		conductor: true, // as a skill in the Kiro IDE or CLI
		// Kiro offers other vendors' models, so a conducting session is judged by the model's
		// class and never by "auto", which hides which model is behind it.
		conductorKeywords: []string{"opus", "fable", "mythos", "astra", "neon", "karbon", "carbon"},
		conductorHint:     "a named Opus-class model, not Auto",
		tiers:             map[string]*Obj{"S2": obj("model", "auto"), "S1": obj("model", "auto")},
		probeMinutes:      15,
		signIn:            "kiro-cli login",
		docs:              "https://kiro.dev/docs/cli/",
		notes: "Uses your `kiro-cli login` session, or KIRO_API_KEY where set. Monthly credit usage is " +
			"read with `/usage`. Auto covers build and mechanical work.",
		auth: func(binary string) string {
			if os.Getenv("KIRO_API_KEY") != "" {
				return "ok"
			}
			if binary == "" {
				return "not checked"
			}
			code, out := run(10*time.Second, binary, "whoami")
			low := strings.ToLower(ansi.ReplaceAllString(out, ""))
			signedOut := strings.Contains(low, "not logged in")
			if code == 0 && !signedOut && strings.TrimSpace(low) != "" {
				return "ok"
			}
			if signedOut || strings.Contains(low, "login") {
				return "not signed in"
			}
			return "not checked"
		},
		// `/usage` in a non-interactive chat prints the monthly credit report.
		limitProbe: func(binary string) *Obj {
			_, out := run(20*time.Second, binary, "chat", "--no-interactive", "/usage", "--v2")
			if oldKiroFlag.MatchString(ansi.ReplaceAllString(out, "")) {
				_, out = run(20*time.Second, binary, "chat", "--no-interactive", "/usage")
			}
			return kiroUsage(ansi.ReplaceAllString(out, ""), time.Now())
		},
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			return []string{binary, "chat", "--v3", "--no-interactive", "--trust-all-tools", "--model", spec.str("model")}, &prompt
		},
	}
}

// kiroUsage reads the monthly credits from Kiro's /usage report: "(12.50 of 50 covered in
// plan)", or the bar's N%.
func kiroUsage(text string, today time.Time) *Obj {
	used, known := 0.0, false
	if m := coveredRx.FindStringSubmatch(text); m != nil {
		spent, err1 := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", ""), 64)
		total, err2 := strconv.ParseFloat(strings.ReplaceAll(m[2], ",", ""), 64)
		if err1 != nil || err2 != nil {
			return nil
		}
		if total > 0 {
			used, known = round1(spent/total*100), true
		}
	}
	if at := strings.Index(strings.ToLower(text), "monthly credits"); !known && at >= 0 {
		if m := percentRx.FindStringSubmatch(text[min(at, len(text)):]); m != nil {
			used, _ = strconv.ParseFloat(m[1], 64)
			known = true
		}
	}
	if !known {
		return nil
	}
	var resets any
	if m := resetsOnRx.FindStringSubmatch(text); m != nil {
		month, _ := strconv.Atoi(m[1])
		day, _ := strconv.Atoi(m[2])
		start := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
		when := time.Date(today.Year(), time.Month(month), day, 0, 0, 0, 0, time.UTC)
		if when.Before(start) {
			when = time.Date(today.Year()+1, time.Month(month), day, 0, 0, 0, 0, time.UTC)
		}
		if int(when.Month()) == month && when.Day() == day { // 2/30 is not a date
			resets = when.Format("2006-01-02") + "T00:00:00+00:00"
		}
	}
	return obj("windows", obj("month", obj("used", used, "resets_at", resets)))
}

// -- OpenCode ----------------------------------------------------------------------------------

func opencode() *provider {
	p := &provider{
		name: "opencode", label: "OpenCode", vendor: "opencode",
		bins:  []string{"opencode"},
		tiers: map[string]*Obj{},
		match: map[string][][]string{
			"S4": {{"fable"}, {"opus"}, {"astra"}, {"carbon"}, {"karbon"}},
			"S3": {{"opus"}, {"astra"}, {"neon"}, {"sonnet"}, {"3.1-pro"}},
			"S2": {{"sonnet"}, {"sol"}, {"coder"}, {"qwen"}, {"deepseek"}, {"glm"}, {"llama"}, {"big-pickle"}},
			"S1": {{"haiku"}, {"luna"}, {"helium"}, {"hydrogen"}, {"flash"}, {"mini"}, {"nano"}, {"free"}},
		},
		never:        []string{"embed", "rerank", "ocr", "asr", "guard", "tts", "whisper", "voxcpm"},
		ratings:      map[string]int{"backend": 3, "frontend": 3, "test": 3, "mechanical": 3}, // not yet rated
		probeMinutes: 5,
		signIn:       "opencode auth login (or configure a custom provider in opencode.json)",
		docs:         "https://opencode.ai/docs/cli/",
		notes: "Supports any provider configured in OpenCode, including local and custom OpenAI-compatible " +
			"endpoints. Model slugs (`provider/model`) are read from `opencode models`; override any tier " +
			"with `setup --model opencode:S2=<provider>/<model>`.",
		listModels: func(binary string) []string {
			code, out := run(15*time.Second, binary, "models")
			if code != 0 {
				return nil
			}
			return opencodeModels(out)
		},
		command: func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string) {
			model := spec.str("model")
			if effort := spec.str("effort"); effort != "" && !strings.Contains(model, "#") {
				model += "#" + effort
			}
			argv := []string{binary, "run", "--format", "json", "--archived", "--auto", "--standalone", "--model", model}
			if mode != "write" {
				argv = append(argv, "--agent", "plan")
			}
			return argv, &prompt
		},
		final: opencodeFinal,
	}
	p.auth = func(binary string) string { return okWhen(len(p.models(binary)) > 0) }
	return p
}

// opencodeModels reads `provider/model` slugs from `opencode models` output.
func opencodeModels(out string) []string {
	var found []string
	for _, ln := range lines(ansi.ReplaceAllString(out, "")) {
		s := strings.TrimSpace(ln)
		if strings.Contains(s, "/") && !strings.ContainsAny(s, " \t") {
			found = append(found, s)
		}
	}
	sort.Strings(found)
	return uniq(found)
}

// opencodeFinal extracts the final assistant message or error from `opencode run --format json`
// newline-delimited JSON events.
func opencodeFinal(stdout, outFile string) (string, bool) {
	clean := ansi.ReplaceAllString(stdout, "")
	var (
		sawJSON   bool
		lastMsgID string
		chunks    []string
	)
	for _, ln := range lines(clean) {
		s := strings.TrimSpace(ln)
		if !strings.HasPrefix(s, "{") {
			continue
		}
		ev := parseObject(s)
		if ev == nil {
			continue
		}
		sawJSON = true
		switch ev.str("type") {
		case "error":
			errObj := ev.obj("error")
			msg := errObj.str("message")
			if msg == "" {
				msg = errObj.obj("data").str("message")
			}
			if msg == "" {
				msg = or(said(ev.get("error")), or(said(ev.get("message")), dumps(ev)))
			}
			return strings.TrimSpace(msg), true
		case "text":
			part := ev.obj("part")
			chunk := part.str("text")
			if chunk == "" {
				chunk = said(ev.get("text"))
			}
			if chunk == "" {
				continue
			}
			if id := part.str("messageID"); id != "" && id != lastMsgID {
				lastMsgID = id
				chunks = nil
			}
			chunks = append(chunks, chunk)
		}
	}
	if sawJSON {
		return strings.TrimSpace(strings.Join(chunks, "")), false
	}
	return strings.TrimSpace(clean), false
}
