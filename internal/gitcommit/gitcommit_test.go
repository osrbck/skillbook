package gitcommit

// End-to-end tests against throwaway repositories and bare remotes. The helper is run as its
// own process (this test binary, started again), so nothing is shared between a test and the
// code it checks but the command line.
//
//	go test ./internal/gitcommit

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"
)

const (
	asCLI = "GITCOMMIT_TEST_AS_CLI"
	name  = "Ada Lovelace"
	email = "ada@example.com"
)

// Built at run time so that no scanner (ours or a host's) sees a token in this file.
var (
	awsKey  = "AKIA" + "ABCDEFGHIJKLMNOP"
	ghToken = "ghp_" + strings.Repeat("a1B2c3D4e5F6g7H8i9J0", 2)
)

var fakeBin string // a folder with this binary under the names of the four agent CLIs

func TestMain(m *testing.M) {
	if os.Getenv(AskpassEnv) != "" { // started by git as its password program: answer nothing
		return
	}
	if fake := fakeName(); fake != "" {
		os.Exit(fakeCLI(fake, os.Args[1:]))
	}
	if os.Getenv(asCLI) != "" {
		os.Exit(Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	dir, err := os.MkdirTemp("", "gitcommit-fakes-")
	if err != nil {
		panic(err)
	}
	fakeBin = dir
	self, _ := os.Executable()
	for _, n := range fakeNames {
		if runtime.GOOS == "windows" {
			n += ".exe"
		}
		if os.Link(self, filepath.Join(dir, n)) != nil {
			data, _ := os.ReadFile(self)
			if err := os.WriteFile(filepath.Join(dir, n), data, 0o755); err != nil {
				panic(err)
			}
		}
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// -- helpers -----------------------------------------------------------------------------------

type kit struct {
	*testing.T
	tmp, repo string
	env       map[string]string
}

type obj = map[string]any

func setup(t *testing.T) *kit {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(tmp, "home")
	scratch := filepath.Join(tmp, "tmp")
	os.MkdirAll(home, 0o755)
	os.MkdirAll(scratch, 0o755)
	k := &kit{T: t, tmp: tmp, env: map[string]string{
		"PATH": os.Getenv("PATH"), "HOME": home, "USERPROFILE": home, "TMPDIR": scratch, "TEMP": scratch, "TMP": scratch,
		"XDG_CONFIG_HOME": filepath.Join(home, ".config"), "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL": filepath.Join(home, ".gitconfig"), asCLI: "1",
	}}
	for _, keep := range []string{"SystemRoot", "ComSpec", "PATHEXT", "SYSTEMDRIVE"} { // Windows cannot start a program without these
		if v := os.Getenv(keep); v != "" {
			k.env[keep] = v
		}
	}
	k.repo = k.newRepo("app", true, "chore: start the project")
	return k
}

func (k *kit) environ(extra map[string]string) []string {
	var env []string
	for key, v := range k.env {
		if _, replaced := extra[key]; !replaced {
			env = append(env, key+"="+v)
		}
	}
	for key, v := range extra {
		env = append(env, key+"="+v)
	}
	return env
}

func (k *kit) dir(d string) string {
	if d == "" {
		return k.repo
	}
	return d
}

// gitTry runs git in dir ("" is the test's repository) and says whether it worked.
func (k *kit) gitTry(dir string, env map[string]string, args ...string) (string, bool) {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = k.dir(dir), k.environ(env)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err == nil
}

func (k *kit) git(dir string, args ...string) string {
	k.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = k.dir(dir), k.environ(nil)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		k.Fatalf("git %s failed: %s", strings.Join(args, " "), stderr.String())
	}
	return strings.TrimSpace(string(out))
}

func (k *kit) newRepo(dirName string, withIdentity bool, commits ...string) string {
	k.Helper()
	dir := filepath.Join(k.tmp, dirName)
	os.MkdirAll(dir, 0o755)
	k.git(dir, "init", "-q", "-b", "main")
	if withIdentity {
		k.git(dir, "config", "user.name", name)
		k.git(dir, "config", "user.email", email)
	}
	for i, subject := range commits {
		k.write(dir, fmt.Sprintf("seed%d.txt", i), fmt.Sprintf("seed %d\n", i))
		k.git(dir, "add", "-A")
		k.git(dir, "-c", "user.name="+name, "-c", "user.email="+email, "commit", "-qm", subject)
	}
	return dir
}

// raw runs the helper and returns its exit code and what it printed.
func (k *kit) raw(dir string, env map[string]string, args ...string) (int, string) {
	k.Helper()
	self, _ := os.Executable()
	cmd := exec.Command(self, args...)
	cmd.Dir, cmd.Env = k.dir(dir), k.environ(env)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		k.Fatalf("cannot run the helper: %v", err)
	}
	return cmd.ProcessState.ExitCode(), string(out) + stderr.String()
}

// cli runs the helper and reads the JSON it printed.
func (k *kit) cli(dir string, env map[string]string, args ...string) (int, obj) {
	k.Helper()
	code, out := k.raw(dir, env, args...)
	var data obj
	if err := json.Unmarshal([]byte(out), &data); err != nil {
		k.Fatalf("not JSON (exit %d): %s", code, out)
	}
	return code, data
}

func (k *kit) write(repo, rel, content string) string {
	k.Helper()
	file := filepath.Join(k.dir(repo), filepath.FromSlash(rel))
	os.MkdirAll(filepath.Dir(file), 0o755)
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		k.Fatal(err)
	}
	return file
}

func (k *kit) script(file, content string) {
	k.Helper()
	if err := os.WriteFile(file, []byte(content), 0o755); err != nil {
		k.Fatal(err)
	}
}

func (k *kit) head(repo string) string { return k.git(repo, "rev-parse", "HEAD") }

func (k *kit) log(repo, format string) []string {
	return lines(k.git(repo, "log", "--format="+format, "HEAD"))
}

// remote makes a bare repository standing in for GitHub, GitLab or any other server.
func (k *kit) remote(dirName string) string {
	dir := filepath.Join(k.tmp, dirName)
	k.git(k.tmp, "init", "-q", "--bare", "-b", "main", dir)
	return dir
}

func (k *kit) remoteLog(origin, branch string) []string {
	out, _ := k.gitTry(origin, nil, "log", "--format=%s", branch)
	return lines(out)
}

func lines(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	return strings.Split(strings.ReplaceAll(strings.TrimSpace(s), "\r\n", "\n"), "\n")
}

// eq compares after a trip through JSON, so that 1 and 1.0, []string and []any are the same.
func eq(t testing.TB, got, want any, why ...any) {
	t.Helper()
	norm := func(v any) any {
		data, _ := json.Marshal(v)
		var out any
		json.Unmarshal(data, &out)
		return out
	}
	if !reflect.DeepEqual(norm(got), norm(want)) {
		t.Errorf("%s\n got: %v\nwant: %v", fmt.Sprint(why...), got, want)
	}
}

func has(t testing.TB, text, part string, why ...any) {
	t.Helper()
	if !strings.Contains(text, part) {
		t.Errorf("%s\nmissing %q in:\n%s", fmt.Sprint(why...), part, text)
	}
}

func hasNot(t testing.TB, text, part string, why ...any) {
	t.Helper()
	if strings.Contains(text, part) {
		t.Errorf("%s\nunexpected %q in:\n%s", fmt.Sprint(why...), part, text)
	}
}

func list(v any) []obj {
	items, _ := v.([]any)
	out := make([]obj, len(items))
	for i, item := range items {
		out[i], _ = item.(obj)
	}
	return out
}

func column(v any, key string) []any {
	out := []any{}
	for _, item := range list(v) {
		out = append(out, item[key])
	}
	return out
}

func words_(v any) string { return fmt.Sprint(v) }

// -- inspect -----------------------------------------------------------------------------------

func TestAPlainFolderIsInitialisedOnRequest(t *testing.T) {
	k := setup(t)
	folder := filepath.Join(k.tmp, "fresh")
	k.write(folder, "main.py", "print(1)\n")
	_, d := k.cli(folder, nil, "inspect")
	eq(t, column(d["blockers"], "code"), []string{"not-a-repository"})
	code, d := k.cli(folder, nil, "init")
	eq(t, []any{code, d["branch"]}, []any{0, "main"})
	k.git(folder, "config", "user.name", name)
	k.git(folder, "config", "user.email", email)
	_, d = k.cli(folder, nil, "inspect")
	eq(t, []any{d["head"], d["first_commit"], d["can_push"], d["blockers"]}, []any{"root", true, false, []any{}})
	code, c := k.cli(folder, nil, "commit", "--subject", "feat: add the entry point", "--", "main.py")
	eq(t, []any{code, c["author"]}, []any{0, name + " <" + email + ">"})
	code, p := k.cli(folder, nil, "push", "--since", "root")
	eq(t, []any{code, p["status"], p["pushed"]}, []any{0, "no-remote", false})
}

func TestInitRefusesAFolderThatIsAlreadyInARepository(t *testing.T) {
	k := setup(t)
	sub := filepath.Join(k.repo, "sub")
	os.MkdirAll(sub, 0o755)
	code, d := k.cli(sub, nil, "init")
	eq(t, []any{code, d["error"]}, []any{2, "already-a-repository"})
}

func TestMissingIdentityIsABlocker(t *testing.T) {
	k := setup(t)
	repo := k.newRepo("anon", false)
	k.write(repo, "a.txt", "x\n")
	_, d := k.cli(repo, nil, "inspect")
	eq(t, column(d["blockers"], "code"), []string{"no-identity"})
	code, d := k.cli(repo, nil, "commit", "--subject", "feat: add a", "--", "a.txt")
	eq(t, []any{code, d["error"]}, []any{2, "no-identity"})
}

func TestChangesAndTotals(t *testing.T) {
	k := setup(t)
	k.write("", "seed0.txt", "seed 0\nmore\n")
	k.write("", "src/new.py", "a\nb\nc\n")
	k.write("", "notes.md", "one\n")
	k.git("", "add", "notes.md")
	_, d := k.cli("", nil, "inspect")
	by := map[string]obj{}
	for _, c := range list(d["changes"]) {
		by[c["path"].(string)] = c
	}
	eq(t, []any{by["seed0.txt"]["change"], by["seed0.txt"]["added"]}, []any{"modified", 1})
	eq(t, []any{by["notes.md"]["change"], by["notes.md"]["staged"]}, []any{"added", true})
	eq(t, []any{by["src/"]["change"], by["src/"]["files"]}, []any{"untracked", 1})
	eq(t, []any{d["staged"], d["nothing_to_commit"], d["flags"], d["blockers"]}, []any{1, false, []any{}, []any{}})
	eq(t, d["head"], k.head(""))
}

func TestRecentHistorySaysWhatIsRecordedAndWhatIsPushed(t *testing.T) {
	k := setup(t)
	k.git("", "remote", "add", "origin", k.remote("origin.git"))
	k.git("", "push", "-q", "-u", "origin", "main")
	k.write("", "src/cart.py", "x\n")
	k.git("", "add", "-A")
	k.git("", "commit", "-qm", "feat(cart): add the cart") // made earlier, by anyone, not pushed
	k.write("", "src/cart.py", "changed in another session\n")
	_, d := k.cli("", nil, "inspect")
	var rows []any
	for _, c := range list(d["recent"]) {
		rows = append(rows, []any{c["subject"], c["pushed"], c["files"]})
	}
	eq(t, rows, []any{[]any{"feat(cart): add the cart", false, []string{"src/cart.py"}},
		[]any{"chore: start the project", true, []string{"seed0.txt"}}})
	eq(t, []any{d["ahead"], column(d["changes"], "path")}, []any{1, []string{"src/cart.py"}})
}

func TestDetachedHeadBlocks(t *testing.T) {
	k := setup(t)
	k.git("", "checkout", "-q", "--detach")
	_, d := k.cli("", nil, "inspect")
	eq(t, column(d["blockers"], "code"), []string{"detached-head"})
	k.write("", "b.txt", "x\n")
	_, d = k.cli("", nil, "commit", "--subject", "feat: add b", "--", "b.txt")
	eq(t, d["error"], "detached-head")
}

// -- flags -------------------------------------------------------------------------------------

func flagSet(d obj) []string {
	var found []string
	for _, f := range list(d["flags"]) {
		found = append(found, fmt.Sprintf("%s: %s", f["path"], f["kind"]))
	}
	sort.Strings(found)
	return found
}

func TestWhatMustStayOutIsFlagged(t *testing.T) {
	k := setup(t)
	k.write("", ".env", "DB=1\n")
	k.write("", ".env.local", "DB=2\n")
	k.write("", ".env.example", "DB=\n")
	k.write("", "deploy/id_rsa", "x\n")
	k.write("", ".DS_Store", "x\n")
	k.write("", "node_modules/pkg/index.js", "x\n")
	k.write("", "config.py", "TOKEN = '"+ghToken+"'\n")
	k.write("", "seed0.txt", "seed 0\naws = "+awsKey+"\n")
	k.write("", "merge.txt", "<<<<<<< HEAD\nmine\n=======\ntheirs\n>>>>>>> other\n")
	k.git("", "add", "merge.txt")
	big, _ := os.Create(filepath.Join(k.repo, "video.bin"))
	big.Truncate(6 * 1024 * 1024)
	big.Close()
	_, d := k.cli("", nil, "inspect")
	eq(t, flagSet(d), []string{".DS_Store: junk", ".env.local: sensitive-file", ".env: sensitive-file",
		"config.py: secret", "deploy/id_rsa: sensitive-file", "merge.txt: conflict-marker", "node_modules/: junk",
		"seed0.txt: secret", "video.bin: large"})
	all, _ := json.Marshal(d)
	hasNot(t, string(all), ghToken, "a secret is never repeated")
	hasNot(t, string(all), awsKey)
	for _, f := range list(d["flags"]) {
		if f["path"] == "seed0.txt" {
			eq(t, []any{f["detail"], f["line"]}, []any{"AWS access key", 2})
		}
	}
}

func TestFilesTheProjectAlreadyTracksAreNotJudgedByName(t *testing.T) {
	k := setup(t)
	k.write("", ".env", "MODE=dev\n")
	k.git("", "add", "-f", ".env")
	k.git("", "commit", "-qm", "chore: track the dev env")
	k.write("", ".env", "MODE=test\n")
	_, d := k.cli("", nil, "inspect")
	eq(t, d["flags"], []any{})
}

func TestCommitRefusesFlaggedPathsUnlessTold(t *testing.T) {
	k := setup(t)
	k.write("", ".env", "DB=1\n")
	k.write("", "ok.txt", "x\n")
	before := k.head("")
	code, d := k.cli("", nil, "commit", "--subject", "chore: add settings", "--", ".env", "ok.txt")
	eq(t, []any{code, d["error"], list(d["flags"])[0]["path"]}, []any{2, "flagged", ".env"})
	eq(t, k.head(""), before)
	eq(t, k.git("", "diff", "--cached", "--name-only"), "", "the index is left clean")
	code, d = k.cli("", nil, "commit", "--subject", "chore: add settings", "--include-flagged", "--", ".env")
	eq(t, []any{code, d["files"]}, []any{0, 1})
}

func TestSensitiveNames(t *testing.T) {
	for file, want := range map[string]bool{".env": true, ".env.local": true, ".ENV.production": true, ".env.example": false,
		".env.local.sample": false, ".env.example.local": true, "id_ed25519": true, "server.pem": true,
		"credentials.json": true, "secrets.yaml": true, "environment.ts": false, "keynote.md": false} {
		if got := sensitiveName(file); got != want {
			t.Errorf("sensitiveName(%q) = %v, want %v", file, got, want)
		}
	}
}

// -- style -------------------------------------------------------------------------------------

func TestConventionalHistoryIsRecognised(t *testing.T) {
	k := setup(t)
	repo := k.newRepo("conv", true, "feat(cart): add coupons", "fix(cart): round totals", "docs: explain setup",
		"feat(api): list invoices", "Merge stuff by hand")
	k.git(repo, "switch", "-qc", "feat/SHOP-42-coupons")
	_, d := k.cli(repo, nil, "inspect")
	s := d["style"].(obj)
	eq(t, []any{s["convention"], s["types"].([]any)[0], s["scopes"].([]any)[0], s["first_letter"]},
		[]any{"conventional", "feat", "cart", "lower"})
	eq(t, []any{s["branch_issue_key"], s["signoff"]}, []any{"SHOP-42", false})
}

func TestTheLanguageOfTheHistoryReachesTheAgentAndTheCommit(t *testing.T) {
	k := setup(t)
	subjects := []string{"feat(sepet): kupon desteği ekle", "fix(sepet): toplam yuvarlamasını düzelt", "docs: kurulum adımlarını açıkla"}
	repo := k.newRepo("tr", true, subjects...)
	_, d := k.cli(repo, nil, "inspect")
	s := d["style"].(obj)
	eq(t, s["convention"], "conventional")
	eq(t, s["examples"], []string{subjects[2], subjects[1], subjects[0]}, "verbatim, newest first")
	eq(t, list(d["recent"])[0]["subject"], subjects[2])
	k.write(repo, "odeme.py", "x\n")
	subject := "feat(ödeme): taksit seçeneği ekle"
	code, c := k.cli(repo, nil, "commit", "--subject", subject, "--", "odeme.py")
	eq(t, []any{code, c["subject"]}, []any{0, subject})
	eq(t, k.log(repo, "%s")[0], subject)
}

func TestPlainHistoryAndNewRepository(t *testing.T) {
	k := setup(t)
	repo := k.newRepo("plain", true, "Add the parser", "Fix a crash on empty input", "Update the readme")
	_, d := k.cli(repo, nil, "inspect")
	s := d["style"].(obj)
	eq(t, []any{s["convention"], s["first_letter"]}, []any{"plain", "upper"})
	_, d = k.cli("", nil, "inspect")
	eq(t, d["style"].(obj)["convention"], "none")
}

func TestSignOffIsLearnedAndAddedAsTheUser(t *testing.T) {
	k := setup(t)
	repo := k.newRepo("dco", true)
	for i := 0; i < 3; i++ {
		k.write(repo, fmt.Sprintf("f%d", i), "x\n")
		k.git(repo, "add", "-A")
		k.git(repo, "commit", "-qsm", fmt.Sprintf("feat: add part %d", i))
	}
	_, d := k.cli(repo, nil, "inspect")
	eq(t, d["style"].(obj)["signoff"], true)
	k.write(repo, "g", "x\n")
	code, c := k.cli(repo, nil, "commit", "--subject", "feat: add g", "--signoff", "--", "g")
	eq(t, code, 0, c)
	has(t, k.git(repo, "log", "-1", "--format=%b"), "Signed-off-by: "+name+" <"+email+">")
	if _, problems := c["problems"]; problems {
		t.Errorf("the user's own sign-off is not a problem: %v", c["problems"])
	}
}

func TestAHistoryWithSeveralScopesIsStillConventional(t *testing.T) {
	k := setup(t)
	for i, s := range []string{"chore(mail, imap): move to the wrapper", "feat(cart): add coupons", "fix: round totals"} {
		k.write("", fmt.Sprintf("h%d.txt", i), "x\n")
		k.git("", "add", "-A")
		k.git("", "commit", "-q", "-m", s)
	}
	_, d := k.cli("", nil, "inspect")
	s := d["style"].(obj)
	eq(t, s["convention"], "conventional")
	has(t, words_(s["scopes"]), "mail, imap")
}

// -- commit ------------------------------------------------------------------------------------

func TestOnlyTheNamedPathsAreCommitted(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	k.write("", "b.txt", "x\n")
	k.git("", "add", "b.txt") // staged by hand before the run
	code, d := k.cli("", nil, "commit", "--subject", "feat: add a", "--", "a.txt")
	eq(t, []any{code, d["files"], d["remaining"]}, []any{0, 1, 1})
	eq(t, k.git("", "show", "--name-only", "--format=", "HEAD"), "a.txt")
	who := name + " <" + email + ">"
	eq(t, k.log("", "%an <%ae>|%cn <%ce>")[0], who+"|"+who)
}

func TestIdentityComesFromGitConfigWhateverTheHostExports(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	robot := map[string]string{"GIT_AUTHOR_NAME": "Robot", "GIT_AUTHOR_EMAIL": "robot@example.com",
		"GIT_COMMITTER_NAME": "Robot", "GIT_COMMITTER_EMAIL": "robot@example.com"}
	code, d := k.cli("", robot, "commit", "--subject", "feat: add a", "--", "a.txt")
	eq(t, code, 0, d)
	eq(t, k.log("", "%an|%ae|%cn|%ce")[0], strings.Join([]string{name, email, name, email}, "|"))
}

func TestMessagesThatBreakTheRulesAreRefused(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	before := k.head("")
	six := []string{"--subject", "feat: add a"}
	for i := 0; i < 6; i++ {
		six = append(six, "--body", fmt.Sprintf("line %d", i))
	}
	cases := []struct {
		args   []string
		expect string
	}{
		{[]string{"--subject", "feat: add a", "--body", "Co-Authored-By: Claude <noreply@anthropic.com>"}, "Co-authored-by"},
		{[]string{"--subject", "feat: add a", "--body", "co-authored-by: Someone Else <s@example.com>"}, "Co-authored-by"},
		{[]string{"--subject", "feat: add a", "--body", "Generated with Claude Code"}, "AI attribution"},
		{[]string{"--subject", "feat: add a", "--body", "\U0001f916 made by a bot"}, "AI attribution"},
		{[]string{"--subject", "feat: add a", "--body", "Signed-off-by: Other <other@example.com>"}, "someone else"},
		{[]string{"--subject", "feat: add a."}, "period"},
		{[]string{"--subject", "feat: " + strings.Repeat("a", 80)}, "characters"},
		{six, "body is 6 lines"},
		{[]string{"--subject", "  "}, "empty"},
	}
	for _, c := range cases {
		code, d := k.cli("", nil, append(append([]string{"commit"}, c.args...), "--", "a.txt")...)
		eq(t, []any{code, d["error"]}, []any{2, "bad-message"}, c.args)
		has(t, words_(d["problems"]), c.expect, c.args)
	}
	eq(t, k.head(""), before, "nothing was committed")
}

func TestASubjectIsMeasuredInCharactersNotBytes(t *testing.T) {
	subject := "chore: " + strings.Repeat("ğüşıöç", 10) // 67 characters, 127 bytes
	if problems := messageProblems(subject, "", nil); len(problems) > 0 {
		t.Errorf("a %d character subject was refused: %v", runeLen(subject), problems)
	}
}

func TestAShortBodyIsAllowed(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	code, d := k.cli("", nil, "commit", "--subject", "feat(api)!: drop the v1 endpoint",
		"--body", "BREAKING CHANGE: use /v2/orders", "--", "a.txt")
	eq(t, code, 0, d)
	eq(t, lines(k.git("", "log", "-1", "--format=%B")),
		[]string{"feat(api)!: drop the v1 endpoint", "", "BREAKING CHANGE: use /v2/orders"})
}

func TestRenameDeletionAndFolder(t *testing.T) {
	k := setup(t)
	os.Rename(filepath.Join(k.repo, "seed0.txt"), filepath.Join(k.repo, "renamed.txt"))
	k.write("", "pkg/one.py", "x\n")
	k.write("", "pkg/two.py", "x\n")
	code, d := k.cli("", nil, "commit", "--subject", "refactor: rename the seed", "--", "seed0.txt", "renamed.txt")
	eq(t, []any{code, d["files"], d["remaining"]}, []any{0, 2, 1})
	code, d = k.cli("", nil, "commit", "--subject", "feat: add pkg", "--", "pkg")
	eq(t, []any{code, d["files"], d["remaining"]}, []any{0, 2, 0})
}

func TestStagedModeCommitsTheIndexAsItIs(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	k.write("", "b.txt", "x\n")
	k.git("", "add", "a.txt")
	code, d := k.cli("", nil, "commit", "--subject", "feat: add a", "--staged")
	eq(t, []any{code, d["files"], d["remaining"]}, []any{0, 1, 1})
	_, d = k.cli("", nil, "commit", "--subject", "feat: add nothing", "--staged")
	eq(t, d["error"], "nothing-staged")
}

func (k *kit) failingHook() {
	k.script(filepath.Join(k.repo, ".git", "hooks", "pre-commit"), "#!/bin/sh\necho 'lint: 2 errors' >&2\nexit 1\n")
}

func TestAFailingHookIsReportedAndNotBypassed(t *testing.T) {
	k := setup(t)
	k.failingHook()
	k.write("", "a.txt", "x\n")
	before := k.head("")
	code, d := k.cli("", nil, "commit", "--subject", "feat: add a", "--", "a.txt")
	eq(t, []any{code, d["error"]}, []any{2, "commit-failed"})
	has(t, words_(d["output"]), "lint: 2 errors")
	eq(t, k.head(""), before)
	_, d = k.cli("", nil, "inspect")
	eq(t, d["tooling"].(obj)["hooks"], []string{"pre-commit"})
}

func TestPathsWithoutChanges(t *testing.T) {
	k := setup(t)
	code, d := k.cli("", nil, "commit", "--subject", "feat: nothing", "--", "seed0.txt")
	eq(t, []any{code, d["error"]}, []any{2, "nothing-staged"})
	code, d = k.cli("", nil, "commit", "--subject", "feat: nothing", "--", "no-such-file")
	eq(t, []any{code, d["error"]}, []any{2, "bad-path"})
}

func TestFlagsAndPathsInAnyOrder(t *testing.T) {
	k := setup(t)
	k.write("", "a.txt", "x\n")
	k.write("", "-odd.txt", "x\n")
	code, d := k.cli("", nil, "commit", "a.txt", "--subject=feat: add a")
	eq(t, []any{code, d["files"]}, []any{0, 1}, d)
	code, d = k.cli("", nil, "commit", "--subject", "feat: add the odd one", "--", "-odd.txt")
	eq(t, []any{code, d["files"]}, []any{0, 1}, d)
	code, out := k.raw("", nil, "commit", "a.txt")
	eq(t, code, 2, out)
	has(t, out, "commit needs --subject")
	code, out = k.raw("", nil, "run", "--in", "someone-else")
	eq(t, code, 2, out)
}

// -- push --------------------------------------------------------------------------------------

func (k *kit) linked(pushSeed bool) string {
	origin := k.remote("origin.git")
	k.git("", "remote", "add", "origin", origin)
	if pushSeed {
		k.git("", "push", "-q", "-u", "origin", "main")
	}
	return origin
}

func TestPushToTheTrackedBranch(t *testing.T) {
	k := setup(t)
	origin := k.linked(true)
	since := k.head("")
	k.write("", "a.txt", "x\n")
	k.cli("", nil, "commit", "--subject", "feat: add a", "--", "a.txt")
	code, d := k.cli("", nil, "push", "--since", since)
	eq(t, []any{code, d["status"], d["commits"], d["upstream"], d["set_upstream"]}, []any{0, "pushed", 1, "origin/main", false})
	eq(t, k.remoteLog(origin, "main")[0], "feat: add a")
	code, d = k.cli("", nil, "push", "--since", k.head(""))
	eq(t, []any{code, d["status"], d["pushed"]}, []any{0, "up-to-date", false})
}

func TestANewBranchIsPublished(t *testing.T) {
	k := setup(t)
	origin := k.linked(true)
	k.git("", "switch", "-qc", "feat/coupons")
	since := k.head("")
	k.write("", "a.txt", "x\n")
	k.cli("", nil, "commit", "--subject", "feat: add a", "--", "a.txt")
	_, d := k.cli("", nil, "inspect")
	eq(t, []any{d["upstream"], d["remote"], d["can_push"], d["ahead"]}, []any{nil, "origin", true, 1})
	code, d := k.cli("", nil, "push", "--since", since)
	eq(t, []any{code, d["status"], d["upstream"], d["set_upstream"]}, []any{0, "pushed", "origin/feat/coupons", true})
	eq(t, k.remoteLog(origin, "feat/coupons")[0], "feat: add a")
}

func TestFirstPushOfANewProject(t *testing.T) {
	k := setup(t)
	origin := k.linked(false)
	code, d := k.cli("", nil, "push", "--since", "root")
	eq(t, []any{code, d["status"], d["commits"], d["upstream"]}, []any{0, "pushed", 1, "origin/main"})
	eq(t, k.remoteLog(origin, "main"), []string{"chore: start the project"})
}

func TestARemoteThatMovedOnRejectsAndNothingIsForced(t *testing.T) {
	k := setup(t)
	origin := k.linked(true)
	other := filepath.Join(k.tmp, "other")
	k.git(k.tmp, "clone", "-q", origin, other)
	k.write(other, "theirs.txt", "x\n")
	k.git(other, "add", "-A")
	k.git(other, "-c", "user.name=Bob", "-c", "user.email=bob@example.com", "commit", "-qm", "feat: theirs")
	k.git(other, "push", "-q")
	since := k.head("")
	k.write("", "mine.txt", "x\n")
	k.cli("", nil, "commit", "--subject", "feat: mine", "--", "mine.txt")
	code, d := k.cli("", nil, "push", "--since", since)
	eq(t, []any{code, d["status"], d["pushed"], d["unpushed"]}, []any{1, "rejected", false, 1})
	eq(t, k.remoteLog(origin, "main")[0], "feat: theirs")
	eq(t, k.log("", "%s")[0], "feat: mine", "the local commit is kept")
}

func TestACommitWithAttributionIsNeverPushed(t *testing.T) {
	k := setup(t)
	origin := k.linked(true)
	since := k.head("")
	k.write("", "a.txt", "x\n")
	k.git("", "add", "-A")
	k.git("", "commit", "-qm", "feat: add a", "-m", "Co-Authored-By: Claude <noreply@anthropic.com>")
	code, d := k.cli("", nil, "check", "--since", since)
	eq(t, []any{code, d["ok"]}, []any{1, false})
	code, d = k.cli("", nil, "push", "--since", since)
	eq(t, []any{code, d["error"]}, []any{2, "check-failed"})
	has(t, words_(list(d["commits"])[0]["problems"]), "Co-authored-by")
	eq(t, k.remoteLog(origin, "main"), []string{"chore: start the project"})
}

func TestACommitUnderAnotherNameIsNeverPushed(t *testing.T) {
	k := setup(t)
	k.linked(true)
	since := k.head("")
	k.write("", "a.txt", "x\n")
	k.git("", "add", "-A")
	k.git("", "-c", "user.name=Robot", "-c", "user.email=robot@example.com", "commit", "-qm", "feat: add a")
	_, d := k.cli("", nil, "push", "--since", since)
	eq(t, d["error"], "check-failed")
	has(t, words_(list(d["commits"])[0]["problems"]), "the author is Robot")
}

func TestCommitsFromBeforeTheRunAreTheUsersBusiness(t *testing.T) {
	k := setup(t)
	origin := k.linked(true)
	k.write("", "old.txt", "x\n")
	k.git("", "add", "-A")
	k.git("", "commit", "-qm", "Pairing session, a subject that is long and ends with a period, as people write.",
		"-m", "Co-authored-by: Grace Hopper <grace@example.com>")
	since := k.head("")
	k.write("", "new.txt", "x\n")
	k.cli("", nil, "commit", "--subject", "feat: add new", "--", "new.txt")
	code, d := k.cli("", nil, "push", "--since", since)
	eq(t, []any{code, d["status"], d["commits"]}, []any{0, "pushed", 2})
	eq(t, len(k.remoteLog(origin, "main")), 3)
}

func TestAnUnreachableRemoteKeepsTheCommitsLocal(t *testing.T) {
	k := setup(t)
	k.git("", "remote", "add", "origin", filepath.Join(k.tmp, "gone.git"))
	code, d := k.cli("", nil, "push", "--since", "root")
	eq(t, []any{code, d["pushed"]}, []any{1, false})
	has(t, "offline error auth", words_(d["status"]))
	if words_(d["output"]) == "" {
		t.Error("what git said is kept")
	}
}

func TestSeveralRemotesWithoutOriginNeedAChoice(t *testing.T) {
	k := setup(t)
	a, b := k.remote("a.git"), k.remote("b.git")
	k.git("", "remote", "add", "github", a)
	k.git("", "remote", "add", "gitlab", b)
	_, d := k.cli("", nil, "push", "--since", "root")
	eq(t, []any{d["status"], d["pushed"], d["remotes"]}, []any{"which-remote", false, []string{"github", "gitlab"}})
	code, d := k.cli("", nil, "push", "--since", "root", "--remote", "gitlab")
	eq(t, []any{code, d["status"], d["remote"]}, []any{0, "pushed", "gitlab"})
	eq(t, k.remoteLog(b, "main"), []string{"chore: start the project"})
}

func TestRemoteURLs(t *testing.T) {
	for url, want := range map[string][3]string{
		"https://github.com/you/app.git":          {"https", "github.com", "you/app.git"},
		"https://token@gitlab.example.com/a/b/":   {"https", "gitlab.example.com", "a/b"},
		"http://127.0.0.1:8080/team/app.git":      {"http", "127.0.0.1", "team/app.git"},
		"git@github.com:you/app.git":              {"ssh", "github.com", "you/app.git"},
		"ssh://git@host.example.com:2222/you/app": {"ssh", "host.example.com", "you/app"},
		"/srv/git/app.git":                        {"file", "", ""},
		"../app.git":                              {"file", "", ""},
	} {
		kind, host, repoPath := transport(url)
		eq(t, [3]string{kind, host, repoPath}, want, url)
	}
}

// -- signing in --------------------------------------------------------------------------------
//
// A push must not open a password window nobody asked for, and must say why it failed.

type signIn struct {
	*kit
	asked, window string
}

func signInSetup(t *testing.T) *signIn {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in for a desktop password window is a shell script")
	}
	k := setup(t)
	// a git server over HTTP that wants a sign-in and accepts none
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(server.Close)
	k.git("", "remote", "add", "origin", server.URL+"/team/app.git")
	s := &signIn{kit: k, asked: filepath.Join(k.tmp, "asked.txt"), window: filepath.Join(k.tmp, "password-window")}
	// stands in for ksshaskpass, ssh-askpass …
	k.script(s.window, "#!/bin/sh\necho \"$1\" >> "+s.asked+"\necho someone\n")
	return s
}

