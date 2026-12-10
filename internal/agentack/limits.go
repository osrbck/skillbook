package agentack

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Usage-limit state shared by every agentack run on this machine.
//
// Three sources, in order of trust:
//   - a limit error returned by a provider's CLI -> the provider is exhausted until its reset time
//   - a measured usage percentage (Codex app-server, Claude Code status line data)
//   - agentack's own call counter (informational)

const (
	usageMaxAge   = 6 * time.Hour      // older measurements are ignored
	missingMaxAge = 7 * 24 * time.Hour // re-try a model the account lacked after a week
	stampLayout   = "2006-01-02T15:04:05-07:00"
)

// utcStamp is the time now, to the second, as limits.json keeps it.
func utcStamp(t time.Time) string { return t.UTC().Format(stampLayout) }

// parseTime reads a time from the state file or from a provider: seconds or milliseconds since
// 1970, or an ISO date with or without a zone (none means UTC).
func parseTime(v any) (time.Time, bool) {
	switch x := v.(type) {
	case int, float64:
		n, _ := number(x)
		if n > 1e11 {
			n /= 1000
		}
		return time.UnixMicro(int64(n * 1e6)).UTC(), true
	case string:
		for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05Z07:00",
			"2006-01-02 15:04:05", "2006-01-02T15:04Z07:00", "2006-01-02T15:04", "2006-01-02"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t, true
			}
		}
	}
	return time.Time{}, false
}

func limitsPath() string { return filepath.Join(stateDir(), "limits.json") }

func loadLimits() *Obj { return readOrEmpty(limitsPath()) }

// updateLimits sets fields of one provider's entry and saves the state.
func updateLimits(provider string, kv ...any) {
	state := loadLimits()
	entry := state.child(provider)
	for i := 0; i+1 < len(kv); i += 2 {
		entry.set(kv[i].(string), kv[i+1])
	}
	writeJSON(limitsPath(), state)
}

var resetRx = regexp.MustCompile(`(?i)\b(?:in|after)\s+(?:(\d+)\s*(?:h|hr|hrs|hours?)\b)?\s*` +
	`(?:(\d+)\s*(?:m|min|mins|minutes?)\b)?\s*(?:(\d+)\s*(?:s|sec|secs|seconds?)\b)?`)

// resetMinutes is a best effort at "try again in 2h 15m", "resets in 45 minutes", "retry after
// 3600s"; 0 when the text names no time.
func resetMinutes(text string) int {
	for _, m := range resetRx.FindAllStringSubmatch(text, -1) {
		if m[1]+m[2]+m[3] == "" {
			continue
		}
		h, _ := strconv.Atoi(m[1])
		mi, _ := strconv.Atoi(m[2])
		s, _ := strconv.Atoi(m[3])
		return max(1, h*60+mi+(s+59)/60)
	}
	return 0
}

func markExhausted(provider, text string, cooldown int) {
	minutes := resetMinutes(text)
	if minutes == 0 {
		minutes = cooldown
	}
	until := time.Now().Add(time.Duration(minutes) * time.Minute)
	updateLimits(provider, "exhausted_until", utcStamp(until), "exhausted_reason", head(oneLine(text), 200))
}

func clearLimit(provider string) {
	updateLimits(provider, "exhausted_until", nil, "exhausted_reason", nil)
}

// markMissing remembers that this account cannot use a model, so later runs skip it without
// trying.
func markMissing(provider, model, reason string) {
	state := loadLimits()
	state.child("_missing").set(provider+"\t"+model, obj("at", utcStamp(time.Now()), "reason", head(oneLine(reason), 200)))
	writeJSON(limitsPath(), state)
}

// missingModels are the {provider, model} pairs learned at run time and still fresh.
func missingModels(state *Obj) map[[2]string]bool {
	out := map[[2]string]bool{}
	entries := state.obj("_missing")
	for _, key := range entries.names() {
		at, ok := parseTime(entries.obj(key).get("at"))
		provider, model, found := strings.Cut(key, "\t")
		if ok && found && time.Since(at) <= missingMaxAge {
			out[[2]string{provider, model}] = true
		}
	}
	return out
}

