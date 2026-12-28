package worklog

// End-to-end tests against a made-up home folder that holds a session store for every adapter.
// The test binary also stands in for the provider CLIs that `report` asks (see TestMain).

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
)

var (
	t0      = time.Now().UTC().Truncate(time.Second).Add(-3 * time.Hour)
	home    string
	repo    string
	fakeBin string
	result  digest
	found   = map[string][]*session{}
	faults  = map[string]*stats{}
	cfg     config
	from    time.Time
	to      time.Time
)

func iso(minutes int) string {
	return t0.Add(time.Duration(minutes) * time.Minute).Format("2006-01-02T15:04:05Z")
}

func ms(minutes int) int64 { return t0.Add(time.Duration(minutes) * time.Minute).UnixMilli() }

func must(err error) {
	if err != nil {
		panic(err)
	}
}

func write(path, content string) {
	must(os.MkdirAll(filepath.Dir(path), 0o755))
	must(os.WriteFile(path, []byte(content), 0o644))
}

func writeJSON(path string, value any) {
	data, err := json.Marshal(value)
	must(err)
	write(path, string(data))
}

func writeLines(path string, records ...obj) {
	var b strings.Builder
	for _, r := range records {
		line, err := json.Marshal(r)
		must(err)
		b.Write(append(line, '\n'))
	}
	write(path, b.String())
}