func (s *signIn) wasAsked() string {
	data, _ := os.ReadFile(s.asked)
	return string(data)
}

func offersAsk(d obj) bool {
	for _, o := range list(d["options"]) {
		if strings.Contains(words_(o["run"]), "`ask`") {
			return true
		}
	}
	return false
}

func TestTheDesktopPasswordWindowIsNotOpenedByAPush(t *testing.T) {
	s := signInSetup(t)
	code, d := s.cli("", map[string]string{"SSH_ASKPASS": s.window}, "push", "--since", "root")
	eq(t, []any{code, d["status"], d["pushed"], d["unpushed"]}, []any{1, "auth", false, 1})
	eq(t, s.wasAsked(), "", "nothing was asked")
	in := d["sign_in"].(obj)
	eq(t, []any{in["transport"], in["host"], in["credential_helpers"], in["password_program"]},
		[]any{"http", "127.0.0.1", []any{}, "password-window"})
	has(t, words_(d["text"]), "no credential helper is configured")
	has(t, words_(d["text"]), "commits are safe locally")
	if !offersAsk(d) {
		t.Errorf("`ask` is offered: %v", d["options"])
	}
}

func TestAskLetsTheWindowAppear(t *testing.T) {
	s := signInSetup(t)
	code, d := s.cli("", map[string]string{"SSH_ASKPASS": s.window}, "push", "--since", "root", "--ask")
	eq(t, []any{code, d["status"]}, []any{1, "auth"})
	has(t, s.wasAsked(), "Username for 'http://127.0.0.1")
	if offersAsk(d) {
		t.Error("`ask` is not offered twice")
	}
}

