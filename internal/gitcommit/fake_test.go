package gitcommit

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// The test binary stands in for the four agent CLIs (claude, codex, agy, kiro-cli) as
// `gitcommit run` calls them: TestMain copies it under those names and runs fakeCLI when it is
// started as one of them.
//
// It answers a plan prompt with one commit for every path under CHANGES, unless FAKE_ANSWERS
// names a file with answers to give in turn (separated by a line of `---`). Every call is
// logged to FAKE_LOG. FAKE_<NAME>=fail makes the CLI fail; FAKE_OLD=1 makes it reject newer
// flags.

var fakeNames = []string{"claude", "codex", "agy", "kiro-cli"}

var changeNote = regexp.MustCompile(`  \((new|changed|deleted|renamed|copied)[^)]*\)$`)

func fakeCLI(name string, args []string) int {
	has := func(flag string) bool {
		for _, a := range args {
			if a == flag {
				return true
			}
		}
		return false
	}
	value := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	list := func(env, fallback string) []string {
		v := os.Getenv(env)
		if v == "" {
			v = fallback
		}
		var items []string
		for _, i := range strings.Split(v, ",") {
			if i != "" {
				items = append(items, i)
			}
		}
		return items
	}
	say := func(v any) {
		line, _ := json.Marshal(v)
		fmt.Println(string(line))
	}

	// -- model listings --
	if name == "codex" && len(args) > 0 && args[0] == "app-server" {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var msg map[string]any
			if json.Unmarshal(scanner.Bytes(), &msg) != nil {
				continue
			}
			if msg["method"] != "model/list" {
				say(M{"id": msg["id"], "result": M{}})
				continue
			}
			var data []M
			for _, m := range list("FAKE_CODEX_MODELS", "gpt-5.6-luna,gpt-5.6-terra,gpt-6-luna") {
				data = append(data, M{"id": m, "model": m})
			}
			data = append(data, M{"id": "internal-luna-9", "model": "internal-luna-9", "hidden": true})
			say(M{"id": msg["id"], "result": M{"data": data}})
		}
		return 0
	}
	if name == "agy" && len(args) > 0 && args[0] == "models" {
		fmt.Println("Fetching available models...")
		for _, m := range list("FAKE_AGY_MODELS", "gemini-4-argon-high,gemini-3.8-flash-high,gemini-3.8-flash-low") {
			fmt.Printf("%s\t%s\n", m, strings.ReplaceAll(m, "-", " "))
		}
		return 0
	}
	if name == "kiro-cli" && has("--list-models") {
		rows := []M{{"model_name": "auto", "model_id": "auto", "description": "Models chosen by task", "rate_multiplier": 1.0}}
		for _, item := range list("FAKE_KIRO_MODELS", "claude-opus-5.5=2.0,claude-haiku-5.5=0.06,claude-haiku-4.5=0.4,qwen3-coder-next=0.05!") {
			id, rate, _ := strings.Cut(item, "=")
			description := "A model"
			if strings.HasSuffix(rate, "!") {
				description = "Experimental preview"
			}
			multiplier, _ := strconv.ParseFloat(strings.TrimSuffix(rate, "!"), 64)
			rows = append(rows, M{"model_name": id, "model_id": id, "rate_multiplier": multiplier, "description": description})
		}
		say(M{"models": rows, "default_model": "auto"})
		return 0
	}

	// -- one question, one answer --
	if os.Getenv("FAKE_OLD") != "" {
		for _, newer := range []string{"--no-session-persistence", "--ephemeral", "--trust-tools=", "--effort"} {
			if has(newer) {
				fmt.Fprintf(os.Stderr, "error: unknown option '%s'\n", newer)
				return 1
			}
		}
	}
	prompt := value("-p")
	if name != "agy" {
		data, _ := io.ReadAll(os.Stdin)
		prompt = string(data)
	}
	if logFile := os.Getenv("FAKE_LOG"); logFile != "" {
		argv := []string{}
		for _, a := range args {
			if len(a) >= 300 {
				a = a[:80] + "…"
			}
			argv = append(argv, a)
		}
		cwd, _ := os.Getwd()
		line, _ := json.Marshal(M{"cli": name, "argv": argv, "cwd": cwd, "model": value("--model"), "prompt": prompt})
		fh, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fh.Write(append(line, '\n'))
			fh.Close()
		}
	}
	key := strings.ToUpper(strings.TrimSuffix(name, "-cli"))
	if os.Getenv("FAKE_"+key) == "fail" {
		fmt.Fprintln(os.Stderr, "boom: the provider is having a bad day")
		return 1
	}

	answer := ""
	if script := os.Getenv("FAKE_ANSWERS"); script != "" {
		data, _ := os.ReadFile(script)
		answers := strings.Split(string(data), "\n---\n")
		counter := script + ".n"
		seen, _ := os.ReadFile(counter)
		n, _ := strconv.Atoi(string(seen))
		os.WriteFile(counter, []byte(strconv.Itoa(n+1)), 0o644)
		answer = answers[min(n, len(answers)-1)]
	} else {
		paths := []string{}
		if _, after, ok := strings.Cut(prompt, "\nCHANGES\n"); ok {
			section, _, _ := strings.Cut(after, "\nDIFF\n")
			for _, ln := range strings.Split(section, "\n") {
				if strings.TrimSpace(ln) != "" {
					paths = append(paths, changeNote.ReplaceAllString(ln, ""))
				}
			}
		}
		subject := os.Getenv("FAKE_SUBJECT")
		if subject == "" {
			subject = "feat: update the project"
		}
		plan, _ := json.Marshal(M{"commits": []M{{"subject": subject, "body": []string{}, "paths": paths}}})
		answer = string(plan)
	}

	switch name {
	case "claude":
		say(M{"type": "result", "result": answer, "is_error": false})
	case "codex":
		os.WriteFile(value("-o"), []byte(answer), 0o644)
		fmt.Println("tokens used: 123")
	case "agy":
		say(M{"status": "SUCCESS", "response": answer + "\n"})
	default:
		fmt.Println("\x1b[32m> Here is the plan:\x1b[0m\n```json\n" + answer + "\n```")
	}
	return 0
}

// fakeName says which CLI this process was started as, if any.
func fakeName() string {
	base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	for _, n := range fakeNames {
		if n == base {
			return n
		}
	}
	return ""
}