func with(base obj, more obj) obj {
	out := obj{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func gitDo(args ...string) {
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+iso(20), "GIT_COMMITTER_DATE="+iso(20),
		"GIT_CONFIG_GLOBAL="+filepath.Join(home, "no-gitconfig"), "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprint("git ", args, ": ", err, "\n", string(out)))
	}
}

func database(path string, statements ...any) {
	must(os.MkdirAll(filepath.Dir(path), 0o755))
	db, err := sql.Open("sqlite", path)
	must(err)
	defer db.Close()
	for _, s := range statements {
		switch stmt := s.(type) {
		case string:
			_, err = db.Exec(stmt)
		case []any:
			_, err = db.Exec(stmt[0].(string), stmt[1:]...)
		}
		must(err)
	}
}

// -- the fixtures ------------------------------------------------------------------------------

func claudeFixture() {
	base := obj{"sessionId": "c-1", "cwd": repo, "gitBranch": "feat/SHOP-42-cart"}
	user := func(minutes int, content any, more obj) obj {
		return with(with(base, obj{"type": "user", "timestamp": iso(minutes), "message": obj{"role": "user", "content": content}}), more)
	}
	assistant := func(minutes int, more obj, parts ...obj) obj {
		return with(with(base, obj{"type": "assistant", "timestamp": iso(minutes), "message": obj{"role": "assistant", "content": parts}}), more)
	}
	dir := filepath.Join(home, ".claude", "projects", "-code-shop")
	writeLines(filepath.Join(dir, "c-1.jsonl"),
		user(0, "Fix the cart total rounding, token=sk-abcdefghijklmnopqrstuv", nil),
		user(1, "<system-reminder>ignore</system-reminder>", obj{"isMeta": true}),
		assistant(5, nil, obj{"type": "tool_use", "name": "Edit", "input": obj{"file_path": filepath.Join(repo, "cart.ts")}},
			obj{"type": "tool_use", "name": "Bash", "input": obj{"command": "npm test"}}),
		user(6, []obj{{"type": "tool_result", "content": "ok"}}, nil),
		assistant(8, nil, obj{"type": "text", "text": "Rounding fixed and tests pass."}),
		user(9, "<command-name>/worklog</command-name><command-args>today</command-args>", nil),
	)
	// the transcript of a subagent of the same session
	writeLines(filepath.Join(dir, "c-1", "subagents", "agent-a.jsonl"),
		user(3, "explore the repo", obj{"isSidechain": true}),
		assistant(4, obj{"isSidechain": true}, obj{"type": "tool_use", "name": "Write", "input": obj{"file_path": filepath.Join(repo, "notes.md")}}),
	)
}

func codexFixture() {
	dir := filepath.Join(home, ".codex", "sessions", t0.Format("2006"), t0.Format("01"), t0.Format("02"))
	name := t0.Local().Format("rollout-2006-01-02T15-04-05")
	userText := func(minutes int, text string, kind string) obj {
		return obj{"timestamp": iso(minutes), "type": "response_item", "payload": obj{
			"type": "message", "role": "user", "content": []obj{{"type": "input_text", "text": text}},
			"internal_chat_message_metadata_passthrough": obj{"content_item_kinds": []string{kind}}}}
	}
	call := func(minutes int, input string) obj {
		return obj{"timestamp": iso(minutes), "type": "response_item", "payload": obj{"type": "custom_tool_call", "name": "exec", "input": input}}
	}
	writeLines(filepath.Join(dir, name+"-x-1.jsonl"),
		obj{"timestamp": iso(30), "type": "session_meta", "payload": obj{"id": "x-1", "session_id": "x-1", "cwd": repo,
			"thread_source": "user", "git": obj{"branch": "feat/SHOP-42-cart"}}},
		userText(30, "<environment_context>x</environment_context>", "environments.environment_context"),
		userText(31, "Add coupon support", "user.text"),
		call(35, `await tools.apply_patch("*** Begin Patch\n*** Update File: src/coupon.ts\n*** End Patch")`),
		call(36, `text(await tools.exec_command({cmd:"pnpm test"}))`),
		obj{"timestamp": iso(40), "type": "event_msg", "payload": obj{"type": "task_complete", "last_agent_message": "Coupons added."}},
	)
	inherited := userText(33, "inherited", "user.text")
	inherited["metadata"] = obj{"inherited_user_message": true}
	shell, _ := json.Marshal(obj{"command": []string{"bash", "-lc", "go test ./..."}})
	writeLines(filepath.Join(dir, name+"-x-2.jsonl"),
		obj{"timestamp": iso(32), "type": "session_meta", "payload": obj{"id": "x-2", "session_id": "x-1", "cwd": repo,
			"thread_source": "subagent", "agent_nickname": "Gauss"}},
		obj{"timestamp": iso(32), "type": "session_meta", "payload": obj{"id": "x-1", "session_id": "x-1"}},
		inherited,
		obj{"timestamp": iso(34), "type": "response_item", "payload": obj{"type": "function_call", "name": "shell", "arguments": string(shell)}},
		call(34, "*** Add File: "+filepath.Join(repo, "src", "coupon_test.ts")+"\n"),
	)
	writeLines(filepath.Join(home, ".codex", "session_index.jsonl"), obj{"id": "x-1", "thread_name": "Coupons"})
}

func kiroFixture() {
	base := filepath.Join(home, ".kiro", "sessions", "abc")
	tagged := func(minutes int, content string, tags obj) obj {
		return obj{"timestamp": iso(minutes), "payload": obj{"type": "user", "content": content, "_meta": obj{"kiro": tags}}}
	}
	sessions := []struct {
		id      string
		extra   obj
		records []obj
	}{
		{"sess_root", obj{"title": "Checkout flow"}, []obj{
			tagged(60, "Build checkout page", obj{"userMessageTag": "p1"}),
			tagged(61, "Build checkout page", obj{"userMessageTag": "p1b"}),
			tagged(62, "background job finished", obj{"notification": obj{}}),
			{"timestamp": iso(70), "payload": obj{"type": "assistant", "content": "Checkout done."}},
		}},
		{"sess_child", obj{"title": "checkout-impl · code #1", "rootConversationId": "sess_root",
			"_meta": obj{"kiro": obj{"workflow": obj{"workflowName": "checkout-impl"}}}}, []obj{
			{"timestamp": iso(65), "payload": obj{"type": "tool_call", "toolName": "str_replace", "kind": "edit",
				"args": obj{"path": filepath.Join(repo, "checkout.tsx")}}},
			{"timestamp": iso(66), "payload": obj{"type": "tool_call", "toolName": "execute_bash", "kind": "execute",
				"args": obj{"command": "npm run build"}}},
		}},
	}
	for _, s := range sessions {
		dir := filepath.Join(base, s.id)
		writeJSON(filepath.Join(dir, "session.json"), with(obj{"id": s.id, "workspacePaths": []string{repo},
			"createdAt": iso(59), "lastModifiedAt": iso(71)}, s.extra))
		writeLines(filepath.Join(dir, "messages.jsonl"), s.records...)
	}
}

func opencodeFixture() {
	storage := filepath.Join(home, ".local", "share", "opencode", "storage")
	writeJSON(filepath.Join(storage, "session", "proj", "oc-1.json"), obj{"id": "oc-1", "directory": repo, "title": "Refactor api",
		"time": obj{"created": ms(80), "updated": ms(90)}})
	writeJSON(filepath.Join(storage, "message", "oc-1", "m1.json"), obj{"id": "m1", "role": "user", "time": obj{"created": ms(80)}})
	writeJSON(filepath.Join(storage, "message", "oc-1", "m2.json"), obj{"id": "m2", "role": "assistant", "time": obj{"created": ms(85)}})
	writeJSON(filepath.Join(storage, "part", "m1", "p1.json"), obj{"type": "text", "text": "Refactor the api client"})
	writeJSON(filepath.Join(storage, "part", "m2", "p1.json"), obj{"type": "tool", "tool": "edit",
		"state": obj{"input": obj{"filePath": filepath.Join(repo, "api.ts")}}})

	user, _ := json.Marshal(obj{"role": "user"})
	part, _ := json.Marshal(obj{"type": "text", "text": "Write README for SHOP-43"})
	database(filepath.Join(home, ".local", "share", "opencode", "opencode.db"),
		"CREATE TABLE session (id TEXT, directory TEXT, title TEXT, time_created INT, time_updated INT)",
		"CREATE TABLE message (id TEXT, session_id TEXT, time_created INT, data TEXT)",
		"CREATE TABLE part (id TEXT, message_id TEXT, session_id TEXT, data TEXT)",
		[]any{"INSERT INTO session VALUES ('oc-2', ?, 'Docs', ?, ?)", repo, ms(100), ms(110)},
		[]any{"INSERT INTO message VALUES ('m9', 'oc-2', ?, ?)", ms(100), string(user)},
		[]any{"INSERT INTO part VALUES ('p9', 'm9', 'oc-2', ?)", string(part)},
	)
}

// -- protobuf, as Antigravity writes its steps --

func varint(n uint64) []byte {
	var out []byte
	for {
		low := byte(n & 0x7f)
		if n >>= 7; n != 0 {
			out = append(out, low|0x80)
			continue
		}
		return append(out, low)
	}
}

func pb(number int, value any) []byte {
	switch v := value.(type) {
	case int:
		return append(varint(uint64(number)<<3), varint(uint64(v))...)
	case string:
		return pb(number, []byte(v))
	case []byte:
		return append(append(varint(uint64(number)<<3|2), varint(uint64(len(v)))...), v...)
	}
	panic("pb: unknown value")
}

func join(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

func agyFixture() {
	meta := func(minutes int, tool string, args obj) []byte {
		stamp := pb(1, join(pb(1, int(t0.Add(time.Duration(minutes)*time.Minute).Unix())), pb(2, 5)))
		var call []byte
		if tool != "" {
			encoded, _ := json.Marshal(args)
			call = pb(4, join(pb(1, "call-1"), pb(2, tool), pb(3, string(encoded))))
		}
		return join(stamp, pb(3, 4), call)
	}
	steps := []struct {
		kind          int
		meta, payload []byte
	}{
		{14, meta(40, "", nil), join(pb(1, 14), pb(19, pb(2, "add a wishlist button to the product page SHOP-45")))},
		{15, meta(41, "", nil), join(pb(1, 15), pb(20, join(pb(1, ""), pb(3, "thinking about it"))))},
		{5, meta(42, "replace_file_content", obj{"TargetFile": filepath.Join(repo, "wishlist.ts"), "TargetContent": "a"}), pb(1, 5)},
		{5, meta(43, "write_to_file", obj{"TargetFile": filepath.Join(repo, "wishlist.test.ts"), "CodeContent": "b"}), pb(1, 5)},
		{8, meta(44, "view_file", obj{"AbsolutePath": filepath.Join(repo, "cart.ts")}), pb(1, 8)},
		{21, meta(45, "run_command", obj{"CommandLine": "npm run test -- wishlist", "Cwd": repo}), pb(1, 21)},
		{15, meta(46, "", nil), join(pb(1, 15), pb(20, join(pb(1, "Wishlist button added and tested."), pb(3, "t"))))},
		{14, meta(-600, "", nil), join(pb(1, 14), pb(19, pb(2, "an old request outside the range")))},
		{99, []byte{0xff, 0xff, 0xff}, []byte("\x07garbage")},
	}
	uri := "file://" + filepath.ToSlash(repo)
	if !strings.HasPrefix(filepath.ToSlash(repo), "/") {
		uri = "file:///" + filepath.ToSlash(repo)
	}
	statements := []any{
		"CREATE TABLE steps (idx INTEGER, step_type INTEGER, status INTEGER, metadata BLOB, step_payload BLOB)",
		"CREATE TABLE trajectory_metadata_blob (id TEXT, data BLOB)",
		[]any{"INSERT INTO trajectory_metadata_blob VALUES ('main', ?)", pb(1, join(pb(1, uri), pb(2, "x")))},
	}
	for i, s := range steps {
		statements = append(statements, []any{"INSERT INTO steps VALUES (?, ?, 3, ?, ?)", i, s.kind, s.meta, s.payload})
	}
	database(filepath.Join(home, ".gemini", "antigravity-cli", "conversations", "agy-conv-1.db"), statements...)
}

// -- the fake provider CLIs --------------------------------------------------------------------

var fakeNames = []string{"claude", "codex", "agy", "kiro-cli"}

// fakeCLI answers a question the way the real CLI of that name prints its answer. The answer is
// a report section for the project named in the digest; FAKE_ANSWER replaces it, FAKE_FAIL
// makes the CLI fail. Every question is appended to FAKE_LOG.
func fakeCLI(name string, args []string) int {
	value := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	if name == "codex" && len(args) > 0 && args[0] == "app-server" {
		return 0 // no model list: the CLI's own default is used
	}
	if name == "agy" && len(args) > 0 && args[0] == "models" {
		// as `agy models` prints it; Helium's slug carries no version number
		fmt.Println("Fetching available models...\ngemini-4-hydrogen-low\tGemini 4 Hydrogen Low\n" +
			"gemini-helium-medium\tGemini Helium (Medium)\ngemini-helium-low\tGemini Helium (Low)\n" +
			"gemini-pro-orchestrator\tOrchestrator (Carbon)\ngemini-4-carbon-high\tGemini 4 Carbon High")
		return 0
	}
	if name == "kiro-cli" && value("-f") == "json" {
		fmt.Println(`{"models":[{"model_id":"claude-haiku-5.5","rate_multiplier":0.06,"description":"A model"}]}`)
		return 0
	}
	prompt := value("-p")
	if name != "agy" {
		data, _ := io.ReadAll(os.Stdin)
		prompt = string(data)
	}
	if log := os.Getenv("FAKE_LOG"); log != "" {
		line, _ := json.Marshal(obj{"cli": name, "model": value("--model"), "prompt": prompt})
		fh, err := os.OpenFile(log, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			fh.Write(append(line, '\n'))
			fh.Close()
		}
	}
	if os.Getenv("FAKE_FAIL") != "" {
		fmt.Fprintln(os.Stderr, "boom: the provider is having a bad day")
		return 1
	}
	answer := os.Getenv("FAKE_ANSWER")
	switch {
	case answer != "":
	case strings.HasPrefix(prompt, "Translate these two lines"):
		answer = "## İş günlüğü · bugün · ≈1s · 1 proje\nToplam ≈1s aktif · 1 commit"
	case strings.HasPrefix(prompt, "Below is a work report"):
		answer = "**Done**\n- shop: cart total fixed"
	default:
		project := "?"
		if _, after, ok := strings.Cut(prompt, `DIGEST`+"\n"+`{"name":"`); ok {
			project, _, _ = strings.Cut(after, `"`)
		}
		answer = "### " + project + " · ≈1h\n- ✅ SHOP-42 Fixed the cart total (≈20m, 1 commit)"
	}
	switch name {
	case "claude":
		line, _ := json.Marshal(obj{"type": "result", "result": answer, "is_error": false})
		fmt.Println(string(line))
	case "codex":
		os.WriteFile(value("-o"), []byte(answer), 0o644)
	case "agy":
		line, _ := json.Marshal(obj{"status": "SUCCESS", "response": answer + "\n"})
		fmt.Println(string(line))
	default:
		fmt.Println(answer)
	}
	return 0
}

func TestMain(m *testing.M) {
	base := strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe")
	for _, n := range fakeNames {
		if n == base {
			os.Exit(fakeCLI(n, os.Args[1:]))
		}
	}
	tmp, err := os.MkdirTemp("", "worklog-test-")
	must(err)
	tmp, _ = filepath.EvalSymlinks(tmp)
	home, fakeBin = filepath.Join(tmp, "home"), filepath.Join(tmp, "bin")
	must(os.MkdirAll(fakeBin, 0o755))
	self, _ := os.Executable()
	for _, n := range fakeNames {
		if runtime.GOOS == "windows" {
			n += ".exe"
		}
		if os.Link(self, filepath.Join(fakeBin, n)) != nil {
			data, _ := os.ReadFile(self)
			must(os.WriteFile(filepath.Join(fakeBin, n), data, 0o755))
		}
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		os.Setenv(name, home)
	}
	for _, name := range []string{"XDG_DATA_HOME", "XDG_CONFIG_HOME", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "KIRO_HOME",
		"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT"} {
		os.Unsetenv(name)
	}
	os.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))

	repo = filepath.Join(home, "code", "shop")
	must(os.MkdirAll(repo, 0o755))
	gitDo("init", "-q", "-b", "feat/SHOP-42-cart")
	gitDo("config", "user.email", "me@example.com")
	gitDo("config", "user.name", "Me")
	write(filepath.Join(repo, "cart.ts"), "x")
	gitDo("add", ".")
	gitDo("commit", "-qm", "SHOP-42 add cart total")
	claudeFixture()
	codexFixture()
	kiroFixture()
	opencodeFixture()
	agyFixture()

	cfg = loadConfig()
	from, to = t0.Local().Add(-10*time.Minute), t0.Local().Add(3*time.Hour)
	var all []*session
	for i := range adapters {
		a := &adapters[i]
		st := &stats{}
		if root := a.locate(cfg); root != "" {
			found[a.name] = a.collect(root, from, to, cfg, st)
		}
		faults[a.name] = st
		all = append(all, found[a.name]...)
	}
	result = build(all, from, to, cfg, true, "")

	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// -- helpers -----------------------------------------------------------------------------------

func eq(t *testing.T, got, want any, why ...string) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s\n got: %#v\nwant: %#v", strings.Join(why, " "), got, want)
	}
}