func TestAPasswordProgramSetUpForGitIsLeftAlone(t *testing.T) {
	s := signInSetup(t)
	_, d := s.cli("", map[string]string{"GIT_ASKPASS": s.window}, "push", "--since", "root")
	eq(t, d["status"], "auth")
	if s.wasAsked() == "" {
		t.Error("GIT_ASKPASS is the user's own setup and is used")
	}
	eq(t, d["sign_in"].(obj)["password_program"], nil)
	os.Remove(s.asked)
	s.git("", "config", "core.askPass", s.window)
	s.cli("", map[string]string{"SSH_ASKPASS": "/nonexistent"}, "push", "--since", "root")
	if s.wasAsked() == "" {
		t.Error("so is core.askPass")
	}
}

func TestAConfiguredHelperIsNamedWhenItHasNothing(t *testing.T) {
	s := signInSetup(t)
	s.git("", "config", "credential.helper", "cache")
	_, d := s.cli("", nil, "push", "--since", "root")
	eq(t, []any{d["status"], d["sign_in"].(obj)["credential_helpers"]}, []any{"auth", []string{"cache"}})
	has(t, words_(d["text"]), "credential helper (cache) had nothing")
}

// -- run ---------------------------------------------------------------------------------------
//
// `run`: one call scans, lets the provider's small model plan, commits, pushes and reports.

