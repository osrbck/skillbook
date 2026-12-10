package worklog

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/osrbck/skillbook/internal/provider"
)

// Writing the report is small work: a few bullets per project from a digest. It does not need
// the model the user is working with, so `report` hands it to the smallest current model of
// the provider the user is already on, one question per project, asked side by side. When that
// model cannot be used, the digest and the rules go to a file and the calling agent writes the
// report itself.

const systemPrompt = "You write work reports from digests of coding sessions. Answer with the report text and nothing else."

const dataNotes = `THE DATA
- active_minutes already leaves out idle gaps and merges sessions that ran side by side. Use
  the project's value for the project; never add session minutes together to get it. Session
  minutes can add up to more than the project when sessions overlap: scale the bullets down.
- days holds the minutes per date, for the project and for every session.
- Each session has: tool, title, start and end, prompts (the user's own requests, cleaned and
  masked), files (edited, relative to the repository root), commands (the notable ones: tests,
  builds, git, deploys), last_reply (the agent's final message, usually the best statement of
  what got done) and subtasks (subagents and workflows folded in).
- commits are the user's commits in the period, on any branch.
- is_git false means the folder is no git repository: say "no git repo", not "0 commits".
- prompts can be empty when only the agent's own threads fell into the period: rely on title,
  last_reply and files then.
- detail_omitted on a session means its details were left out to save space: count its time,
  and name its work only as far as the title tells.`

const bulletRules = `RULES
1. One bullet per piece of work, not per session or per prompt. Merge sessions and tools that
   served the same goal (the same issue key, the same files, clearly the same feature). Split a
   long session into several bullets when it covered unrelated things.
2. Outcome first: "Added coupon support to checkout", not "Asked Codex to add coupons". Take it
   from last_reply, commit subjects, files and prompts, in that order of trust.
3. Status:
   ✅ a commit covers it, or last_reply reports it finished (tests or build passed, review
      approved) and files changed. Done but not committed: add "(not committed)".
   🔄 files changed but the work is not finished: nothing says it is complete, a next step
      (deploy, migration, review) is still open, or the user's last request went unanswered.
   🔍 no files changed: investigation, review, planning, questions.
4. Put an issue key at the start of a bullet only when it clearly belongs to that work (it is
   in the branch, the commit subject or the prompt for it). Never invent a key.
5. Time: round to 5 minutes and write it as ≈1h 20m in the report's language (Turkish:
   ≈1s 20dk). Dates in the report's language with short weekday names (Mon 3 Nov, Pzt 3 Kas).
   When a bullet covers part of a session, split that session's minutes by judgment; the
   bullets of a project add up to roughly the project's total.
6. Evidence, briefly: the number of commits, and at most 2 or 3 file or module names when they
   help to recognise the work. No lists of files or commands, no quoted prompts.
7. Commits that no session covers (made by hand) get their own ✅ bullets from their subjects.
8. Base everything on the data. Where it is unclear, describe plainly ("worked on the payment
   webhook") instead of guessing details. Times are estimates: always write ≈.
9. The report will be shared. Leave out secrets, IP addresses, server and host names, SSH
   targets, internal URLs and personal data. A prompt may hold a pasted log or error: say what
   the problem was, do not quote it.`

const sectionFormat = `FORMAT
### <project name> · ≈<time> · <branch(es)> · <ISSUE-1, ISSUE-2>
- ✅ <ISSUE-KEY> <what was achieved, past tense, outcome first> (≈<time>, <n> commits)
- 🔄 <work that changed files but is not finished or committed> (≈<time>)
- 🔍 <analysis, debugging or research with no file changes> (≈<time>)
Leave the branch or the issue part out of the heading when there is none.`

const perDayLine = `The period covers several days: after the bullets add one line with the time per day from
the project's days, like: Mon 3 Nov ≈2h · Tue 4 Nov ≈40m`

var formats = map[string]string{
	"standup": "a standup note with three headings: Done (the ✅ items), In progress (the 🔄 items) and Blockers " +
		"(only when a section names one; leave the heading out otherwise), one line per item with its project",
	"table": "one Markdown table with the columns Date | Project | Issue | Work item | Time | Status, one row per " +
		"bullet per day, ready to paste into a tracker",
	"short": "one line per project with its time and its 1 to 3 main outcomes",
}

