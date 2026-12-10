package agentack

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// What a worker is told: its role, the slice of the project it needs, the rules of the run and
// the brief.

func roleFile(skillDir, role string) string { return filepath.Join(skillDir, "roles", role+".md") }

// mustRead reads a file the run cannot go on without.
func mustRead(path string) string {
	text, ok := readText(path)
	if !ok {
		check(fmt.Errorf("cannot read %s", path))
	}
	return text
}

func sectionHeads(role string) []string {
	switch role {
	case "reviewer":
		return []string{"Review checks"}
	case "architect":
		return []string{"Planning"}
	case "qa":
		return []string{"Testing"}
	}
	return []string{"Boundaries", "Rules for builders"}
}

// projectContext is the slice of the project profile this role needs, and nothing more.
func projectContext(skillDir, role string, prof, cfg, unit *Obj) string {
	arch := prof.obj("architecture").str("kind")
	ref := filepath.Join(skillDir, "references", "architecture", arch+".md")
	contractRules := filepath.Join(skillDir, "references", "contracts.md")
	c := prof.obj("contracts")
	contracts := "- Contracts: none as files; the types and signatures shared between units are the contract."
	if c.truthy("kinds") {
		check := ""
		if c.truthy("check") {
			check = fmt.Sprintf(" · check: `%s`", show(c.get("check")))
		}
		contracts = fmt.Sprintf("- Contracts: %s in %s%s. Generated code is never edited by hand.",
			strings.Join(strs(c.get("kinds")), ", "), contractsPlace(c), check)
	}
	migrations := strs(prof.obj("data").get("migrations"))
	out := []string{"## Project"}
	add := func(lines ...string) { out = append(out, lines...) }
	sections := func() {
		for _, head := range sectionHeads(role) {
			if text := section(ref, head); text != "" {
				add("", fmt.Sprintf("## %s (%s)", head, arch), text)
			}
		}
	}
	switch {
	case contains(builders, role) && unit != nil:
		add("- Architecture: "+arch, describeUnit(unit), contracts)
		if role == "backend" && len(migrations) > 0 {
			add("- Migrations: " + strings.Join(migrations, ", "))
		}
		if rules := section(ref, "Rules for builders"); rules != "" {
			add("", fmt.Sprintf("## Architecture rules (%s)", arch), rules)
		}
		for _, key := range []string{unit.str("framework"), unit.str("stack"), unit.str("language")} {
			if conv := section(filepath.Join(skillDir, "references", "stacks.md"), key); key != "" && conv != "" {
				add("", fmt.Sprintf("## %s conventions", key), conv)
				break
			}
		}
		add("", "The project's own code wins over every rule above: before you write, read one or two "+
			"neighbouring files and follow their patterns.")
	case role == "reviewer" || role == "architect" || role == "qa":
		add(describe(prof, false))
		if unit != nil {
			add(fmt.Sprintf("- Focus on unit `%s` (%s)", unit.str("name"), unit.str("path")))
		}
		sections()
		if role == "architect" {
			add(fmt.Sprintf("\nFull architecture notes: `%s` · contract rules: `%s`", ref, contractRules))
		}
	case role == "backend-architect":
		add(describe(prof, true))
		if unit != nil {
			add(describeUnit(unit), contracts)
		}
		if len(migrations) > 0 {
			add("- Migrations: " + strings.Join(migrations, ", "))
		}
		if b := strs(prof.get("boundaries")); len(b) > 0 {
			add("- Boundary checks: " + strings.Join(b, ", "))
		}
		sections()
	case role == "designer":
		add(describe(prof, true))
		if unit != nil {
			add(describeUnit(unit), "- Design for this unit's framework and the components it already has.")
		}
		images := "no provider here generates raster images; plan for SVG, CSS, icons " +
			"from the project's icon set, or placeholders the user replaces"
		if len(imageProviders(cfg)) > 0 {
			images = "the conductor can generate raster images from the prompts in your asset list"
		}
		add("- Images: " + images)
	case role == "contract-guard":
		add(contracts, "- Tools found in the repository: "+or(strings.Join(strs(c.get("tools")), ", "), "none"),
			fmt.Sprintf("- Default tools per contract kind: `%s`", contractRules))
	default: // scout, decider: the map, not the rules
		add(describe(prof, role == "scout"))
	}
	return strings.Join(out, "\n")
}

var briefStyleRx = regexp.MustCompile(`<!--\s*Style:\s*([a-z]+)`)

// briefStyle is the style a brief says it was written in, or "".
func briefStyle(text string) string {
	if m := briefStyleRx.FindStringSubmatch(text); m != nil {
		if _, known := styleGuide[m[1]]; known {
			return m[1]
		}
	}
	return ""
}

func styleRank(style string) int {
	for i, s := range styles {
		if s == style {
			return i
		}
	}
	return -1
}

// needsMoreDetail is true when the brief was written for a model that needs less spelled out
// than this one.
func needsMoreDetail(writtenFor, actual string) bool {
	return styleRank(writtenFor) >= 0 && styleRank(actual) > styleRank(writtenFor)
}

// prompt puts together everything a worker reads. meta holds the run (role, label, mode, cwd,
// brief, context, attempts), choice the model it runs on.
func prompt(skillDir string, meta, choice *Obj) string {
	roleText := mustRead(roleFile(skillDir, meta.str("role")))
	brief := mustRead(meta.str("brief"))
	rules := []string{fmt.Sprintf("- Role: %s · Tier: %s · Working directory: %s",
		or(meta.str("label"), meta.str("role")), choice.str("tier"), meta.str("cwd"))}
	if meta.str("mode") == "read" {
		rules = append(rules, "- READ-ONLY run: do not create, modify or delete any file. Commands that only "+
			"read or verify (git diff, tests, linters) are fine.")
	} else {
		rules = append(rules, "- Work only inside the scope the brief gives you. Do not run git commit, push, "+
			"checkout, reset or stash: leave your changes in the working tree.")
	}
	if style := choice.str("style"); styleGuide[style].work != "" {
		rules = append(rules, "- How to work: "+styleGuide[style].work)
		if needsMoreDetail(briefStyle(brief), style) {
			rules = append(rules, "- This brief was written for a model that is given more latitude. Before you "+
				"act, turn it into explicit numbered steps for yourself, list them first in "+
				"your answer, then carry them out in order.")
		}
	}
	rules = append(rules, "- Your final message is the only thing the conductor reads. Follow your role's "+
		"return format, keep it under 400 words, no file dumps.")
	parts := []string{strings.TrimSpace(roleText), "---"}
	if context := meta.str("context"); context != "" {
		parts = append(parts, context)
	}
	parts = append(parts, "## Run context", strings.Join(rules, "\n"))
	var failed []string
	for _, a := range objs(meta.get("attempts")) {
		if a.str("outcome") != "done" {
			failed = append(failed, a.str("provider")+": "+a.str("outcome"))
		}
	}
	if len(failed) > 0 {
		parts = append(parts, "## Previous attempt", fmt.Sprintf("Another agent started this task and stopped (%s). "+
			"Inspect the working tree first (`git status`, `git diff`) and continue from what is already there.",
			strings.Join(failed, ", ")))
	}
	parts = append(parts, "## Task brief", strings.TrimSpace(brief))
	return strings.Join(parts, "\n\n") + "\n"
}

// selfCommand is how to call this helper again: the running program, then its subcommand.
func selfCommand() []string {
	exe, err := os.Executable()
	check(err)
	return []string{exe, "agentack"}
}