func project(t *testing.T) projectOut {
	t.Helper()
	if len(result.Projects) != 1 {
		t.Fatalf("want one project, got %d", len(result.Projects))
	}
	return result.Projects[0]
}

func sessionsOf(t *testing.T, tool string) []sessionOut {
	t.Helper()
	var out []sessionOut
	for _, s := range project(t).Sessions {
		if s.Tool == tool {
			out = append(out, s)
		}
	}
	return out
}

func only(t *testing.T, tool string) sessionOut {
	t.Helper()
	sessions := sessionsOf(t, tool)
	if len(sessions) != 1 {
		t.Fatalf("%s: want one session, got %d", tool, len(sessions))
	}
	return sessions[0]
}

func sorted(list []string) []string {
	out := append([]string{}, list...)
	sort.Strings(out)
	return out
}

func slash(paths ...string) []string {
	out := []string{}
	for _, p := range paths {
		out = append(out, filepath.FromSlash(p))
	}
	return out
}

func run(env []string, args ...string) (int, string, string) {
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		old, had := os.LookupEnv(k)
		os.Setenv(k, v)
		defer func() {
			if had {
				os.Setenv(k, old)
			} else {
				os.Unsetenv(k)
			}
		}()
	}
	var stdout, stderr bytes.Buffer
	code := Main(args, strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// -- the adapters ------------------------------------------------------------------------------

func TestAllSourcesFound(t *testing.T) {
	for _, a := range adapters {
		if len(found[a.name]) == 0 {
			t.Errorf("%s produced no sessions", a.name)
		}
		if len(faults[a.name].errors) > 0 {
			t.Errorf("%s: %v", a.name, faults[a.name].errors)
		}
	}
}

func TestClaude(t *testing.T) {
	s := only(t, "claude")
	eq(t, len(s.Prompts), 1, "meta, sidechain, tool_result and /worklog are not prompts")
	if !strings.Contains(s.Prompts[0], "[REDACTED]") || strings.Contains(s.Prompts[0], "sk-abcdef") {
		t.Fatalf("the token was not masked: %s", s.Prompts[0])
	}
	eq(t, sorted(s.Files), []string{"cart.ts", "notes.md"})
	eq(t, s.Commands, []string{"npm test"})
	eq(t, *s.LastReply, "Rounding fixed and tests pass.")
}

func TestCodexSubagentMerged(t *testing.T) {
	s := only(t, "codex")
	eq(t, *s.Title, "Coupons")
	eq(t, s.Prompts, []string{"Add coupon support"})
	eq(t, sorted(s.Files), slash("src/coupon.ts", "src/coupon_test.ts"))
	eq(t, sorted(s.Commands), []string{"go test ./...", "pnpm test"})
	eq(t, s.Subagents, 1)
	eq(t, s.Subtasks, []string{"Gauss"})
}

func TestKiroWorkflowMerged(t *testing.T) {
	s := only(t, "kiro")
	eq(t, s.Prompts, []string{"Build checkout page"}, "duplicates and notifications dropped")
	eq(t, s.Files, []string{"checkout.tsx"})
	eq(t, s.Commands, []string{"npm run build"})
	eq(t, s.Subtasks, []string{"checkout-impl"})
}

func TestAntigravity(t *testing.T) {
	s := only(t, "agy")
	eq(t, s.Prompts, []string{"add a wishlist button to the product page SHOP-45"})
	eq(t, s.Files, []string{"wishlist.ts", "wishlist.test.ts"}, "edits only, not the file that was read")
	eq(t, s.Commands, []string{"npm run test -- wishlist"})
	eq(t, *s.LastReply, "Wishlist button added and tested.")
	eq(t, len(faults["agy"].errors), 0, "unreadable steps are skipped, not reported as errors")
}

func TestOpencodeFilesAndDatabase(t *testing.T) {
	byTitle := map[string]sessionOut{}
	for _, s := range sessionsOf(t, "opencode") {
		byTitle[*s.Title] = s
	}
	eq(t, byTitle["Refactor api"].Files, []string{"api.ts"})
	eq(t, byTitle["Docs"].Prompts, []string{"Write README for SHOP-43"})
}

func TestProjectLevel(t *testing.T) {
	p := project(t)
	eq(t, p.IsGit, true)
	eq(t, p.Name, "shop")
	eq(t, len(p.Commits), 1)
	eq(t, p.Commits[0].Subject, "SHOP-42 add cart total")
	eq(t, p.IssueKeys[0], "SHOP-42")
	if !has(p.IssueKeys, "SHOP-43") {
		t.Fatalf("SHOP-43 is missing: %v", p.IssueKeys)
	}
	eq(t, p.Tools, []string{"agy", "claude", "codex", "kiro", "opencode"})
	if p.ActiveMinutes <= 0 {
		t.Fatal("no active time")
	}
}

func TestOutOfRangeIsIgnored(t *testing.T) {
	var later []*session
	for i := range adapters {
		if root := adapters[i].locate(cfg); root != "" {
			later = append(later, adapters[i].collect(root, to, to.Add(24*time.Hour), cfg, &stats{})...)
		}
	}
	eq(t, len(build(later, to, to.Add(24*time.Hour), cfg, true, "").Projects), 0)
}

func TestCLI(t *testing.T) {
	code, stdout, stderr := run(nil, "1d")
	eq(t, code, 0, stderr)
	var data digest
	must(json.Unmarshal([]byte(stdout), &data))
	eq(t, data.Totals.Projects, 1)
	eq(t, data.Version, buildinfo.Version())

	code, stdout, _ = run(nil, "--doctor", "--sources", "claude,nope")
	eq(t, code, 0)
	var doctor struct{ Sources []obj }
	must(json.Unmarshal([]byte(stdout), &doctor))
	eq(t, doctor.Sources[0]["status"], "found")
	eq(t, doctor.Sources[1]["status"], "unknown adapter")

	code, _, stderr = run(nil, "--since", "nonsense")
	eq(t, code, 2)
	if !strings.Contains(stderr, "unrecognized time") {
		t.Fatal(stderr)
	}
	code, _, _ = run(nil, "--frobnicate")
	eq(t, code, 2)
}

func TestFlagsInAnyOrder(t *testing.T) {
	o, problem := parse([]string{"report", "--in", "agy", "7d", "--lang=Türkçe", "--no-git", "--idle", "45"})
	eq(t, problem, "")
	eq(t, []any{o.report, o.host, o.spec, o.lang, o.noGit, o.idle}, []any{true, "agy", "7d", "Türkçe", true, 45})
	_, problem = parse([]string{"today", "yesterday"})
	if problem == "" {
		t.Fatal("two ranges were accepted")
	}
}

// -- the report --------------------------------------------------------------------------------

func asked(t *testing.T, log string) []obj {
	t.Helper()
	var out []obj
	data, _ := os.ReadFile(log)
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line != "" {
			var entry obj
			must(json.Unmarshal([]byte(line), &entry))
			out = append(out, entry)
		}
	}
	return out
}