// minutes writes a duration rounded to five minutes: ≈1h 20m.
func minutes(n int) string {
	n = (n + 2) / 5 * 5
	switch h, m := n/60, n%60; {
	case h == 0:
		return fmt.Sprintf("≈%dm", m)
	case m == 0:
		return fmt.Sprintf("≈%dh", h)
	default:
		return fmt.Sprintf("≈%dh %dm", h, m)
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// period writes the range in words; its end is exclusive, so the last day is the one before.
func period(start, end time.Time) string {
	last := end.Add(-time.Second)
	if start.Format("2006-01-02") == last.Format("2006-01-02") {
		return start.Format("Mon 2 Jan 2006")
	}
	if start.Year() == last.Year() {
		return start.Format("2 Jan") + " – " + last.Format("2 Jan 2006")
	}
	return start.Format("2 Jan 2006") + " – " + last.Format("2 Jan 2006")
}

func manyDays(start, end time.Time) bool {
	return start.Format("2006-01-02") != end.Add(-time.Second).Format("2006-01-02")
}

func language(lang string) string {
	if lang == "" {
		return "the language most of the prompts are written in"
	}
	return lang
}

func english(lang string) bool {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "en", "english", "ingilizce":
		return true
	}
	return false
}

// budget is how many bytes of digest one question may carry. Antigravity takes the question as
// a command line argument, and those are short, on Windows very short.
func budget(host string) int {
	switch {
	case host == "agy" && runtime.GOOS == "windows":
		return 20000
	case host == "agy":
		return 90000
	}
	return 200000
}

func encode(value any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.Encode(value)
	return strings.TrimSpace(b.String())
}

type slimSession struct {
	sessionOut
	DetailOmitted bool `json:"detail_omitted,omitempty"`
}

type slimProject struct {
	projectOut
	Sessions []slimSession `json:"sessions"`
}

func cutPtr(s *string, n int) *string {
	if s == nil {
		return nil
	}
	short := cut(*s, n)
	return &short
}

// fit makes a project's digest small enough for one question: first with less detail per
// session, then with the oldest sessions reduced to their title and time.
func fit(p projectOut, limit int) string {
	levels := []struct{ prompts, chars, reply, files, commands int }{
		{1 << 30, 1 << 30, 1 << 30, 1 << 30, 1 << 30}, {5, 200, 400, 15, 4}, {3, 140, 250, 8, 0}, {1, 100, 150, 4, 0}}
	var slim slimProject
	for _, level := range levels {
		slim = slimProject{projectOut: p}
		for _, s := range p.Sessions {
			s.PromptsOmitted += max(0, len(s.Prompts)-level.prompts)
			s.FilesOmitted += max(0, len(s.Files)-level.files)
			s.Prompts, s.Files, s.Commands = head(s.Prompts, level.prompts), head(s.Files, level.files), head(s.Commands, level.commands)
			for i, prompt := range s.Prompts {
				s.Prompts[i] = cut(prompt, level.chars)
			}
			s.LastReply = cutPtr(s.LastReply, level.reply)
			slim.Sessions = append(slim.Sessions, slimSession{sessionOut: s})
		}
		if text := encode(slim); len(text) <= limit {
			return text
		}
	}
	for i := range slim.Sessions {
		s := slim.Sessions[i].sessionOut
		slim.Sessions[i] = slimSession{DetailOmitted: true, sessionOut: sessionOut{Tool: s.Tool, ID: s.ID, Title: cutPtr(s.Title, 80),
			Start: s.Start, End: s.End, ActiveMinutes: s.ActiveMinutes, Days: s.Days, Branch: s.Branch,
			Prompts: []string{}, Files: []string{}, Commands: []string{}, Subtasks: []string{}}}
		if text := encode(slim); len(text) <= limit {
			return text
		}
	}
	return encode(slim)
}

func sectionPrompt(p projectOut, data digest, o options, many bool, limit int) string {
	parts := []string{
		"You write one section of a work report. The JSON at the end is a digest of the user's AI coding sessions " +
			"in one project, from " + data.Range.Start + " to " + data.Range.End + " (the end is not included).",
		"Answer with the section in Markdown and nothing else: no introduction, no code fence, no closing remark.\n" +
			"Write in " + language(o.lang) + ".",
		sectionFormat,
	}
	if many {
		parts = append(parts, perDayLine)
	}
	parts = append(parts, dataNotes, bulletRules)
	if o.note != "" {
		parts = append(parts, "The user also asked: "+o.note)
	}
	return strings.Join(append(parts, "DIGEST\n"+fit(p, limit)), "\n\n")
}

// section takes the report section out of a model's answer; the heading is added when the
// model left it out.
func section(answer string, p projectOut) string {
	lines := strings.Split(strings.ReplaceAll(answer, "\r\n", "\n"), "\n")
	var kept []string
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed == "" || strings.HasPrefix(trimmed, "```") {
			continue
		}
		kept = append(kept, strings.TrimRight(line, " \t"))
	}
	for i, line := range kept {
		if strings.HasPrefix(line, "#") {
			return strings.TrimSpace(strings.Join(kept[i:], "\n"))
		}
	}
	return "### " + p.Name + " · " + minutes(p.ActiveMinutes) + "\n" + strings.TrimSpace(strings.Join(kept, "\n"))
}