type runKit struct {
	*kit
	origin string
}

func runSetup(t *testing.T) *runKit {
	k := setup(t)
	k.env["PATH"] = fakeBin + string(os.PathListSeparator) + k.env["PATH"]
	k.env["FAKE_LOG"] = filepath.Join(k.tmp, "fake.log")
	r := &runKit{kit: k, origin: k.remote("origin.git")}
	k.git("", "remote", "add", "origin", r.origin)
	k.git("", "push", "-q", "-u", "origin", "main")
	return r
}

// calls lists what the fake CLIs were asked, in order.
func (r *runKit) calls() []obj {
	data, _ := os.ReadFile(r.env["FAKE_LOG"])
	calls := []obj{}
	for _, ln := range lines(string(data)) {
		var call obj
		if json.Unmarshal([]byte(ln), &call) == nil {
			calls = append(calls, call)
		}
	}
	return calls
}

func (r *runKit) lastPrompt() obj {
	calls := r.calls()
	for i := len(calls) - 1; i >= 0; i-- {
		if words_(calls[i]["prompt"]) != "" {
			return calls[i]
		}
	}
	r.Fatal("no model was asked")
	return nil
}

// answers makes the fake CLIs give these answers in turn: plans, or text as it is.
func (r *runKit) answers(plans ...any) map[string]string {
	var parts []string
	for _, p := range plans {
		if s, ok := p.(string); ok {
			parts = append(parts, s)
			continue
		}
		data, _ := json.Marshal(p)
		parts = append(parts, string(data))
	}
	file := filepath.Join(r.tmp, fmt.Sprintf("answers%d.txt", len(r.calls())))
	os.WriteFile(file, []byte(strings.Join(parts, "\n---\n")), 0o644)
	return map[string]string{"FAKE_ANSWERS": file}
}