func TestReportIsWrittenByTheSmallModel(t *testing.T) {
	want := map[string]string{"claude": "haiku", "codex": "", "agy": "gemini-helium-low", "kiro": "claude-haiku-5.5"}
	for _, host := range []string{"claude", "codex", "agy", "kiro"} {
		log := filepath.Join(t.TempDir(), "log")
		code, stdout, stderr := run([]string{"FAKE_LOG=" + log}, "report", "1d", "--in", host)
		eq(t, code, 0, host, stdout, stderr)
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if !strings.HasPrefix(lines[0], "## Worklog · ") || !strings.HasSuffix(lines[0], " · 1 project") {
			t.Fatalf("%s: header: %s", host, lines[0])
		}
		if !strings.Contains(stdout, "### shop · ≈1h\n- ✅ SHOP-42 Fixed the cart total") {
			t.Fatalf("%s: the section is missing:\n%s", host, stdout)
		}
		if !strings.Contains(stdout, " · 1 commit · data from Claude Code, Codex, Antigravity, Kiro, OpenCode / OpenChamber") {
			t.Fatalf("%s: closing line:\n%s", host, stdout)
		}
		calls := asked(t, log)
		eq(t, len(calls), 1, host, "one project, one question")
		eq(t, calls[0]["model"], want[host], host)
		prompt := calls[0]["prompt"].(string)
		for _, part := range []string{"RULES", "THE DATA", `DIGEST` + "\n" + `{"name":"shop"`, "Add coupon support"} {
			if !strings.Contains(prompt, part) {
				t.Fatalf("%s: the question lacks %q", host, part)
			}
		}
		if strings.Contains(prompt, "sk-abcdef") {
			t.Fatalf("%s: a secret reached the model", host)
		}
	}
}