func bulleted(text string) bool {
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") || strings.HasPrefix(line, "|") {
			return true
		}
	}
	return false
}

// frame is the first and the last line of the report, in English.
func frame(data digest, start, end time.Time) (string, string) {
	tools := map[string]bool{}
	for _, p := range data.Projects {
		for _, t := range p.Tools {
			tools[t] = true
		}
	}
	var labels []string
	for _, a := range adapters {
		if tools[a.name] {
			labels = append(labels, a.label)
		}
	}
	return fmt.Sprintf("## Worklog · %s · %s · %s", period(start, end), minutes(data.Totals.ActiveMinutes), plural(data.Totals.Projects, "project")),
		fmt.Sprintf("Total %s active · %s · data from %s", minutes(data.Totals.ActiveMinutes),
			plural(data.Totals.Commits, "commit"), strings.Join(labels, ", "))
}

// notes are the lines about sources that could not be read fully.
func notes(data digest) []string {
	var out []string
	for _, source := range data.Sources {
		if s, ok := source.(sourceOut); ok && len(s.Errors) > 0 {
			out = append(out, fmt.Sprintf("Note: %s could not be read fully (%s)", s.Label, s.Errors[0]))
		}
	}
	if data.ConfigError != "" {
		out = append(out, "Note: the config file was not used ("+data.ConfigError+")")
	}
	return out
}

func sourceList(data digest) string {
	var parts []string
	for _, source := range data.Sources {
		switch s := source.(type) {
		case sourceOut:
			parts = append(parts, s.Label+" ("+s.Status+")")
		case map[string]string:
			parts = append(parts, s["tool"]+" ("+s["status"]+")")
		}
	}
	return strings.Join(parts, ", ")
}

// handOver writes the digest and the rules to a file for the calling agent to write the report
// from, and says so.
func handOver(why string, data digest, o options, start, end time.Time, stdout io.Writer) int {
	header, closing := frame(data, start, end)
	parts := []string{
		"# Write this work report yourself",
		"The small model could not be used (" + why + "). Write the report from the digest at the end of this file, in " +
			language(o.lang) + ", and print it as your answer. Do not paste the JSON or the prompts.",
		"First line and last line, to be written in the report's language:\n" + header + "\n" + closing,
		"One section per project, in the order of the digest:\n" + sectionFormat,
	}
	if manyDays(start, end) {
		parts = append(parts, perDayLine)
	}
	if o.format != "" {
		parts = append(parts, "Instead of sections per project, the user asked for "+formats[o.format]+".")
	}
	if o.note != "" {
		parts = append(parts, "The user also asked: "+o.note)
	}
	parts = append(parts, dataNotes, bulletRules)
	if extra := notes(data); len(extra) > 0 {
		parts = append(parts, "Add at the end:\n"+strings.Join(extra, "\n"))
	}
	parts = append(parts, "DIGEST\n"+encode(data))
	fh, err := os.CreateTemp("", "worklog-*.md")
	if err != nil {
		fmt.Fprintln(stdout, "Blocked: the report could not be written ("+why+"), and no file could be made for you: "+err.Error())
		return 1
	}
	fh.WriteString(strings.Join(parts, "\n\n") + "\n")
	fh.Close()
	fmt.Fprintf(stdout, "NEED-REPORT: the small model could not be used (%s).\nRead %s and write the report it describes.\n", why, fh.Name())
	return 3
}

