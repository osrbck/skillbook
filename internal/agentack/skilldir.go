package agentack

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/osrbck/skillbook/internal/installer"
)

// The skill's own files (roles, references, templates) stay in the installed skill folder. This
// program lives somewhere else, so it looks for that folder in the agents' homes.

const skillDirEnv = "AGENTACK_SKILL_DIR"

// findSkillDir returns the installed agentack skill folder: the one AGENTACK_SKILL_DIR names,
// else the first that exists among the agents' skills folders, the host's own first.
func findSkillDir(host string) (string, error) {
	if dir := os.Getenv(skillDirEnv); dir != "" {
		if !isDir(dir) {
			return "", fmt.Errorf("%s names a folder that does not exist: %s", skillDirEnv, dir)
		}
		return dir, nil
	}
	targets := installer.Env{Home: homeDir(), Getenv: os.Getenv}.Targets()
	sort.SliceStable(targets, func(a, b int) bool { return targets[a].Flag == host && targets[b].Flag != host })
	var looked []string
	for _, t := range targets {
		dir := filepath.Join(t.Dir, "agentack")
		if isFile(filepath.Join(dir, "SKILL.md")) {
			return dir, nil
		}
		looked = append(looked, dir)
	}
	return "", fmt.Errorf("the agentack skill folder was not found (looked in %s): install it with "+
		"`skillbook install agentack`, or set %s to the folder that holds its SKILL.md", strings.Join(looked, ", "), skillDirEnv)
}