func commit(subject string, paths ...string) obj {
	return obj{"subject": subject, "body": []string{}, "paths": paths}
}

func plan(commits ...obj) obj { return obj{"commits": commits} }

func TestOneCallScansPlansCommitsAndPushes(t *testing.T) {
	r := runSetup(t)
	r.write("", "src/cart.py", "total = 1\n")
	r.write("", "seed0.txt", "seed 0\nmore\n")
	code, out := r.raw("", nil, "run", "--host", "claude")
	eq(t, code, 0, out)
	said := lines(out)
	eq(t, said[0], "Pushed 1 commit to origin/main")
	if !regexp.MustCompile(`^[0-9a-f]{7} feat: update the project$`).MatchString(said[1]) {
		t.Errorf("the second line names the commit: %q", said[1])
	}
	eq(t, len(said), 2, "the report is the whole output")
	call := r.calls()[0]
	eq(t, []any{call["cli"], call["model"]}, []any{"claude", "haiku"})
	has(t, words_(call["argv"]), "--tools")
	if where, _ := filepath.EvalSymlinks(words_(call["cwd"])); where == r.repo {
		t.Error("the model works in an empty folder")
	}
	for _, part := range []string{"RULES", "HISTORY", "chore: start the project", "src/cart.py  (new)", "seed0.txt  (changed)", "+total = 1"} {
		has(t, words_(call["prompt"]), part)
	}
	eq(t, r.log("", "%an <%ae>|%b")[0], name+" <"+email+">|")
	eq(t, r.git("", "status", "--porcelain"), "")
	eq(t, r.remoteLog(r.origin, "main")[0], "feat: update the project")
}

