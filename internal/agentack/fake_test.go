package agentack

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The test binary stands in for every agent CLI: TestMain copies it under their names and runs
// fakeCLI when it is started as one of them. What it does comes from AGENTACK_TEST_<NAME> =
// ok | limit | error | error_noise | edit | slow. Every call is logged to AGENTACK_TEST_LOG.
//
// Started as "planted", it is a program a project file tries to smuggle in: it leaves a marker
// so a test can tell that it ran.

const fakeEnv = "AGENTACK_TEST_"

var fakeKeys = map[string]string{"claude": "CLAUDE", "codex": "CODEX", "agy": "AGY", "cursor-agent": "CURSOR",
	"kiro-cli": "KIRO", "opencode": "OPENCODE", "planted": "PLANTED"}

var png = append([]byte("\x89PNG\r\n\x1a\n"), []byte(strings.Repeat("0", 32))...)

func fakeSetting(name, fallback string) string {
	if v := os.Getenv(fakeEnv + name); v != "" {
		return v
	}
	return fallback
}

func fakeCLI(name string, args []string) int {
	key := fakeKeys[name]
	has := func(flag string) bool { return contains(args, flag) }
	value := func(flag, fallback string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return fallback
	}
	say := func(v any) {
		line, _ := json.Marshal(v)
		fmt.Println(string(line))
	}
	first := ""
	if len(args) > 0 {
		first = args[0]
	}

	switch {
	case name == "planted":
		os.WriteFile(os.Getenv(fakeEnv+"PLANTED"), []byte("ran"), 0o644)
		return 0
	case has("--version"):
		fmt.Printf("%s 9.9.9 (fake)\n", name)
		return 0
	case name == "kiro-cli" && first == "whoami":
		if fakeSetting("KIRO_LOGIN", "yes") == "yes" {
			fmt.Println("Logged in with Builder ID")
			return 0
		}
		fmt.Fprintln(os.Stderr, "Not logged in. Run kiro-cli login")
		return 1
	case name == "kiro-cli" && has("/usage"):
		spent, _ := strconv.ParseFloat(fakeSetting("KIRO_SPENT", "5"), 64)
		fmt.Printf("\x1b[1m| KIRO PRO\x1b[0m\nMonthly credits:\n███ %d%% (resets on 12/01)\n"+
			"(%.2f of 50 covered in plan)\nBonus credits:\n0.00/100 credits used, expires in 20 days\n", int(spent*2), spent)
		return 0
	case name == "agy" && first == "models":
		fmt.Println(strings.ReplaceAll(fakeSetting("AGY_MODELS", "gemini-4-neon-high,gemini-4-neon-medium,gemini-4-neon-low,"+
			"gemini-3.1-pro-high,gemini-3.8-flash-medium,gemini-3.8-flash-high,gemini-3.5-flash-lite"), ",", "\n"))
		return 0
	case name == "opencode" && first == "models":
		fmt.Println(strings.ReplaceAll(fakeSetting("OPENCODE_MODELS",
			"ollama/qwen3-coder,ollama/qwen3-embedding-8b,opencode/mimo-flash-free"), ",", "\n"))
		return 0
	case name == "codex" && first == "app-server":
		return fakeAppServer(say)
	}

	prompt := value("-p", "")
	if name == "claude" || name == "codex" || name == "kiro-cli" || name == "opencode" {
		data, _ := io.ReadAll(os.Stdin)
		prompt = string(data)
	}
	model := value("--model", "?")
	fakeLog(name, args, prompt)

	if contains(strings.Split(fakeSetting(key+"_NO_MODELS", ""), ","), model) {
		text := fmt.Sprintf("The model `%s` does not exist or you do not have access to it.", model)
		if name == "codex" {
			text = fmt.Sprintf("■ The '%s' model is not supported when using Codex with a ChatGPT account.", model)
		}
		if name == "claude" {
			say(map[string]any{"result": "API Error: " + text, "is_error": true})
		} else if name == "opencode" {
			say(map[string]any{"type": "error", "error": map[string]any{"type": "provider.no-route",
				"message": "Model unavailable: " + model}})
		} else {
			fmt.Fprintln(os.Stderr, "Error: "+text)
		}
		return 1
	}
	if strings.Contains(prompt, "Generate exactly one raster image") {
		fakeImage(name, fakeSetting(key+"_IMAGE", "ok"), prompt)
	}

	answer := fmt.Sprintf("%s:%s finished the task", name, model)
	switch fakeSetting(key, "ok") {
	case "slow":
		time.Sleep(60 * time.Second)
	case "edit":
		os.WriteFile("touched-by-"+name+".txt", []byte("x"), 0o644)
	case "limit":
		text := "You've hit your usage limit. Try again in 45 minutes."
		if name == "claude" {
			say(map[string]any{"result": text, "is_error": true})
		} else if name == "opencode" {
			say(map[string]any{"type": "error", "error": map[string]any{"type": "rate_limit", "message": text}})
		} else {
			fmt.Fprintln(os.Stderr, text)
		}
		return 1
	case "error_noise": // a failure whose log happens to talk about some other "model"
		fmt.Fprint(os.Stderr, "running tests...\nError: User model not found in database\nboom: tests crashed the CLI\n")
		return 2
	case "error":
		fmt.Fprintln(os.Stderr, "boom: something unrelated broke")
		return 2
	}

	switch name {
	case "claude":
		say(map[string]any{"type": "result", "result": answer, "is_error": false})
	case "codex":
		os.WriteFile(value("-o", ""), []byte(answer), 0o644)
		fmt.Println("noise that is not the answer")
	case "agy":
		say(map[string]any{"status": "OK", "response": answer})
	case "cursor-agent":
		say(map[string]any{"result": answer})
	case "opencode":
		say(map[string]any{"type": "step_start", "part": map[string]any{"type": "step-start", "messageID": "msg_1"}})
		say(map[string]any{"type": "text", "part": map[string]any{"type": "text", "messageID": "msg_1", "text": answer}})
		say(map[string]any{"type": "step_finish", "part": map[string]any{"type": "step-finish", "reason": "stop"}})
	default:
		fmt.Println("\x1b[32m" + answer + "\x1b[0m")
	}
	return 0
}

