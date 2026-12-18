// Package installer puts the skills that are built into the binary where an agent finds them:
// the skills folder of Claude Code, Codex, Antigravity and Kiro.
package installer

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// Command is how a skill's Markdown calls this program: its name in double quotes, which a shell
// finds on PATH, so a skill copied as it is works wherever the program is on PATH. `install`
// writes the quoted path of the installed binary in its place, so an installed skill calls the
// binary it was installed with and nothing has to be on PATH.
const Command = `"skillbook"`

// Env is what the installer knows about the machine. Tests give it a made-up one.
type Env struct {
	Skills     fs.FS               // the skills, one folder each
	Home       string              // the user's home folder
	Getenv     func(string) string // environment variables
	Executable string              // the running binary
	Stdout     io.Writer
	Stderr     io.Writer
}

// Target is one agent's skills folder.
type Target struct{ Flag, Label, Dir string }

func (e Env) env(name, fallback string) string {
	if v := e.Getenv(name); v != "" {
		return v
	}
	return fallback
}

// Targets lists the four skills folders in the order they are shown.
func (e Env) Targets() []Target {
	return []Target{
		{"claude", "Claude Code", filepath.Join(e.env("CLAUDE_CONFIG_DIR", filepath.Join(e.Home, ".claude")), "skills")},
		{"codex", "Codex", filepath.Join(e.env("CODEX_HOME", filepath.Join(e.Home, ".codex")), "skills")},
		{"agy", "Antigravity", filepath.Join(e.Home, ".gemini", "config", "skills")},
		{"kiro", "Kiro", filepath.Join(e.env("KIRO_HOME", filepath.Join(e.Home, ".kiro")), "skills")},
	}
}

// BinPath is where the binary lives once installed: a place that stays put, whatever folder it
// was downloaded to.
func (e Env) BinPath() string {
	name := "skillbook"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(e.env("SKILLBOOK_HOME", filepath.Join(e.Home, ".skillbook")), "bin", name)
}

// Skill is one skill built into the binary.
type Skill struct{ Name, Description string }

var descriptionLine = regexp.MustCompile(`(?m)^description:[ \t]*(.*)$`)

// List returns the skills in the binary, by name.
func (e Env) List() []Skill {
	var skills []Skill
	entries, _ := fs.ReadDir(e.Skills, ".")
	for _, d := range entries {
		data, err := fs.ReadFile(e.Skills, path.Join(d.Name(), "SKILL.md"))
		if !d.IsDir() || err != nil {
			continue
		}
		s := Skill{Name: d.Name()}
		if m := descriptionLine.FindSubmatch(data); m != nil {
			s.Description = strings.TrimSpace(string(m[1]))
		}
		skills = append(skills, s)
	}
	sort.Slice(skills, func(a, b int) bool { return skills[a].Name < skills[b].Name })
	return skills
}

// PrintList shows the skills and how to install them.
func (e Env) PrintList() {
	fmt.Fprintln(e.Stdout, "Skills in this skillbook:")
	for _, s := range e.List() {
		d := []rune(s.Description)
		if len(d) > 90 {
			d = append(d[:90], []rune("...")...)
		}
		fmt.Fprintf(e.Stdout, "  %-12s %s\n", s.Name, string(d))
	}
	fmt.Fprint(e.Stdout, `
Install:    skillbook install [skill...] [--claude] [--codex] [--agy] [--kiro] [--all]
Uninstall:  skillbook uninstall [skill...] [--claude] [--codex] [--agy] [--kiro]

With no skill named, every skill. With no agent named, install goes to the agents this machine
has and uninstall to all four.
`)
}

// repoOnly: files that are documentation of the repository, not part of the skill an agent reads.
func repoOnly(rel string) bool {
	if strings.Contains(rel, "/") {
		return false
	}
	switch rel {
	case "README.md", "CHANGELOG.md", "CONTRIBUTING.md":
		return true
	}
	return strings.HasPrefix(rel, "README.") && strings.HasSuffix(rel, ".md")
}

type request struct {
	skills  []string
	targets []Target
}