func TestThePlanDecidesTheCommits(t *testing.T) {
	r := runSetup(t)
	r.write("", "src/cart.py", "x\n")
	r.write("", "src/cart_test.py", "x\n")
	r.write("", "docs/setup.md", "x\n")
	p := plan(commit("feat(cart): add the cart", "src"), commit("docs: explain setup", "docs/setup.md"))
	code, out := r.raw("", r.answers(p), "run", "--host", "codex", "--no-push")
	eq(t, code, 0, out)
	eq(t, lines(out)[0], "Committed 2 commits (not pushed)")
	eq(t, r.log("", "%s")[:2], []string{"docs: explain setup", "feat(cart): add the cart"})
	files := lines(r.git("", "show", "--name-only", "--format=", "HEAD~1"))
	sort.Strings(files)
	eq(t, files, []string{"src/cart.py", "src/cart_test.py"})
}

func TestOneJobCutUpByModuleBecomesOneCommit(t *testing.T) {
	r := runSetup(t)
	for _, p := range []string{"destek/Makefile", "eposta/Makefile", "infra/imap/Makefile", "infra/smtp/Makefile", "docs/plan.md"} {
		r.write("", p, "x\n")
	}
	desc := "Go komutları depo sarmalayıcısına geçirildi"
	p := plan(commit("docs(eposta): zamanlanmış iş imzası plana işlendi", "docs/plan.md"),
		commit("chore(infra/smtp): "+desc, "infra/smtp/Makefile"),
		commit("chore(infra/imap): "+desc, "infra/imap/Makefile"),
		commit("chore(eposta): "+desc, "eposta/Makefile"),
		commit("chore(destek): Go testi depo sarmalayıcısına geçirildi", "destek/Makefile"))
	code, out := r.raw("", r.answers(p), "run", "--host", "claude", "--no-push")
	eq(t, code, 0, out)
	eq(t, lines(out)[0], "Committed 2 commits (not pushed)")
	subject := r.log("", "%s")[0]
	eq(t, subject, "chore: "+desc, "the scopes do not fit in 72 characters, so there are none")
	if runeLen(subject) > subjectMax {
		t.Errorf("the merged subject is %d characters", runeLen(subject))
	}
	files := lines(r.git("", "show", "--name-only", "--format=", "HEAD"))
	sort.Strings(files)
	eq(t, files, []string{"destek/Makefile", "eposta/Makefile", "infra/imap/Makefile", "infra/smtp/Makefile"})
	eq(t, len(r.calls()), 1, "merging costs no second call")
}

func TestWhatCountsAsTheSameWork(t *testing.T) {
	merged := func(subjects ...string) []string {
		var commits []PlanCommit
		for i, s := range subjects {
			commits = append(commits, PlanCommit{Subject: s, Paths: []string{fmt.Sprintf("f%d", i)}})
		}
		var result []string
		for _, c := range consolidate(commits) {
			result = append(result, c.Subject)
		}
		return result
	}
	eq(t, merged("fix(cart): round totals per line", "fix(order): round totals per line"),
		[]string{"fix(cart, order): round totals per line"})
	eq(t, merged("chore(a/x): bump the linter", "chore(a/y): bump the linter", "chore(b): bump the linter",
		"chore(c): bump the linter", "chore(d): bump the linter", "chore(e): bump the linter"),
		[]string{"chore: bump the linter"}, "too many scopes: none")
	eq(t, merged("chore(infra/imap): bump the linter", "chore(infra/smtp): bump the linter", "chore(infra/pop): bump the linter",
		"chore(mail/a): bump the linter", "chore(mail/b): bump the linter"),
		[]string{"chore(infra, mail): bump the linter"}, "too many scopes, few parents: the parents")
	eq(t, merged("Update the build script", "update the build script"), []string{"Update the build script"})
	eq(t, merged("chore(imap): move Go commands to the wrapper", "chore(support): move Go test to the wrapper"),
		[]string{"chore(imap, support): move Go commands to the wrapper"})
	eq(t, merged("chore(eposta): Go komutları sarmalayıcıya geçirildi", "chore(destek): Go testi sarmalayıcıya geçirildi"),
		[]string{"chore(eposta, destek): Go komutları sarmalayıcıya geçirildi"}, "words are not only ASCII")
	for _, apart := range [][]string{
		{"feat(api): add the user endpoint", "feat(api): add the order endpoint"},
		{"docs: update the README", "docs: update the changelog"},
		{"feat: add the user endpoint to the API", "feat: add the order endpoint to the API"},
		{"fix(cart): round totals per line", "feat(cart): round totals per line shown"},
		{"feat!: drop the v1 API routes", "feat: drop the v1 API routes"},
		{"fix: handle empty carts", "refactor: split the cart module"},
	} {
		eq(t, merged(apart...), apart)
	}
}

var eightSubjects = []string{"feat(mod0): add login", "fix(mod1): stop the crash on empty input", "docs(mod2): explain setup",
	"test(mod3): cover the parser", "build(mod4): pin the compiler", "ci(mod5): cache dependencies",
	"perf(mod6): index the lookup table", "refactor(mod7): split the router"}

// eight writes eight files and returns a plan with a commit for each.
func (r *runKit) eight() (obj, []string) {
	var names []string
	var commits []obj
	for i, s := range eightSubjects {
		names = append(names, fmt.Sprintf("mod%d/a.py", i))
		r.write("", names[i], "x\n")
		commits = append(commits, commit(s, names[i]))
	}
	return plan(commits...), names
}

