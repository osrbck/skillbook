package deepsearch

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The test binary stands in for the four agent CLIs (claude, codex, agy, kiro-cli) as the
// helper calls them: TestMain links it under those names and runs fakeCLI when it is started
// as one of them.
//
// It answers a research prompt with a short document, a review prompt with a review that ends
// in VERDICT lines, and the two `verify` prompts with OK / WEB-OK. Every call is logged to
// DEEPSEARCH_TEST_LOG. The other switches, all prefixed DEEPSEARCH_TEST_:
//
//	<NAME>=fail|limit|nomodel   make that CLI fail in that way (NAME: CLAUDE, CODEX, AGY, KIRO)
//	<NAME>_WEB=no               that CLI has no web search
//	<NAME>_MODELS=a,b           what that CLI lists (CODEX, AGY, KIRO; a trailing ! marks a preview)
//	NOMODEL=<slug,…>            these models are refused by every CLI
//	OLD=1                       the CLIs reject the newer flags
//	REVISE=researcher-1,…       who the first review sends back (default: researcher-1; none: nobody)
//	PANEL_REVISE=…              who the second panel sends back (default: nobody)
//	SHORT=1                     answers are too short to count
//	DEAD_LINK=<url>             researchers also cite this link
//	WRITER_INVENTS=1            the writer cites a source nobody on the team cited

const fakeEnv = "DEEPSEARCH_TEST_"

var (
	fakeNames  = []string{"claude", "codex", "agy", "kiro-cli"}
	assignment = regexp.MustCompile(`YOUR ASSIGNMENT: you are (\S+)`)
	shownDoc   = regexp.MustCompile(`(?m)^===== (researcher-\d+) =====$`)
)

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

func fakeList(name, fallback string) []string {
	v, set := os.LookupEnv(fakeEnv + name)
	if !set {
		v = fallback
	}
	var items []string
	for _, i := range strings.Split(v, ",") {
		if i != "" && i != "none" {
			items = append(items, i)
		}
	}
	return items
}

func fakeSay(v any) {
	line, _ := json.Marshal(v)
	fmt.Println(string(line))
}

// fakeListing answers the calls that ask a CLI for its version or its models.
func fakeListing(name string, args []string) bool {
	first := ""
	if len(args) > 0 {
		first = args[0]
	}
	switch {
	case first == "--version":
		fmt.Printf("%s 9.9.9 (fake)\n", name)
	case name == "codex" && first == "app-server":
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var msg map[string]any
			if json.Unmarshal(scanner.Bytes(), &msg) != nil {
				continue
			}
			result := map[string]any{}
			if msg["method"] == "model/list" {
				data := []map[string]any{}
				for _, m := range fakeList("CODEX_MODELS", "gpt-6-astra,gpt-6.1-sol,gpt-6-luna") {
					data = append(data, map[string]any{"id": m, "model": m})
				}
				result["data"] = data
			}
			fakeSay(map[string]any{"id": msg["id"], "result": result})
		}
	case name == "agy" && first == "models":
		for _, m := range fakeList("AGY_MODELS", "gemini-4-argon-medium,gemini-4-argon-high,gemini-3.8-flash-high,gemini-3.8-flash-low,gemini-3.5-flash-lite") {
			fmt.Printf("%s\t%s\n", m, strings.ReplaceAll(m, "-", " "))
		}
	case name == "kiro-cli" && contains(args, "--list-models"):
		rows := []map[string]any{{"model_name": "auto", "model_id": "auto", "description": "Models chosen by task"}}
		for _, id := range fakeList("KIRO_MODELS", "claude-opus-5.5,claude-opus-5,claude-opus-4.8,claude-sonnet-5.5,claude-haiku-5.5,qwen3-next!") {
			description := "A model"
			if strings.HasSuffix(id, "!") {
				description = "Experimental preview"
			}
			id = strings.TrimSuffix(id, "!")
			rows = append(rows, map[string]any{"model_name": id, "model_id": id, "description": description})
		}
		fakeSay(map[string]any{"models": rows, "default_model": "auto"})
	default:
		return false
	}
	return true
}