// parse reads skill names and agent flags. An unknown name or flag is refused before any file
// is touched.
func (e Env) parse(args []string) (request, error) {
	var r request
	known := map[string]bool{}
	for _, s := range e.List() {
		known[s.Name] = true
	}
	all := e.Targets()
	chosen := map[string]bool{}
	for _, arg := range args {
		name := strings.TrimLeft(arg, "-")
		switch {
		case arg == "--all":
			for _, t := range all {
				chosen[t.Flag] = true
			}
		case arg == "--everything": // the old installer's word for "no skill named"
		case strings.HasPrefix(arg, "-"):
			found := false
			for _, t := range all {
				if t.Flag == name {
					chosen[t.Flag], found = true, true
				}
			}
			if !found {
				if known[name] { // "--worklog" instead of "worklog"
					return r, fmt.Errorf("unknown option: %s\nskill names take no dashes: skillbook install %s", arg, name)
				}
				return r, fmt.Errorf("unknown option: %s", arg)
			}
		// A skill is a plain folder name. Anything with a path separator or a leading dot would
		// make the removal below act outside the agent's skills folder.
		case strings.ContainsAny(arg, `/\`) || strings.HasPrefix(arg, ".") || !known[arg]:
			return r, fmt.Errorf("unknown skill: %s (run `skillbook list` to see them)", arg)
		default:
			r.skills = append(r.skills, arg)
		}
	}
	if len(r.skills) == 0 {
		for _, s := range e.List() {
			r.skills = append(r.skills, s.Name)
		}
	}
	for _, t := range all {
		if chosen[t.Flag] {
			r.targets = append(r.targets, t)
		}
	}
	return r, nil
}

// present: the agents whose own folder exists on this machine.
func (e Env) present() []Target {
	var found []Target
	for _, t := range e.Targets() {
		if st, err := os.Stat(filepath.Dir(t.Dir)); err == nil && st.IsDir() {
			found = append(found, t)
		}
	}
	return found
}

// Install copies the named skills (all of them when none is named) into the chosen agents'
// skills folders and returns the exit code.
func (e Env) Install(args []string) int {
	r, err := e.parse(args)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	if len(r.targets) == 0 {
		if r.targets = e.present(); len(r.targets) == 0 {
			r.targets = e.Targets()[:1]
			fmt.Fprintln(e.Stdout, "No agent folder found on this machine: installing for Claude Code. Name others with --codex, --agy, --kiro or --all.")
		}
	}
	bin, err := e.settle()
	if err != nil {
		fmt.Fprintf(e.Stderr, "cannot put the skillbook binary in place: %v\n", err)
		return 1
	}
	for _, skill := range r.skills {
		fmt.Fprintln(e.Stdout, skill)
		for _, t := range r.targets {
			dest := filepath.Join(t.Dir, skill)
			if err := e.copySkill(skill, dest, bin); err != nil {
				fmt.Fprintf(e.Stderr, "  failed: %s: %v\n", dest, err)
				return 1
			}
			fmt.Fprintf(e.Stdout, "  installed: %s\n", dest)
		}
		e.afterInstall(skill)
		fmt.Fprintln(e.Stdout)
	}
	fmt.Fprintln(e.Stdout, "Done. Restart your agent to pick up the new skills.")
	return 0
}

// Uninstall removes the named skills (all of them when none is named) from the chosen agents'
// skills folders, or from all four.
func (e Env) Uninstall(args []string) int {
	r, err := e.parse(args)
	if err != nil {
		fmt.Fprintln(e.Stderr, err)
		return 2
	}
	if len(r.targets) == 0 {
		r.targets = e.Targets()
	}
	for _, skill := range r.skills {
		for _, t := range r.targets {
			dest := filepath.Join(t.Dir, skill)
			if _, err := os.Stat(dest); err != nil {
				continue
			}
			if err := os.RemoveAll(dest); err != nil {
				fmt.Fprintf(e.Stderr, "  failed: %s: %v\n", dest, err)
				return 1
			}
			fmt.Fprintf(e.Stdout, "  removed: %s\n", dest)
		}
		if skill == "agentack" {
			config := filepath.Join(e.env("XDG_CONFIG_HOME", filepath.Join(e.Home, ".config")), "agentack")
			if _, err := os.Stat(config); err == nil {
				fmt.Fprintf(e.Stdout, "  kept: %s (delete it to forget your roster)\n", config)
			}
		}
	}
	return 0
}

// settle makes sure the binary is at BinPath and returns that path. A binary run from a
// download folder copies itself there, so the skills keep working when the download is deleted.
func (e Env) settle() (string, error) {
	dest := e.BinPath()
	src := e.Executable
	if real, err := filepath.EvalSymlinks(src); err == nil {
		src = real
	}
	if real, err := filepath.EvalSymlinks(dest); err == nil && sameFile(src, real) {
		return dest, nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	tmp := dest + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	// Windows will not replace a program that is running (an agent may be using the old one),
	// but it lets it be renamed out of the way.
	if err := os.Rename(tmp, dest); err != nil {
		old := dest + ".old"
		os.Remove(old)
		if os.Rename(dest, old) != nil || os.Rename(tmp, dest) != nil {
			os.Remove(tmp)
			return "", err
		}
		os.Remove(old)
	}
	return dest, nil
}

func sameFile(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(sa, sb)
}

// copySkill replaces dest with the skill as an agent needs it: without the repository's own
// documents, with the path of the binary filled in.
func (e Env) copySkill(skill, dest, bin string) error {
	if err := os.RemoveAll(dest); err != nil {
		return err
	}
	return fs.WalkDir(e.Skills, skill, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, skill), "/")
		to := filepath.Join(dest, filepath.FromSlash(rel))
		if d.IsDir() {
			if d.Name() == "__pycache__" {
				return fs.SkipDir
			}
			return os.MkdirAll(to, 0o755)
		}
		if repoOnly(rel) || rel == "install.hook.sh" || strings.HasSuffix(rel, ".pyc") {
			return nil
		}
		data, err := fs.ReadFile(e.Skills, p)
		if err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		switch path.Ext(rel) {
		case ".md":
			data = []byte(pointAt(string(data), bin))
		case ".py", ".sh":
			mode = 0o755
		}
		return os.WriteFile(to, data, mode)
	})
}

// pointAt makes a skill's Markdown call the binary at bin: every Command becomes bin in double
// quotes, written with / on every system (it works in PowerShell, cmd and Git Bash alike).
// Nothing else in the text changes.
func pointAt(text, bin string) string {
	return strings.ReplaceAll(text, Command, `"`+filepath.ToSlash(bin)+`"`)
}

// needsPython: a skill whose helper has not been moved into the binary yet.
func (e Env) needsPython(skill string) bool {
	found := false
	fs.WalkDir(e.Skills, path.Join(skill, "scripts"), func(p string, d fs.DirEntry, err error) error {
		found = found || (err == nil && !d.IsDir() && strings.HasSuffix(p, ".py"))
		return nil
	})
	return found
}

func onPath(names ...string) bool {
	for _, n := range names {
		if _, err := exec.LookPath(n); err == nil {
			return true
		}
	}
	return false
}

// afterInstall says what a person needs to know to use the skill they just installed.
func (e Env) afterInstall(skill string) {
	say := func(format string, a ...any) { fmt.Fprintf(e.Stdout, format+"\n", a...) }
	if e.needsPython(skill) && !onPath("python3", "python") {
		say("  note: %s still needs Python 3.8+ on this machine, and none was found. Its helper has not been", skill)
		say("        moved into the skillbook binary yet.")
	}
	switch skill {
	case "gitcommit":
		say("")
		if !onPath("git") {
			say("  git is not installed: gitcommit needs it.")
			return
		}
		config := func(key string) string {
			out, _ := exec.Command("git", "config", "--global", key).Output()
			return strings.TrimSpace(string(out))
		}
		if name, email := config("user.name"), config("user.email"); name != "" && email != "" {
			say("Your commits will carry: %s <%s>", name, email)
			say("(a repository's own user.name / user.email wins where it is set)")
		} else {
			say("git does not know who you are yet. Set it once:")
			say(`  git config --global user.name "Your Name"`)
			say("  git config --global user.email you@example.com")
		}
		say("")
		say("Run: /gitcommit")
	case "agentack":
		e.retireAgentackV1()
		e.retireAgentackPreview()
		e.noteOldStatusLine()
		say("")
		say("Run: /agentack setup")
	case "deepsearch":
		say("")
		say("Agent CLIs the research team can run on:")
		for _, bin := range []string{"claude", "codex", "agy", "kiro-cli"} {
			if onPath(bin) {
				say("  + %s", bin)
			} else {
				say("  - %s (not on PATH)", bin)
			}
		}
		say("")
		say("Run: /deepsearch setup     then: /deepsearch medium <topic>")
	case "worklog":
		say("")
		say("Run: /worklog today")
	}
}
