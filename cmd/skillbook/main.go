// skillbook is one program for every skill in this repository: it installs them for Claude
// Code, Codex, Antigravity and Kiro, and it is the helper they call while they work. Nothing has
// to be installed for it beyond what the skills themselves drive (git, the agents' own CLIs).
package main

import (
	"fmt"
	"github.com/osrbck/skillbook/internal/buildinfo"
	"io/fs"
	"os"

	"github.com/osrbck/skillbook"
	"github.com/osrbck/skillbook/internal/agentack"
	"github.com/osrbck/skillbook/internal/deepsearch"
	"github.com/osrbck/skillbook/internal/gitcommit"
	"github.com/osrbck/skillbook/internal/installer"
	"github.com/osrbck/skillbook/internal/worklog"
)

// version is set at build time (-ldflags "-X main.version=v1.2.3").
var version = "dev"

const usage = `skillbook: skills for AI coding agents, in one program

  skillbook list                         the skills in this program
  skillbook install [skill...] [agents]  install skills (all of them when none is named)
  skillbook uninstall [skill...] [agents]
  skillbook version

  agents: --claude --codex --agy --kiro --all   (default: the agents this machine has)

Helpers the installed skills call:
  skillbook agentack <command> ...
  skillbook gitcommit <command> ...
  skillbook worklog report <range> ...
  skillbook deepsearch <command> ...
`

func main() {
	// git calls this program as its password program during a push nobody should be asked
	// about: it answers nothing, so the push fails cleanly (see gitcommit's promptGuard).
	if os.Getenv(gitcommit.AskpassEnv) != "" {
		return
	}
	buildinfo.Set(version)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		args = []string{"list"}
	}
	switch name, rest := args[0], args[1:]; name {
	case "gitcommit":
		return gitcommit.Main(rest, os.Stdin, os.Stdout, os.Stderr)
	case "agentack":
		return agentack.Main(rest, os.Stdin, os.Stdout, os.Stderr)
	case "deepsearch":
		return deepsearch.Main(rest, os.Stdin, os.Stdout, os.Stderr)
	case "worklog":
		return worklog.Main(rest, os.Stdin, os.Stdout, os.Stderr)
	case "list", "install", "uninstall":
		env, err := machine()
		if err != nil {
			fmt.Fprintln(os.Stderr, "skillbook:", err)
			return 1
		}
		switch name {
		case "install":
			// the old installer's spelling: install.sh <skill> --uninstall
			for i, arg := range rest {
				if arg == "--uninstall" {
					return env.Uninstall(append(rest[:i:i], rest[i+1:]...))
				}
			}
			return env.Install(rest)
		case "uninstall":
			return env.Uninstall(rest)
		}
		env.PrintList()
		return 0
	case "version", "--version", "-v":
		fmt.Println("skillbook", buildinfo.Version())
		return 0
	case "help", "--help", "-h":
		fmt.Print(usage)
		return 0
	}
	fmt.Fprintf(os.Stderr, "skillbook: unknown command: %s\n\n%s", args[0], usage)
	return 2
}

func machine() (installer.Env, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return installer.Env{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		return installer.Env{}, err
	}
	skills, err := fs.Sub(skillbook.Skills, "skills")
	if err != nil {
		return installer.Env{}, err
	}
	return installer.Env{Skills: skills, Home: home, Getenv: os.Getenv, Executable: exe,
		Stdout: os.Stdout, Stderr: os.Stderr}, nil
}