func TestTooManyCommitsAreSentBackOnceAndThenTaken(t *testing.T) {
	r := runSetup(t)
	many, names := r.eight()
	few := plan(commit("feat: add login and its tooling", names...))
	code, out := r.raw("", r.answers(many, few), "run", "--host", "claude", "--no-push")
	eq(t, code, 0, out)
	eq(t, lines(out)[0], "Committed 1 commit (not pushed)")
	calls := r.calls()
	eq(t, len(calls), 2)
	has(t, words_(calls[1]["prompt"]), "8 commits is too many")
}

func TestASecondAnswerThatIsStillLongIsNotRefused(t *testing.T) {
	r := runSetup(t)
	many, _ := r.eight()
	code, out := r.raw("", r.answers(many, "not json"), "run", "--host", "claude", "--no-push")
	eq(t, code, 0, out)
	eq(t, lines(out)[0], "Committed 8 commits (not pushed)")
}

func TestThePromptSizesTheWorkAndAsksForOneJobOneCommit(t *testing.T) {
	r := runSetup(t)
	r.write("", "src/cart.py", "total = 1\n")
	r.raw("", nil, "run", "--host", "claude", "--no-push")
	prompt := words_(r.calls()[0]["prompt"])
	for _, part := range []string{"not one folder and not one file", "small piece of work (1 files, 1 lines): expect 1 commit",
		"Never more than 6", "`type(a, b, c): ...`"} {
		has(t, prompt, part)
	}
}

func TestTheSmallCurrentModelOfEachProvider(t *testing.T) {
	ids := func(names ...string) []model {
		var models []model
		for _, n := range names {
			models = append(models, model{ID: n})
		}
		return models
	}
	rate := func(id string, r float64, preview bool) model { return model{ID: id, Rate: &r, Preview: preview} }
	eq(t, pickModel("claude", nil), "haiku")
	eq(t, pickModel("codex", ids("gpt-5.6-luna", "gpt-5.6-terra", "gpt-6-luna", "gpt-6-astra")), "gpt-6-luna")
	eq(t, pickModel("codex", ids("gpt-6-luna", "gpt-6.1-luna", "gpt-6.1-sol")), "gpt-6.1-luna")
	eq(t, pickModel("codex", nil), "", "no listing: the CLI's own default")
	eq(t, pickModel("agy", ids("gemini-4-neon-high", "gemini-3.8-flash-low", "gemini-3.5-flash-lite")), "gemini-3.5-flash-lite")
	eq(t, pickModel("agy", ids("gemini-4-neon-low", "gemini-3.8-flash-high", "gemini-3.8-flash-low", "gemini-3.8-flash-medium")),
		"gemini-3.8-flash-low")
	eq(t, pickModel("agy", ids("gemini-4-hydrogen-high", "gemini-4-hydrogen-low", "gemini-3.8-flash-low")),
		"gemini-4-hydrogen-low", "Hydrogen, Gemini 4's small model, before 3.8 Flash")
	eq(t, pickModel("agy", ids("gemini-4-hydrogen-low", "gemini-3.5-flash-lite")), "gemini-3.5-flash-lite")
	eq(t, pickModel("agy", ids("gemini-4-hydrogen-low", "gemini-helium-high", "gemini-helium-low", "gemini-helium-medium")),
		"gemini-helium-low", "Helium, Hydrogen's successor, at its lightest effort")
	kiro := []model{rate("auto", 1.0, false), rate("claude-opus-5.5", 2.0, false), rate("claude-haiku-4.5", 0.4, false),
		rate("claude-haiku-5.5", 0.06, false), rate("qwen3-coder-next", 0.05, true)}
	eq(t, pickModel("kiro", kiro), "claude-haiku-5.5")
	eq(t, pickModel("kiro", []model{rate("auto", 1.0, false), rate("big-one", 2.0, false)}), "auto")
	eq(t, pickModel("kiro", nil), "auto")
}

func TestEveryProviderCLIIsDrivenTheRightWay(t *testing.T) {
	r := runSetup(t)
	for _, c := range [][2]string{{"claude", "haiku"}, {"codex", "gpt-6-luna"}, {"agy", "gemini-3.8-flash-low"}, {"kiro", "claude-haiku-5.5"}} {
		host, want := c[0], c[1]
		r.write("", host+".txt", "x\n")
		flag := "--in" // the documented name; --host is the older spelling and must keep working
		if host == "codex" {
			flag = "--host"
		}
		code, out := r.raw("", nil, "run", flag, host, "--no-push")
		eq(t, []any{code, lines(out)[0]}, []any{0, "Committed 1 commit (not pushed)"}, host)
		call := r.lastPrompt()
		eq(t, []any{strings.TrimSuffix(words_(call["cli"]), "-cli"), call["model"]}, []any{host, want})
	}
	r.write("", "x.txt", "x\n")
	r.raw("", nil, "run", "--host", "codex", "--model", "my-own-model", "--dry-run")
	eq(t, r.lastPrompt()["model"], "my-own-model")
}

func TestACLIThatDoesNotKnowTheNewerFlagsStillWorks(t *testing.T) {
	r := runSetup(t)
	for _, host := range hosts {
		r.write("", host+".txt", "x\n")
		code, out := r.raw("", map[string]string{"FAKE_OLD": "1"}, "run", "--host", host, "--no-push")
		eq(t, code, 0, host, ": ", out)
	}
}

func TestAnAnswerThatMissesAPathIsSentBackOnce(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	r.write("", "b.txt", "x\n")
	bad, good := plan(commit("feat: add a", "a.txt")), plan(commit("feat: add a and b", "a.txt", "b.txt"))
	code, out := r.raw("", r.answers(bad, good), "run", "--host", "claude", "--no-push")
	eq(t, []any{code, r.log("", "%s")[0]}, []any{0, "feat: add a and b"}, out)
	calls := r.calls()
	eq(t, len(calls), 2)
	has(t, words_(calls[1]["prompt"]), "these paths are in no commit: b.txt")
}

func TestAMessageThatBreaksTheRulesNeverBecomesACommit(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	bad := plan(obj{"subject": "feat: add a", "body": []string{"Co-Authored-By: Claude <noreply@anthropic.com>"}, "paths": []string{"a.txt"}})
	before := r.head("")
	code, out := r.raw("", r.answers(bad), "run", "--host", "claude")
	eq(t, code, 3, out)
	has(t, out, "NEED-PLAN")
	has(t, out, "Co-authored-by")
	eq(t, r.head(""), before)
}

func TestWhenTheModelFailsTheCallerWritesThePlan(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	r.write("", ".env", "DB=1\n")
	before := r.head("")
	code, out := r.raw("", map[string]string{"FAKE_KIRO": "fail"}, "run", "--host", "kiro")
	eq(t, code, 3)
	if !strings.HasPrefix(out, "NEED-PLAN: kiro:claude-haiku-5.5 gave no answer") {
		t.Fatalf("the report names the model and the reason: %s", out)
	}
	eq(t, r.head(""), before)
	brief, err := os.ReadFile(regexp.MustCompile(`Read (\S+)`).FindStringSubmatch(out)[1])
	if err != nil {
		t.Fatal(err)
	}
	has(t, string(brief), "a.txt  (new)")
	hasNot(t, string(brief), ".env", "what was left out is not in the brief either")
	planFile := r.write(r.tmp, "plan.json", `{"commits": [{"subject": "feat: add a", "body": [], "paths": ["a.txt"]}]}`)
	code, out = r.raw("", nil, "apply", "--plan", planFile)
	eq(t, code, 0, out)
	said := lines(out)
	eq(t, said[0], "Pushed 1 commit to origin/main")
	eq(t, said[len(said)-1], "Left out: .env (credentials file)")
	_, out = r.raw("", map[string]string{"PATH": strings.TrimPrefix(r.env["PATH"], fakeBin+string(os.PathListSeparator))}, "run")
	has(t, out, "Nothing to commit")
}

