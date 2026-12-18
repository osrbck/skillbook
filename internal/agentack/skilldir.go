package agentack

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/osrbck/skillbook"
	"github.com/osrbck/skillbook/internal/installer"
)

// The skill's own files (roles, references, templates) stay in the installed skill folder. This
// program lives somewhere else, so it looks for that folder in the agents' homes. A skill copied
// somewhere else (a project's own skills folder, another installer) is not found there: then the
// copy built into this program is used.

const skillDirEnv = "AGENTACK_SKILL_DIR"

// findSkillDir returns the installed agentack skill folder: the one AGENTACK_SKILL_DIR names,
// else the first that exists among the agents' skills folders, the host's own first, else the
// copy built into this program.
func findSkillDir(host string) (string, error) {
	if dir := os.Getenv(skillDirEnv); dir != "" {
		if !isDir(dir) {
			return "", fmt.Errorf("%s names a folder that does not exist: %s", skillDirEnv, dir)
		}
		return dir, nil
	}
	targets := installer.Env{Home: homeDir(), Getenv: os.Getenv}.Targets()
	sort.SliceStable(targets, func(a, b int) bool { return targets[a].Flag == host && targets[b].Flag != host })
	for _, t := range targets {
		dir := filepath.Join(t.Dir, "agentack")
		if isFile(filepath.Join(dir, "SKILL.md")) {
			return dir, nil
		}
	}
	dir, err := builtInSkillDir()
	if err != nil {
		return "", fmt.Errorf("the agentack skill folder was not found and the built-in copy could not be written "+
			"(%v): install it with `skillbook install agentack`, or set %s to the folder that holds its SKILL.md", err, skillDirEnv)
	}
	return dir, nil
}

// builtInSkillDir writes the skill this program was built with to the state folder, once per
// version of its files, and returns that folder. Workers read their role from a path, so the
// files have to be on disk.
func builtInSkillDir() (string, error) {
	files, err := fs.Sub(skillbook.Skills, "skills/agentack")
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	fs.WalkDir(files, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			data, _ := fs.ReadFile(files, p)
			fmt.Fprintf(sum, "%s %d\n", p, len(data))
			sum.Write(data)
		}
		return err
	})
	dir := filepath.Join(stateDir(), "skill-"+hex.EncodeToString(sum.Sum(nil))[:12])
	if isFile(filepath.Join(dir, "SKILL.md")) {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dir), ".skill-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp) // left only when the rename below did not take it
	if err := os.CopyFS(tmp, files); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dir); err != nil && !isFile(filepath.Join(dir, "SKILL.md")) {
		return "", err // another run that wrote it at the same moment is as good
	}
	return dir, nil
}