// fakeAppServer answers Codex's JSON-RPC calls over stdio until stdin closes.
func fakeAppServer(say func(any)) int {
	scanner := bufio.NewScanner(os.Stdin)
	for scanner.Scan() {
		var msg map[string]any
		if json.Unmarshal(scanner.Bytes(), &msg) != nil {
			continue
		}
		result := map[string]any{}
		switch msg["method"] {
		case "model/list":
			data := []map[string]any{}
			for _, m := range strings.Split(fakeSetting("CODEX_MODELS", "gpt-6-astra,gpt-6.1-sol,gpt-6-luna,gpt-5.6-sol"), ",") {
				data = append(data, map[string]any{"id": m, "model": m, "displayName": strings.ToUpper(m)})
			}
			result["data"] = append(data, map[string]any{"id": "internal-x", "model": "internal-x", "hidden": true})
		case "account/rateLimits/read":
			used, _ := strconv.ParseFloat(fakeSetting("CODEX_USED", "10"), 64)
			result["rateLimits"] = map[string]any{
				"primary":   map[string]any{"usedPercent": used, "resetsAt": nil},
				"secondary": map[string]any{"usedPercent": 5, "resetsAt": nil}}
		}
		say(map[string]any{"id": msg["id"], "result": result})
	}
	return 0
}

func fakeLog(name string, args []string, prompt string) {
	file := os.Getenv(fakeEnv + "LOG")
	if file == "" {
		return
	}
	argv := []string{}
	for _, a := range args {
		if len(a) >= 200 {
			a = a[:60] + "…"
		}
		argv = append(argv, a)
	}
	how := ""
	for _, ln := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(ln, "- How to work") {
			how = ln
			break
		}
	}
	cwd, _ := os.Getwd()
	line, _ := json.Marshal(map[string]any{"cli": name, "argv": argv, "cwd": cwd,
		"prompt_has_brief":    strings.Contains(prompt, "## Task brief"),
		"prompt_has_previous": strings.Contains(prompt, "## Previous attempt"),
		"prompt_read_only":    strings.Contains(prompt, "READ-ONLY run"),
		"how":                 how,
		"expand":              strings.Contains(prompt, "written for a model that is given more latitude")})
	if fh, err := os.OpenFile(file, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		fh.Write(append(line, '\n'))
		fh.Close()
	}
}

// fakeImage does what an image tool would: ok saves a PNG (Codex in its own folder), jpg a
// JPEG under the .png name, svg cheats with text, anything else saves nothing.
func fakeImage(name, kind, prompt string) {
	target := ""
	for _, ln := range strings.Split(prompt, "\n") {
		if _, after, ok := strings.Cut(ln, "Save it as: "); ok {
			target = strings.TrimSpace(after)
			break
		}
	}
	switch {
	case kind == "ok" && name == "codex":
		home, _ := os.UserHomeDir()
		dir := filepath.Join(home, ".codex", "generated_images", "thread-1")
		os.MkdirAll(dir, 0o755)
		os.WriteFile(filepath.Join(dir, "ig_1.png"), png, 0o644)
	case kind == "ok":
		os.WriteFile(target, png, 0o644)
	case kind == "jpg":
		os.WriteFile(target, append([]byte("\xff\xd8\xff\xe0"), []byte(strings.Repeat("0", 32))...), 0o644)
	case kind == "svg":
		os.WriteFile(target, []byte("<svg/>"), 0o644)
	}
}

// fakeName says which CLI this process was started as, if any.
func fakeName() string {
	base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	if _, known := fakeKeys[base]; known {
		return base
	}
	return ""
}