func TestAPlanCanBePipedIn(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	self, _ := os.Executable()
	cmd := exec.Command(self, "apply", "--plan", "-", "--no-push")
	cmd.Dir, cmd.Env = r.repo, r.environ(nil)
	cmd.Stdin = strings.NewReader("Here you go:\n```json\n{\"commits\": [{\"subject\": \"feat: add a\", \"paths\": [\"./a.txt\"]}]}\n```\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	eq(t, lines(string(out))[0], "Committed 1 commit (not pushed)")
}

func TestNoProviderNamedAndNoneDetected(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	code, out := r.raw("", nil, "run")
	eq(t, code, 3)
	has(t, out, "no provider was named")
}

func TestWhatIsFlaggedNeverReachesTheModel(t *testing.T) {
	r := runSetup(t)
	r.write("", "config.py", "TOKEN = '"+ghToken+"'\n")
	r.write("", ".env", "PASSWORD=hunter2hunter2\n")
	r.write("", "app/main.py", "print(1)\n")
	r.write("", "app/id_rsa", "PRIVATE-STUFF\n")
	r.write("", "node_modules/x/index.js", "junk()\n")
	code, out := r.raw("", nil, "run", "--host", "claude", "--no-push")
	eq(t, code, 0, out)
	prompt := words_(r.calls()[0]["prompt"])
	for _, secret := range []string{ghToken, "hunter2", "PRIVATE-STUFF", "junk()", "config.py", ".env", "id_rsa", "node_modules"} {
		hasNot(t, prompt, secret)
	}
	has(t, prompt, "app/main.py  (new)")
	eq(t, r.git("", "show", "--name-only", "--format=", "HEAD"), "app/main.py")
	said := lines(out)
	left := said[len(said)-1]
	if !strings.HasPrefix(left, "Left out: ") {
		t.Fatalf("the last line says what was left out: %s", out)
	}
	for _, part := range []string{".env (credentials file)", "config.py (looks like it holds a GitHub token)", "node_modules/ (belongs in .gitignore)"} {
		has(t, left, part)
	}
	hasNot(t, out, ghToken)
}

func TestIncludeTakesAFlaggedPathIn(t *testing.T) {
	r := runSetup(t)
	r.write("", ".env.test", "MODE=test\n")
	code, out := r.raw("", nil, "run", "--host", "claude", "--no-push", "--include", ".env.test")
	eq(t, code, 0, out)
	eq(t, r.git("", "show", "--name-only", "--format=", "HEAD"), ".env.test")
	hasNot(t, out, "Left out")
}

func TestARenameIsOneUnitAndTheIndexIsLeftAlone(t *testing.T) {
	r := runSetup(t)
	os.Rename(filepath.Join(r.repo, "seed0.txt"), filepath.Join(r.repo, "renamed.txt"))
	r.write("", "staged-by-hand.txt", "x\n")
	r.git("", "add", "staged-by-hand.txt")
	code, out := r.raw("", nil, "run", "--host", "claude", "--dry-run")
	eq(t, code, 0, out)
	has(t, words_(r.calls()[0]["prompt"]), "renamed.txt  (renamed from seed0.txt)")
	eq(t, lines(out)[0], "Plan: 1 commit")
	porcelain, _ := r.gitTry("", nil, "status", "--porcelain")
	eq(t, strings.Split(strings.ReplaceAll(porcelain, "\r\n", "\n"), "\n"),
		[]string{"D seed0.txt", "A  staged-by-hand.txt", "?? renamed.txt"}, "a dry run changes nothing")
	r.raw("", nil, "run", "--host", "claude", "--no-push")
	eq(t, r.git("", "status", "--porcelain"), "")
	has(t, r.git("", "show", "--name-status", "--format=", "--no-renames", "HEAD"), "seed0.txt")
}

func TestSingleStagedAndHint(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	r.write("", "b.txt", "x\n")
	r.git("", "add", "a.txt")
	two := plan(commit("feat: add a", "a.txt"), commit("feat: add b", "b.txt"))
	code, _ := r.raw("", r.answers(two, two), "run", "--host", "claude", "--no-push", "--single")
	eq(t, code, 3, "two commits where one was asked for is not accepted")
	code, out := r.raw("", nil, "run", "--host", "claude", "--no-push", "--staged", "--hint", "the a file", "--lang", "Turkish")
	eq(t, code, 0, out)
	prompt := words_(r.lastPrompt()["prompt"])
	has(t, prompt, "a.txt  (new)")
	hasNot(t, prompt, "b.txt")
	for _, part := range []string{"Exactly one commit", "The user says about this work: the a file", "Write in Turkish."} {
		has(t, prompt, part)
	}
	eq(t, r.git("", "status", "--porcelain"), "?? b.txt")
}

func TestTheHistorySetsFormatAndLanguageForTheModel(t *testing.T) {
	r := runSetup(t)
	for i, subject := range []string{"feat(sepet): kupon desteği ekle", "fix(sepet): yuvarlamayı düzelt", "docs: kurulumu açıkla"} {
		r.write("", fmt.Sprintf("h%d.txt", i), "x\n")
		r.git("", "add", "-A")
		r.git("", "commit", "-qm", subject)
	}
	r.write("", "odeme.py", "x\n")
	code, out := r.raw("", map[string]string{"FAKE_SUBJECT": "feat(ödeme): taksit seçeneği ekle"}, "run", "--host", "agy", "--no-push")
	eq(t, []any{code, r.log("", "%s")[0]}, []any{0, "feat(ödeme): taksit seçeneği ekle"}, out)
	prompt := words_(r.lastPrompt()["prompt"])
	for _, part := range []string{"Scopes in use: sepet", "language of the HISTORY subjects", "docs: kurulumu açıkla  [h2.txt]"} {
		has(t, prompt, part)
	}
}

func TestAFolderWithoutGitAndBlockers(t *testing.T) {
	r := runSetup(t)
	folder := filepath.Join(r.tmp, "fresh")
	r.write(folder, "main.py", "print(1)\n")
	code, out := r.raw(folder, nil, "run", "--host", "claude")
	eq(t, code, 2)
	has(t, out, "Blocked: git does not know who you are")
	r.git(folder, "config", "--global", "user.name", name)
	r.git(folder, "config", "--global", "user.email", email)
	code, out = r.raw(folder, nil, "run", "--host", "claude")
	eq(t, code, 0, out)
	said := lines(out)
	eq(t, said[0], "Committed 1 commit locally (no remote)")
	if !strings.HasPrefix(said[len(said)-1], "To publish: git remote add origin") {
		t.Errorf("the last line says how to publish: %s", out)
	}
}

func TestNothingToCommitStillPushesWhatIsWaiting(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	r.git("", "add", "-A")
	r.git("", "commit", "-qm", "feat: made by hand earlier")
	code, out := r.raw("", nil, "run", "--host", "claude")
	eq(t, []any{code, strings.TrimSpace(out)}, []any{0, "Pushed 1 commit to origin/main"})
	eq(t, len(r.calls()), 0, "no model is asked when there is nothing to name")
	_, out = r.raw("", nil, "run", "--host", "claude")
	eq(t, strings.TrimSpace(out), "Nothing to commit, nothing to push")
}

func TestAFailingHookStopsTheRunAndIsReported(t *testing.T) {
	r := runSetup(t)
	r.failingHook()
	r.write("", "a.txt", "x\n")
	code, out := r.raw("", nil, "run", "--host", "claude")
	eq(t, code, 2, out)
	has(t, out, "Committed 0 commits, then stopped")
	has(t, out, "lint: 2 errors")
}

func TestJSONOutputNamesTheModel(t *testing.T) {
	r := runSetup(t)
	r.write("", "a.txt", "x\n")
	code, d := r.cli("", nil, "run", "--host", "kiro", "--no-push", "--json")
	eq(t, []any{code, d["status"], d["model"], len(list(d["commits"]))}, []any{0, "committed", "kiro:claude-haiku-5.5", 1})
}
