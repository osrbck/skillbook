# Changelog

Since skillbook 0.5.0 this skill has no version of its own: it carries the version of the
skillbook program, and its changes are listed in the [root changelog](../../CHANGELOG.md), each
line starting with the skill's name. What follows is its history until then, under the version
numbers it had.

## [0.3.0] - 2026-12-10

### Changed
- The report is written by the smallest current model of the provider you are running in
  (Claude Haiku, GPT Luna, Gemini Hydrogen or Flash-Lite, on Kiro the cheapest listed), not by
  the model of your session: `skillbook worklog report <range> --in <provider>` collects, asks
  that model one question per project side by side and prints the finished report. The agent
  only prints it. When the small model cannot be used the helper says `NEED-REPORT` and the
  agent writes the report from the digest and rules in the file it names
- The helper is Go and part of the skillbook program; Python is no longer needed, and the skill
  runs on Windows too. The digest (`skillbook worklog <range>`) and `--doctor` are unchanged
- A date on its own (`2026-11-03`) means that day. It used to mean from that day until now
- A project's digest that is too long for one question is cut down in steps: less detail per
  session first, then the oldest sessions reduced to title and time (`detail_omitted`)

### Added
- `--lang`, `--format standup|table|short` and `--note` on `report`
- The report's last line names the model that wrote it

### Fixed
- Questions that skillbook's own helpers put to a small model (gitcommit plans, worklog
  reports) no longer show up as projects in the report
- The `.jsonl` of a Claude Code session is read before the transcripts of its subagents, so
  files and commands are listed in the order of the main session
- On Windows the workspace of an Antigravity conversation is read as `C:\work`, not `/C:/work`
- Files a session recorded through a symlink (on macOS every path under `/var`, or a linked
  project folder) are listed relative to the project again instead of by their full path

## [0.2.0] - 2026-11-11

### Added
- Antigravity adapter (experimental): reads the conversation databases of the app, the IDE and
  the CLI (`~/.gemini/antigravity*/conversations/*.db`): requests, edited files, commands, the
  final answer and activity times
- Runs in all four hosts: Claude Code, Codex, Antigravity and Kiro (`install.sh --agy`, `--kiro`)

## [0.1.0] - 2026-11-06

### Added
- `/worklog` skill for Claude Code and Codex
- Collector with adapters for Claude Code, Codex, Kiro and OpenCode/OpenChamber (experimental)
- Subagent (Claude, Codex) and workflow (Kiro) threads folded into their root session
- Idle-aware time estimates per session, project and day; parallel sessions not double counted
- Git commit lookup per repo, issue key detection, secret masking
- Report formats: default bullets, standup, table, short
- `--doctor`, `--project`, `--sources`, config file, installer with `--codex` / `--all` / `--uninstall`