func TestReportInAnotherLanguageAndFormat(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	code, stdout, _ := run([]string{"FAKE_LOG=" + log}, "report", "1d", "--in", "claude", "--lang", "Türkçe", "--format", "standup",
		"--note", "only the cart work")
	eq(t, code, 0, stdout)
	if !strings.HasPrefix(stdout, "## İş günlüğü · bugün") || !strings.Contains(stdout, "**Done**\n- shop: cart total fixed") ||
		!strings.Contains(stdout, "Toplam ≈1s aktif") {
		t.Fatalf("translated frame or standup body missing:\n%s", stdout)
	}
	calls := asked(t, log)
	eq(t, len(calls), 3, "the section, the two framing lines, the other format")
	first := calls[0]["prompt"].(string)
	if !strings.Contains(first, "Write in Türkçe.") || !strings.Contains(first, "The user also asked: only the cart work") {
		t.Fatalf("language or note missing from the question:\n%s", first)
	}
	code, stdout, _ = run(nil, "report", "1d", "--in", "claude", "--format", "novel")
	eq(t, code, 2, stdout)
}

func TestReportFallsBackToTheCallingAgent(t *testing.T) {
	for name, env := range map[string][]string{
		"the model fails":       {"FAKE_FAIL=1"},
		"no section comes back": {"FAKE_ANSWER=I cannot help with that."},
		"no CLI":                {"PATH=" + t.TempDir()},
	} {
		code, stdout, _ := run(env, "report", "1d", "--in", "claude", "--no-git")
		eq(t, code, 3, name, stdout)
		if !strings.HasPrefix(stdout, "NEED-REPORT: ") {
			t.Fatalf("%s:\n%s", name, stdout)
		}
		_, after, _ := strings.Cut(stdout, "\nRead ")
		file, _, _ := strings.Cut(after, " and write")
		data, err := os.ReadFile(file)
		must(err)
		os.Remove(file)
		for _, part := range []string{"RULES", "DIGEST", `"name":"shop"`, "## Worklog · "} {
			if !strings.Contains(string(data), part) {
				t.Fatalf("%s: the file lacks %q", name, part)
			}
		}
	}
	code, stdout, _ := run(nil, "report", "1d", "--in", "cursor")
	eq(t, code, 3, stdout)
}

