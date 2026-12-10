package agentack

import (
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// The saved project profile: the scan in .agentack.json with the project's own corrections
// laid over it, and the sentences that describe it to people and to workers.

func mergeUnits(scanned []*Obj, over *Obj) []*Obj {
	out := []*Obj{}
	known := map[string]bool{}
	for _, u := range scanned {
		known[u.str("name")] = true
		if o := over.obj(u.str("name")); o.size() > 0 {
			u = merge(u, o)
		} else {
			u = u.clone()
		}
		out = append(out, u)
	}
	for _, name := range over.names() {
		o := over.obj(name)
		if !known[name] && o.truthy("path") && contains(layers, o.str("layer")) {
			added := obj("name", name, "language", o.get("stack"), "framework", nil, "commands", obj(),
				"modules", []any{}, "stack", or(o.str("stack"), "app"))
			out = append(out, merge(added, o))
		}
	}
	for _, u := range out {
		u.set("agents", asList(agents(u.str("layer"), or(u.str("stack"), or(u.str("language"), "app")))))
	}
	return out
}

// effective is the saved profile with the project's own overrides applied, or nil when the
// project was never initialised.
func effective(cfg *Obj) *Obj {
	prof := cfg.obj("project")
	if !prof.has("units") {
		return nil
	}
	over := cfg.obj("project_override")
	rest := obj()
	for _, k := range over.names() {
		if k != "units" {
			rest.set(k, over.get(k))
		}
	}
	merged := merge(prof, rest)
	merged.set("units", mergeUnits(objs(prof.get("units")), over.obj("units")))
	if kind := over.str("architecture"); kind != "" {
		merged.set("architecture", prof.obj("architecture").with("kind", kind, "confidence", "set by hand"))
	}
	return merged
}

func projectFile(root string) string { return filepath.Join(root, ".agentack.json") }

// savedProfile is the scan as `init` last wrote it, or nil.
func savedProfile(root string) *Obj { return readJSON(projectFile(root)).obj("project") }

// saveProfile writes the scan into .agentack.json, keeping everything else in that file. It
// reports whether anything changed.
func saveProfile(root string, profile *Obj) bool {
	data := readOrEmpty(projectFile(root))
	if data.has("project") && same(data.get("project"), profile) {
		return false
	}
	writeJSON(projectFile(root), data.set("project", profile))
	return true
}

// setOverride records corrections to the scan: `architecture=microservices`,
// `contracts.check=make contracts`, `units.api.commands.test=make test`. An empty value
// removes the correction.
func setOverride(root string, assignments []string) error {
	data := readOrEmpty(projectFile(root))
	over := data.child("project_override")
	for _, item := range assignments {
		key, value, found := strings.Cut(item, "=")
		if !found {
			return fmt.Errorf("expected key=value, got %s", quoted(item))
		}
		parts := strings.Split(strings.TrimSpace(key), ".")
		last := parts[len(parts)-1]
		if parts[0] == "architecture" && len(parts) == 1 && !contains(kinds, value) {
			return errors.New("architecture must be one of: " + strings.Join(kinds, ", "))
		}
		if last == "layer" && !contains(layers, value) {
			return errors.New("layer must be one of: " + strings.Join(layers, ", "))
		}
		node := over
		for _, p := range parts[:len(parts)-1] {
			node = node.child(p)
		}
		if value == "" {
			node.del(last)
		} else {
			node.set(last, value)
		}
	}
	writeJSON(projectFile(root), data)
	return nil
}

func byName(list []*Obj) (map[string]*Obj, []string) {
	out := map[string]*Obj{}
	var names []string
	for _, u := range list {
		out[u.str("name")] = u
		names = append(names, u.str("name"))
	}
	sort.Strings(names)
	return out, uniq(names)
}

// changes says in words what a re-scan found that differs from the saved profile.
func changes(old, fresh *Obj) []string {
	out := []string{}
	if old.size() == 0 {
		return out
	}
	a, oldNames := byName(objs(old.get("units")))
	b, newNames := byName(objs(fresh.get("units")))
	for _, n := range newNames {
		if a[n] == nil {
			out = append(out, fmt.Sprintf("new unit %s (%s)", n, strings.Join(strs(b[n].get("agents")), ", ")))
		}
	}
	for _, n := range oldNames {
		if b[n] == nil {
			out = append(out, fmt.Sprintf("unit %s is gone", n))
		}
	}
	for _, n := range newNames {
		if a[n] != nil && (!same(a[n].get("framework"), b[n].get("framework")) || !same(a[n].get("layer"), b[n].get("layer"))) {
			out = append(out, fmt.Sprintf("%s is now %s %s", n, show(b[n].get("framework")), b[n].str("layer")))
		}
	}
	was, now := old.obj("architecture").get("kind"), fresh.obj("architecture").str("kind")
	if !same(was, now) {
		out = append(out, fmt.Sprintf("architecture looks like %s now (was %s)", now, show(was)))
	}
	if now := fresh.obj("contracts").get("kinds"); !same(old.obj("contracts").get("kinds"), now) {
		out = append(out, "contracts: "+or(strings.Join(strs(now), ", "), "none"))
	}
	return out
}

// -- what a role gets ----------------------------------------------------------------------

// pickUnit finds the unit a builder works in. The error lists the choices when it is ambiguous.
func pickUnit(profile *Obj, layer, unit, stack string) (*Obj, error) {
	all := objs(profile.get("units"))
	var names, fit []*Obj
	for _, u := range all {
		if unit != "" && (u.str("name") == unit || u.str("path") == strings.TrimRight(unit, "/")) {
			return u, nil
		}
		names = append(names, u)
		if u.str("layer") == layer || u.str("layer") == "fullstack" {
			fit = append(fit, u)
		}
	}
	list := func(units []*Obj, item func(*Obj) string) string {
		var parts []string
		for _, u := range units {
			parts = append(parts, item(u))
		}
		return or(strings.Join(parts, ", "), "none")
	}
	if unit != "" {
		return nil, fmt.Errorf("no unit named %s (units: %s)", unit, list(names, func(u *Obj) string { return u.str("name") }))
	}
	if stack != "" {
		var speaks []*Obj
		for _, u := range fit {
			if stack == u.str("stack") || stack == u.str("language") || stack == u.str("framework") {
				speaks = append(speaks, u)
			}
		}
		if len(speaks) > 0 {
			fit = speaks
		}
	}
	switch len(fit) {
	case 1:
		return fit[0], nil
	case 0:
		return nil, fmt.Errorf("this project has no %s unit (units: %s)", layer,
			list(names, func(u *Obj) string { return u.str("name") + "=" + u.str("layer") }))
	}
	return nil, fmt.Errorf("several %s units: %s; pass --unit", layer,
		list(fit, func(u *Obj) string {
			return fmt.Sprintf("%s (%s)", u.str("name"), strings.Join(strs(u.get("agents")), "/"))
		}))
}

// unitLabel is be-go / fe-angular / fs-next for builders; the role itself for everyone else.
func unitLabel(role string, unit *Obj) string {
	if unit == nil || !contains(builders, role) {
		return role
	}
	stack := or(unit.str("stack"), or(unit.str("language"), "app"))
	switch {
	case unit.str("layer") == "fullstack":
		return "fs-" + stack
	case role == "backend":
		return "be-" + stack
	}
	return "fe-" + stack
}

func commandsLine(u *Obj) string {
	var parts []string
	cmds := u.obj("commands")
	for _, k := range cmds.names() {
		parts = append(parts, fmt.Sprintf("%s: `%s`", k, show(cmds.get(k))))
	}
	return or(strings.Join(parts, " · "), "none detected: find them in the unit's README or CI")
}

func describeUnit(u *Obj) string {
	var bits []string
	for _, b := range []string{u.str("language"), u.str("framework")} {
		if b != "" {
			bits = append(bits, b)
		}
	}
	path := u.str("path")
	if path != "." {
		path = strings.TrimRight(path, "/")
	}
	out := []string{fmt.Sprintf("- Unit: `%s/` · %s · %s", path, strings.Join(bits, " / "), u.str("layer")),
		"- Commands (run inside the unit): " + commandsLine(u)}
	if mods := strs(u.get("modules")); len(mods) > 0 {
		out = append(out, fmt.Sprintf("- Modules in `%s`: %s", mods[0], strings.Join(mods[1:], ", ")))
	}
	return strings.Join(out, "\n")
}

// contractsPlace says where the contracts live.
func contractsPlace(c *Obj) string {
	return or(c.str("root"), or(strings.Join(strs(c.get("roots")), ", "), "the code (tRPC / ts-rest types)"))
}

func describe(profile *Obj, short bool) string {
	a := profile.obj("architecture")
	out := []string{fmt.Sprintf("- Architecture: %s (%s)", a.str("kind"), show(a.get("confidence")))}
	for _, u := range objs(profile.get("units")) {
		line := fmt.Sprintf("- %s `%s/` %s · %s", strings.Join(strs(u.get("agents")), "/"), u.str("path"),
			or(u.str("framework"), show(u.get("language"))), u.str("layer"))
		if mods := strs(u.get("modules")); !short && len(mods) > 0 {
			line += " · modules: " + strings.Join(mods[1:min(len(mods), 8)], ", ")
		}
		out = append(out, line)
	}
	if c := profile.obj("contracts"); c.truthy("kinds") {
		line := fmt.Sprintf("- Contracts: %s in %s", strings.Join(strs(c.get("kinds")), ", "), contractsPlace(c))
		if c.truthy("check") {
			line += fmt.Sprintf(" · check: `%s`", show(c.get("check")))
		}
		out = append(out, line)
	} else {
		out = append(out, "- Contracts: none found; the interface between units is the code itself")
	}
	if short {
		return strings.Join(out, "\n")
	}
	if cmds := profile.obj("commands"); cmds.size() > 0 {
		var parts []string
		for _, k := range cmds.names() {
			parts = append(parts, "`"+show(cmds.get(k))+"`")
		}
		out = append(out, "- Project commands: "+strings.Join(parts, " · "))
	}
	if m := strs(profile.obj("data").get("migrations")); len(m) > 0 {
		out = append(out, "- Migrations: "+strings.Join(m, ", "))
	}
	if b := strs(profile.get("boundaries")); len(b) > 0 {
		out = append(out, "- Boundary checks: "+strings.Join(b, ", "))
	}
	if profile.truthy("e2e") {
		out = append(out, "- E2E: "+show(profile.get("e2e")))
	}
	return strings.Join(out, "\n")
}

// section returns one `## heading` section of a reference file, without the heading; "" when
// the file has no such section.
func section(path, heading string) string {
	text := read(path)
	title := "## " + heading
	for at := 0; at < len(text); {
		i := strings.Index(text[at:], title)
		if i < 0 {
			return ""
		}
		start, after := at+i, at+i+len(title)
		at = after
		if start > 0 && text[start-1] != '\n' {
			continue
		}
		// the rest of the heading line must be blank ("## go" is not "## golang")
		blank := len(text[after:]) - len(strings.TrimLeft(text[after:], " \t\n\r\f\v"))
		lineEnd := strings.LastIndex(text[after:after+blank], "\n")
		if lineEnd < 0 {
			continue
		}
		body := text[after+lineEnd+1:]
		if strings.HasPrefix(body, "## ") {
			return ""
		}
		if end := strings.Index(body, "\n## "); end >= 0 {
			body = body[:end]
		}
		return strings.TrimSpace(body)
	}
	return ""
}

// loadProfile returns the saved profile, or a fresh scan held in memory when init never ran;
// saved says which.
func loadProfile(root string, cfg *Obj) (profile *Obj, saved bool) {
	if prof := effective(cfg); prof != nil {
		return prof, true
	}
	return scan(root), false
}
