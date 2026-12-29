---
name: worklog
description: Scans local AI coding sessions (Claude Code, Codex, Antigravity, Kiro, OpenCode/OpenChamber) for a time range and writes a bullet-point report of the work done, grouped by project with time estimates, commits and issue keys. Use when the user runs /worklog or asks what they worked on in a period.
compatibility: Needs the skillbook program (npx @osrbck/skillbook install worklog). Claude Code, Codex, Antigravity or Kiro.
disable-model-invocation: true
---

# worklog

One command does the whole job. The helper reads the user's local AI coding sessions for the
period, has the smallest current model of the provider you are running in write the report,
and prints it. **You do not read sessions, summarise or write the report yourself.**

```bash
"skillbook" worklog report <range> --in <claude|codex|agy|kiro> --lang <language> [flags]
```

In PowerShell put `& ` in front of the command. `--in` is the provider you are running in right
now: Claude Code → `claude`, Codex → `codex`, Antigravity → `agy`, Kiro → `kiro`. `--lang` is
the language the user writes in (`English`, `Türkçe`, …). The helper reads the sessions of all
the tools, whichever one you are running in, and only reads.

If the shell cannot find `skillbook`, use `"$HOME/.skillbook/bin/skillbook"` in its place. If the
program is missing or cannot be run (an antivirus may have blocked or removed it), stop: give the
user the error and how to install it (`npx @osrbck/skillbook install worklog`, or see
github.com/osrbck/skillbook). Do not do the helper's work yourself, and never install it without
their yes.

## Range

Map what the user asked for to the range; the default is `today`. Use the current local date
(run `date` if you are unsure of it).

| User says (any language) | Range |
|---|---|
| today, bugün | `today` |
| yesterday, dün | `yesterday` |
| this week, bu hafta | `this-week` |
| last week, geçen hafta | `last-week` |
| this month / last month | `this-month` / `last-month` |
| last N hours/days/weeks, son N saat/gün/hafta | `Nh` / `Nd` / `Nw` |
| a day, or from–to | `2026-11-03` or `2026-11-01..2026-11-05` |
| since Monday 09:00, specific hours | `--since 2026-11-02T09:00 --until now` in place of the range |

## Flags

| The user says | Flag |
|---|---|
| a project name | `--project <text>` |
| only some tools | `--sources claude,codex` |
| `standup` | `--format standup` (Done, In progress, Blockers) |
| `table`, `tablo` | `--format table` (rows to paste into a tracker) |
| `short`, `kısa` | `--format short` (one line per project) |
| any other wish about the report (`per day`, `only the API work`) | `--note '<those words>'` |

## Output

Print the report the command printed, in the user's language, and stop. Keep the headings,
bullets, times and issue keys exactly as they are. No introduction, no account of what you ran,
no advice, no closing sentence. Do not write a file unless the user asks for one.

- **`NEED-REPORT`** (exit code 3): the small model could not be used. Read the file the message
  names (it holds the format, the rules and the digest) and write the report it describes as
  your answer.
- **`No AI session activity found`**: say so, with the sources it lists, and stop.
- **`Blocked:`**: print it.

## When the user asks something else

- Why a tool is missing: `"skillbook" worklog --doctor` shows which session sources were
  found and where.
- The data itself: `"skillbook" worklog <range> --pretty` prints the digest as JSON
  (projects, sessions, minutes, commits) without writing a report.

## Rules

- Never print secrets. The helper masks known patterns; if you still notice a credential in a
  report, leave it out. The report is meant to be shared.
- Times are estimates from activity timestamps: they stay marked with ≈.