func TestReportWithoutActivity(t *testing.T) {
	code, stdout, _ := run(nil, "report", "2001-01-01", "--in", "claude")
	eq(t, code, 0)
	if !strings.HasPrefix(stdout, "No AI session activity found for Mon 1 Jan 2001.\nSources: Claude Code (found), Codex (found)") {
		t.Fatal(stdout)
	}
}

func TestDigestIsCutToFitTheQuestion(t *testing.T) {
	long := strings.Repeat("word ", 50)
	reply := long + long
	p := projectOut{Name: "big", Sessions: []sessionOut{}}
	for i := 0; i < 40; i++ {
		p.Sessions = append(p.Sessions, sessionOut{Tool: "claude", ID: fmt.Sprint(i), Title: &long, Days: map[string]int{},
			Prompts: []string{long, long, long, long, long, long}, Files: []string{"a", "b", "c", "d", "e"},
			Commands: []string{"npm test"}, LastReply: &reply, Subtasks: []string{}})
	}
	full := fit(p, 1<<30)
	if !strings.Contains(full, `"commands":["npm test"]`) || strings.Contains(full, "detail_omitted") {
		t.Fatal("nothing should be cut when it fits")
	}
	for _, limit := range []int{len(full) / 2, len(full) / 4, len(full) / 6} {
		if cutDown := fit(p, limit); len(cutDown) > limit {
			t.Fatalf("limit %d: still %d bytes", limit, len(cutDown))
		}
	}
	if smallest := fit(p, len(full)/6); !strings.Contains(smallest, `"detail_omitted":true`) || !strings.Contains(smallest, `"name":"big"`) {
		t.Fatal("the oldest sessions should be reduced to title and time")
	}
}