func report(o options, data digest, start, end time.Time, stdout io.Writer) int {
	if o.format != "" && formats[o.format] == "" {
		fmt.Fprintln(stdout, "Blocked: --format takes standup, table or short, got: "+o.format)
		return 2
	}
	if len(data.Projects) == 0 {
		fmt.Fprintf(stdout, "No AI session activity found for %s.\nSources: %s\n", period(start, end), sourceList(data))
		for _, n := range notes(data) {
			fmt.Fprintln(stdout, n)
		}
		return 0
	}
	host := o.host
	if host == "" {
		host = provider.DetectHost()
	}
	if !provider.IsHost(host) {
		return handOver("--in must name the provider you are running in: "+strings.Join(provider.Hosts, ", "), data, o, start, end, stdout)
	}
	binary := provider.FindCLI(host)
	if binary == "" {
		return handOver("the "+host+" CLI is not on PATH", data, o, start, end, stdout)
	}
	model := provider.PickSmall(host, provider.ListModels(host, binary))
	timeout := time.Duration(o.timeout) * time.Second
	ask := func(prompt string) (string, string) {
		return provider.Ask(host, binary, model, systemPrompt, prompt, timeout)
	}

	sections, failures := make([]string, len(data.Projects)), make([]string, len(data.Projects))
	var wg sync.WaitGroup
	slots := make(chan bool, 4)
	many := manyDays(start, end)
	for i, p := range data.Projects {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- true
			defer func() { <-slots }()
			prompt := sectionPrompt(p, data, o, many, budget(host))
			for attempt := 0; attempt < 2 && sections[i] == ""; attempt++ {
				answer, why := ask(prompt)
				if why == "" && !bulleted(answer) {
					why = "the answer was no report section"
				}
				if failures[i] = why; why == "" {
					sections[i] = section(answer, p)
				}
			}
		}()
	}
	wg.Wait()
	for _, why := range failures {
		if why != "" {
			return handOver(why, data, o, start, end, stdout)
		}
	}

	header, closing := frame(data, start, end)
	if !english(o.lang) {
		answer, why := ask("Translate these two lines of a work report into " + o.lang + ". Keep ##, · and ≈ and the numbers, " +
			"and write the time units the way that language does (Turkish: ≈1s 20dk). Answer with the two lines only.\n\n" +
			header + "\n" + closing)
		if lines := strings.Split(strings.TrimSpace(answer), "\n"); why == "" && len(lines) >= 2 && strings.HasPrefix(lines[0], "## ") {
			header, closing = strings.TrimSpace(lines[0]), strings.TrimSpace(lines[len(lines)-1])
		}
	}
	body := strings.Join(sections, "\n\n")
	if o.format != "" {
		answer, why := ask("Below is a work report with one section per project. Rewrite its content as " + formats[o.format] +
			". Write in " + language(o.lang) + ". Keep every fact, time and issue key; add nothing. " +
			"Answer with the result in Markdown and nothing else.\n\n" + body)
		if why == "" && strings.TrimSpace(answer) != "" {
			body = strings.TrimSpace(answer)
		}
	}
	lines := []string{header, "", body, "", closing}
	lines = append(lines, notes(data)...)
	if model == "" {
		model = "its default model"
	}
	fmt.Fprintln(stdout, strings.Join(append(lines, "Written by "+model+" ("+host+")"), "\n"))
	return 0
}
