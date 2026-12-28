# worklog

**Turn your AI coding sessions into a work report.** `/worklog` reads the sessions you ran in
Claude Code, Codex, Antigravity, Kiro and OpenCode/OpenChamber on your machine and writes a bullet list of what
got done in a period, grouped by project, with time estimates, commits and issue keys.

> 🇹🇷 Türkçe: [README.tr.md](README.tr.md)

```
/worklog yesterday
```

```
## Worklog · Thu 5 Nov · ≈5h 40m · 3 projects

### shop-api · ≈3h 10m · feat/SHOP-42-cart · SHOP-42, SHOP-45
- ✅ SHOP-42 Fixed cart total rounding and added coupon support (≈1h 50m, 3 commits)
- 🔄 SHOP-45 Started the checkout page; form and validation done, payment step pending (≈1h 05m)
- 🔍 Investigated the flaky webhook test, traced it to a clock-dependent fixture (≈15m)

### portfolio · ≈1h 30m · main
- ✅ Added the agentack project card with cover image (≈40m, 1 commit)
...
Total ≈5h 40m · 6 commits · Claude Code, Codex, Kiro
```

## How it works

```
/worklog <range>
   │
   ├─ 1. collector (part of the skillbook program, read-only)
   │     adapters ── claude · codex · agy · kiro · opencode
   │     → one model: project, branch, your requests, files edited, notable commands,
   │       final agent reply, activity timestamps
   │     → secrets masked, injected context stripped, subagent/workflow threads folded in
   │
   ├─ 2. git: your commits in each detected repo for the same range (all branches)
   │
   └─ 3. the smallest current model of your provider writes the report from that compact
         digest, one question per project, asked side by side; your agent only prints it
```

- **Cheap.** Summarising a digest does not need the model you work with. Like `gitcommit`,
  worklog hands it to your provider's small model (Claude Haiku, GPT Luna, Gemini Helium, Hydrogen or
  Flash-Lite, on Kiro the cheapest listed) through the provider's own CLI. If that model cannot
  be used, your agent writes the report itself from the same digest and rules.

- **Done vs. discussed.** Commits and changed files decide the status: ✅ done, 🔄 in progress,
  🔍 research/analysis.
- **Realistic time.** Gaps longer than 30 minutes count as idle. Parallel sessions in the same
  project aren't double counted.
- **One item per piece of work.** The same feature worked on in Claude and then Codex becomes a
  single bullet.
- **Issue keys** (`ABC-123`) are picked up from branches, commit messages and your requests.

## Supported tools

| Tool | Data read | Status |
|---|---|---|
| Claude Code | `~/.claude/projects/**/*.jsonl` (incl. subagents) | ✅ tested |
| Codex (CLI and IDE) | `~/.codex/sessions/**/rollout-*.jsonl` + `session_index.jsonl` | ✅ tested |
| Antigravity (app, IDE and CLI) | `~/.gemini/antigravity*/conversations/*.db` | ✅ tested |
| Kiro (IDE and CLI) | `~/.kiro/sessions/*/sess_*/` (incl. workflow runs) | ✅ tested |
| OpenCode / OpenChamber | `~/.local/share/opencode` (JSON storage or SQLite) | 🧪 experimental |

Tools that aren't installed are skipped. Locations can be overridden (see [Configuration](#configuration)),
and `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `KIRO_HOME` and `XDG_DATA_HOME` are honored.

## Install

Requirements: git, and one of Claude Code, Codex, Antigravity or Kiro to run it in (desktop
app, IDE or CLI). No Python or other runtime: the helper is part of the skillbook program.
macOS, Linux and Windows, x86-64 and arm64.

```bash
npx @osrbck/skillbook install worklog
```

Or, without Node.js:

```bash
curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh -s -- worklog
```

On Windows without Node, and to choose agents (`--claude`, `--codex`, `--agy`, `--kiro`,
`--all`), see [Install](../../README.md#install).

Update as in [Update](../../README.md#update); remove with `~/.skillbook/bin/skillbook uninstall worklog`.
`skillbook worklog --doctor` (below) shows which session sources it finds on this machine.

## Usage

```
/worklog                       today
/worklog yesterday
/worklog this week             (or: last week, this month, last 3 days, 2026-11-01..2026-11-05)
/worklog since Monday 09:00
/worklog last week for shop-api
/worklog yesterday standup     Done / In progress / Blockers
/worklog this week table       Date | Project | Issue | Work item | Time | Status
```

Natural language works in any language ("dün", "bu hafta", "son 3 gün"). The helper can also be
run by hand:

```bash
~/.skillbook/bin/skillbook worklog report yesterday --in claude   # the report, written by the small model
~/.skillbook/bin/skillbook worklog yesterday --pretty             # the digest as JSON
~/.skillbook/bin/skillbook worklog --doctor                       # which session sources were found
```

## Privacy

- The collector only **reads** files and runs read-only `git log`. It makes no network requests.
- Raw transcripts never reach a model. The model sees a compact digest: your requests (cut to
  280 characters), file paths, notable commands and the final agent reply, with known secret
  formats masked (API keys, tokens, JWTs, private keys, `PASSWORD=` style assignments,
  credentials in URLs).
- That digest is sent to the small model of the provider you are running in, through that
  provider's own CLI and your own login, so it goes wherever that provider sends its
  conversations. Leave sensitive projects out with `exclude_projects`.
- The questions the helper asks are not counted as work in later reports.

## Configuration

Optional. Create `~/.config/worklog/config.json`; every key is optional:

```json
{
  "sources": ["claude", "codex", "agy", "kiro", "opencode"],
  "paths": { "codex": "/mnt/d/Users/me/.codex" },
  "exclude_projects": ["*/clients/secret-*", "dotfiles"],
  "idle_minutes": 30,
  "min_burst_minutes": 5,
  "issue_pattern": "\\b[A-Z][A-Z0-9]{1,9}-\\d{1,6}\\b",
  "git_authors": ["me@work.com", "me@personal.dev"],
  "max_prompts": 8,
  "prompt_chars": 280
}
```

`git_authors` defaults to each repo's `git config user.email`.

## Adding a tool

Each tool is one file in `internal/worklog/` with a `locate` and a `collect` function that
returns sessions. See [CONTRIBUTING.md](CONTRIBUTING.md).

```bash
go test ./internal/worklog/
```

## License

[MIT](../../LICENSE). worklog is a community project and isn't affiliated with Anthropic, OpenAI, AWS or
the OpenCode project.