// -- units -------------------------------------------------------------------------------------

func TestFileRecordedThroughASymlinkIsStillRelative(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making a symlink needs a privilege on Windows")
	}
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	real, link := filepath.Join(tmp, "real-proj"), filepath.Join(tmp, "linked-proj")
	must(os.MkdirAll(filepath.Join(real, "src"), 0o755))
	must(os.Symlink(real, link))
	eq(t, rel(filepath.Join(link, "src", "a.py"), real, ""), filepath.Join("src", "a.py"))
	eq(t, rel("src/a.py", real, link), filepath.Join("src", "a.py"))
}

func TestRedact(t *testing.T) {
	if strings.Contains(redact("use ghp_abcdefghijklmnopqrstuvwxyz0123"), "ghp_") {
		t.Fatal("GitHub token")
	}
	eq(t, redact("DB_PASSWORD=hunter22"), "DB_PASSWORD=[REDACTED]")
	eq(t, redact(`API_KEY: "abcd1234" next`), "API_KEY: [REDACTED] next")
	eq(t, redact(`token='abcd1234'`), "token=[REDACTED]")
	if !strings.Contains(redact("https://user:pass@host/x"), "https://[REDACTED]@") {
		t.Fatal("login in a URL")
	}
	if !strings.Contains(redact("Authorization: Bearer abcdefghijklmnopqrstu"), "[REDACTED]") {
		t.Fatal("bearer token")
	}
}