func clearMissing(providers []string) {
	state := loadLimits()
	kept := obj()
	for _, key := range state.obj("_missing").names() {
		if provider, _, _ := strings.Cut(key, "\t"); !contains(providers, provider) {
			kept.set(key, state.obj("_missing").get(key))
		}
	}
	state.set("_missing", kept)
	writeJSON(limitsPath(), state)
}

func setUsage(provider string, windows *Obj, source string) {
	updateLimits(provider, "usage", obj("windows", windows, "source", source, "checked_at", utcStamp(time.Now())))
}

func today() string { return time.Now().UTC().Format("2006-01-02") }

func countCall(provider string) {
	calls := integer(loadLimits().obj(provider).obj("calls").get(today()))
	updateLimits(provider, "calls", obj(today(), calls+1))
}

// availability says whether a provider is usable, and why not. Only meaningful when
// limit_fallback is enabled.
func availability(provider string, cfg, state *Obj) (bool, string) {
	entry := state.obj(provider)
	now := time.Now()
	if until, ok := parseTime(entry.get("exhausted_until")); ok && until.After(now) {
		return false, "limit reached, resets " + until.Local().Format("15:04")
	}
	usage := entry.obj("usage")
	checked, ok := parseTime(usage.get("checked_at"))
	if !ok || now.Sub(checked) > usageMaxAge {
		return true, ""
	}
	threshold := integer(cfg.obj("limit_fallback").get("switch_at_percent"))
	windows := usage.obj("windows")
	for _, name := range windows.names() {
		w := windows.obj(name)
		if reset, ok := parseTime(w.get("resets_at")); ok && !reset.After(now) {
			continue // that window has rolled over since the measurement
		}
		if used, ok := number(w.get("used")); ok && used >= float64(threshold) {
			return false, fmt.Sprintf("%s usage %d%% >= %d%%", name, percent(used), threshold)
		}
	}
	return true, ""
}

// refreshLimits runs the cheap usage probes of the selected providers that have one.
func refreshLimits(cfg *Obj, force bool) {
	fb := cfg.obj("limit_fallback")
	if !(fb.truthy("enabled") && fb.truthy("measure")) && !force {
		return
	}
	state := loadLimits()
	for _, name := range strs(cfg.get("order")) {
		prov := providers[name]
		if prov == nil {
			continue
		}
		last, probed := parseTime(state.obj(name).get("probed_at"))
		if !force && probed && time.Since(last) < time.Duration(prov.probeMinutes)*time.Minute {
			continue
		}
		binary := prov.find(cfg)
		if binary == "" {
			continue
		}
		var data *Obj
		if prov.limitProbe != nil {
			data = prov.limitProbe(binary)
		}
		updateLimits(name, "probed_at", utcStamp(time.Now())) // also when nothing came back
		if windows := data.obj("windows"); windows.size() > 0 {
			setUsage(name, windows, "probe")
		}
	}
}

// fromStatusline takes Claude Code's rate limits out of the JSON its status line command
// receives, and records them.
func fromStatusline(payload *Obj) *Obj {
	limits := payload.obj("rate_limits")
	if limits.size() == 0 {
		limits = payload.obj("rateLimits")
	}
	windows := obj()
	for _, w := range [][2]string{{"five_hour", "5h"}, {"seven_day", "7d"}} {
		window := limits.obj(w[0])
		if used, ok := number(window.first("used_percentage", "utilization", "used_percent")); ok {
			windows.set(w[1], obj("used", used, "resets_at", window.get("resets_at")))
		}
	}
	if windows.size() > 0 {
		setUsage("claude", windows, "statusline")
	}
	return windows
}

func limitsSummary(cfg *Obj) []*Obj {
	state := loadLimits()
	rows := []*Obj{}
	for _, name := range strs(cfg.get("order")) {
		entry := state.obj(name)
		ok, reason := availability(name, cfg, state)
		usage := entry.obj("usage")
		rows = append(rows, obj("provider", name, "available", ok, "reason", orNull(reason),
			"usage", usage.get("windows"), "source", usage.get("source"), "checked_at", usage.get("checked_at"),
			"calls_today", integer(entry.obj("calls").get(today()))))
	}
	return rows
}