// fakeAnswer is the document a prompt gets.
func fakeAnswer(name, key, prompt, model, agent string) string {
	env := func(n string) string { return os.Getenv(fakeEnv + n) }
	switch {
	case strings.Contains(prompt, "single word OK"):
		return "OK"
	case strings.Contains(prompt, "WEB-OK"):
		if env(key+"_WEB") == "no" {
			return "NO-WEB"
		}
		return "WEB-OK 3.14.2"
	case env("SHORT") != "" && agent != "":
		return "Too short."
	case agent == "writer-1":
		invented := ""
		if env("WRITER_INVENTS") != "" {
			invented = " ([Invented](https://invented.example.com/x))"
		}
		return fmt.Sprintf("# Cells last longer than expected\n\nWritten on %s. %s ([Example](https://example.org))%s\n\n## How this was researched\nBy a team.\n",
			model, strings.Repeat("The answer first. ", 12), invented)
	case strings.Contains(prompt, "# Reviewer"):
		back := fakeList("REVISE", "researcher-1")
		if strings.Contains(prompt, "# Second panel") {
			back = fakeList("PANEL_REVISE", "")
		}
		seen, shown := map[string]bool{}, []string{}
		for _, m := range shownDoc.FindAllStringSubmatch(prompt, -1) {
			if !seen[m[1]] {
				seen[m[1]] = true
				shown = append(shown, m[1])
			}
		}
		sort.Strings(shown)
		answer := fmt.Sprintf("# Review\n\n## Overall\nBy %s on %s. %s\n\n", agent, model, strings.Repeat("The team has covered the question. ", 6))
		rulings := []string{}
		for _, r := range shown {
			ruling := "accept"
			if contains(back, r) {
				ruling = "revise"
				answer += fmt.Sprintf("## %s\nSolid: the sources.\nProblems:\n1. [must] \"a claim\" → unsupported → cite it\n\n", r)
			}
			rulings = append(rulings, fmt.Sprintf("VERDICT %s: %s", r, ruling))
		}
		return answer + "## Verdicts\n" + strings.Join(rulings, "\n")
	}
	revised, changes := "", ""
	if strings.Contains(prompt, "# Revision") {
		revised, changes = " REVISED.", "\n## Changes\n- a claim → cited\n"
	}
	dead := ""
	if link := env("DEAD_LINK"); link != "" {
		dead = fmt.Sprintf("\n- another — [Gone](%s)", link)
	}
	return fmt.Sprintf("# Findings of %s\n\n## Hypothesis\nSupported: written on %s by %s.%s\n\n## Question one\n\n### Takeaway\nTAKEAWAY-OF-%s. %s\n\n"+
		"### Cited findings\n- CITED-FINDING %s — [Example, 2026](https://example.org)%s\n\n### Inferences\n- INFERENCE\n\n### Gaps\n- GAP-OF-%s\n%s",
		agent, model, name, revised, agent, strings.Repeat("It holds. ", 12), strings.Repeat("with detail ", 8), dead, agent, changes)
}

func fakeCLI(name string, args []string) int {
	if fakeListing(name, args) {
		return 0
	}
	value := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	env := func(n string) string { return os.Getenv(fakeEnv + n) }
	key := strings.ToUpper(strings.TrimSuffix(name, "-cli"))

	// -- one question, one answer --
	if env("OLD") != "" {
		for _, newer := range []string{"--tools", "--search", "--effort", "--trust-tools=*web*,web_search,web_fetch"} {
			if contains(args, newer) {
				fmt.Fprintf(os.Stderr, "error: unknown option '%s'\n", newer)
				return 2
			}
		}
	}
	prompt, fromFile := value("-p"), false
	if name != "agy" {
		data, _ := io.ReadAll(os.Stdin)
		prompt = string(data)
	} else if data, err := os.ReadFile("PROMPT.md"); err == nil && strings.Contains(prompt, "PROMPT.md") {
		prompt, fromFile = string(data), true
	}
	model, agent := value("--model"), ""
	if m := assignment.FindStringSubmatch(prompt); m != nil {
		agent = m[1]
	}
	if strings.HasPrefix(prompt, "# Writer") {
		agent = "writer-1"
	}
	stage := "ping"
	switch {
	case agent == "writer-1":
		stage = "write"
	case strings.Contains(prompt, "# Second panel"):
		stage = "panel"
	case strings.Contains(prompt, "# Reviewer"):
		stage = "review"
	case strings.Contains(prompt, "# Revision"):
		stage = "revise"
	case agent != "":
		stage = "research"
	}
	if logFile := env("LOG"); logFile != "" {
		argv := []string{}
		for _, a := range args {
			if runeLen(a) >= 300 {
				a = cut(a, 80) + "…"
			}
			argv = append(argv, a)
		}
		dir, _ := os.Getwd()
		line, _ := json.Marshal(map[string]any{"cli": name, "argv": argv, "cwd": dir, "model": model, "agent": agent,
			"from_file": fromFile, "chars": runeLen(prompt), "stage": stage})
		if fh, err := os.OpenFile(logFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			fh.Write(append(line, '\n'))
			fh.Close()
		}
	}

	switch mode := env(key); {
	case mode == "fail":
		fmt.Fprintln(os.Stderr, "boom: the provider is having a bad day")
		return 1
	case mode == "limit":
		fmt.Fprintln(os.Stderr, "You have hit your usage limit. Try again later.")
		return 1
	case mode == "nomodel" || (model != "" && contains(fakeList("NOMODEL", ""), model)):
		fmt.Fprintf(os.Stderr, "The model `%s` does not exist or you do not have access to it.\n", model)
		return 1
	}

	answer := fakeAnswer(name, key, prompt, model, agent)
	switch name {
	case "claude":
		fakeSay(map[string]any{"type": "result", "result": answer, "is_error": false})
	case "codex":
		os.WriteFile(value("-o"), []byte(answer), 0o644)
		fmt.Println("tokens used: 123")
	case "agy":
		fakeSay(map[string]any{"status": "SUCCESS", "response": answer + "\n"})
	default:
		fmt.Println("\x1b[32m> \x1b[0m" + answer)
	}
	return 0
}