func TestCleanPrompt(t *testing.T) {
	eq(t, cleanPrompt("<system-reminder>x</system-reminder>  hi\n there", 280), "hi there")
	eq(t, cleanPrompt("keep <b>this</b> and <unclosed> too", 280), "keep <b>this</b> and <unclosed> too")
	if cut := cleanPrompt(strings.Repeat("ş", 500), 50); !strings.HasSuffix(cut, "…") || len([]rune(cut)) != 50 {
		t.Fatalf("cut to %d characters", len([]rune(cut)))
	}
	eq(t, looksInjected("<environment_context>x</environment_context>\n<a-b>y</a-b>"), true)
	eq(t, looksInjected("<note>x</note> and a request"), false)
}

func TestRanges(t *testing.T) {
	start, end, err := parseRange("2026-11-01..2026-11-03", "", "")
	must(err)
	eq(t, end.Sub(start), 72*time.Hour)
	start, end, _ = parseRange("2026-11-03", "", "")
	eq(t, end.Sub(start), 24*time.Hour, "a date is that day")
	start, end, _ = parseRange("yesterday", "", "")
	eq(t, end.Sub(start).Round(time.Hour) >= 23*time.Hour && end.Sub(start).Round(time.Hour) <= 25*time.Hour, true)
	start, end, _ = parseRange("7d", "", "")
	if d := end.Sub(start) - 7*24*time.Hour; d < -5*time.Second || d > 5*time.Second {
		t.Fatal(d)
	}
	if _, _, err := parseRange("", "2026-11-03", "2026-11-01"); err == nil {
		t.Fatal("an end before the start was accepted")
	}
}

func TestTimestamps(t *testing.T) {
	want := time.Date(2026, 11, 3, 9, 30, 15, 0, time.UTC)
	for _, value := range []any{"2026-11-03T09:30:15Z", "2026-11-03T09:30:15.123456789Z", "2026-11-03T12:30:15+03:00",
		"2026-11-03 09:30:15", "2026-11-03T09:30:15.5", float64(want.Unix()), float64(want.UnixMilli()), fmt.Sprint(want.Unix())} {
		got, ok := toTime(value)
		if !ok || got.Truncate(time.Second).UTC() != want {
			t.Fatalf("%v → %v", value, got)
		}
	}
	for _, value := range []any{"", "soon", nil, "2026-13-45T00:00:00Z"} {
		if _, ok := toTime(value); ok {
			t.Fatalf("%v was read as a time", value)
		}
	}
}

func TestOwnQuestionsAreNotWork(t *testing.T) {
	at := time.Now()
	asked := &session{tool: "codex", id: "q", cwd: filepath.Join(os.TempDir(), "skillbook-123"), prompts: []string{"You write…"}, events: []time.Time{at}}
	real := &session{tool: "codex", id: "r", cwd: filepath.Join(os.TempDir(), "my-skillbook-notes"), prompts: []string{"fix it"}, events: []time.Time{at}}
	out := build([]*session{asked, real}, at.Add(-time.Hour), at.Add(time.Hour), cfg, false, "")
	eq(t, len(out.Projects), 1)
	eq(t, out.Projects[0].Name, "my-skillbook-notes")
	eq(t, section("Sure:\n### p · ≈1h\n\n- ✅ done\n```", projectOut{}), "### p · ≈1h\n- ✅ done")
	eq(t, section("- 🔍 looked", projectOut{Name: "p", ActiveMinutes: 20}), "### p · ≈20m\n- 🔍 looked")
}

func TestPatchFiles(t *testing.T) {
	eq(t, patchFiles("*** Begin Patch\n*** Update File: src/a.ts\n*** Move to: src/b.ts\n*** End Patch"), []string{"src/a.ts", "src/b.ts"})
	eq(t, patchFiles(`apply_patch("*** Begin Patch\n*** Add File: src/a.ts\n*** End Patch")`), []string{"src/a.ts"}, "inside a string")
	eq(t, patchFiles("*** Add File: C:\\repo\\notes\\new.ts\n"), []string{`C:\repo\notes\new.ts`}, "a Windows path")
	eq(t, patchFiles(`apply_patch("*** Delete File: C:\\repo\\notes\\old.ts\n*** End Patch")`), []string{`C:\repo\notes\old.ts`},
		"a Windows path inside a string")
	eq(t, len(patchFiles("no patch here")), 0)
}

func TestActiveMinutes(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []time.Time{base, base.Add(10 * time.Minute), base.Add(20 * time.Minute), // a burst of 20 minutes
		base.Add(3 * time.Hour)} // one event on its own
	eq(t, activeMinutes(events, 30, 5), 20+2*5)
}

func TestGlobAndDurations(t *testing.T) {
	eq(t, glob("*/scratch/*", "/home/me/scratch/x/y"), true, "* crosses folders")
	eq(t, glob("tmp-?", "tmp-1"), true)
	eq(t, glob("[!a]bc", "abc"), false)
	eq(t, glob("shop", "shop.old"), false)
	eq(t, []string{minutes(3), minutes(58), minutes(80), minutes(120)}, []string{"≈5m", "≈1h", "≈1h 20m", "≈2h"})
}
