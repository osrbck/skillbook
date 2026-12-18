# Changelog

Since skillbook 0.5.0 this skill has no version of its own: it carries the version of the
skillbook program, and its changes are listed in the [root changelog](../../CHANGELOG.md), each
line starting with the skill's name. What follows is its history until then, under the version
numbers it had.

## In skillbook 0.3.0 and 0.4.0 - 2026-12-10

### Changed
- The helper is rewritten in Go and is part of the skillbook program (`skillbook deepsearch …`).
  The skill no longer needs Python and runs on Windows as well as macOS and Linux. Commands,
  flags, JSON and the files of a run are the same: the old Python tests passed against the new
  program, and about 110 commands gave byte-identical output in both, before the Python was
  retired. The tests now live in `internal/deepsearch`
- Role files are read from the installed skill folder; the program carries a copy for a machine
  where that folder is missing
- On Windows Antigravity always gets its prompt as a file, never as a command line argument
- A CLI that has exited but left a helper holding its output is given 10 seconds, then its
  answer is used; it used to be lost at the timeout
- Long options can no longer be shortened (`--dir` for `--direction`)
- Antigravity's defaults are Gemini 4 Carbon (`top`), Neon (`deep`) and Hydrogen (`fast`):
  Gemini 4 Argon and 3.8 Flash left personal plans on 2026-11-30 and `agy` refuses them. The
  `fast` tier now finds Hydrogen in the listing; it found no model once Flash was gone
- Codex defaults to GPT-6.2 Astra (`top`, `deep`) and GPT-6.2 Sol (`fast`), released 2026-11-17
  for paid plans; the listing still picks the newest Astra and Sol an account has
- Antigravity's `top` and `deep` tiers use Gemini 4 Neon where `agy models` lists it, ahead of
  Argon (Karbon still comes first for `top`); Kiro's `top` tier also takes Neon before Argon

## [0.1.0] - 2026-11-13

### Added
- A research method after the `autoresearch` skill of Orchestra Research's AI-Research-SKILLs,
  adapted to research on the web: a survey before the plan; a hypothesis per researcher, fixed
  before the search (the plan is copied as it was run); `notes.md` as the run's memory; `log.md`
  as its decision record; and `reflect` after each cycle: conclude, or open another cycle to
  deepen, broaden or pivot, as far as the degree allows (`low` 1, `medium` 2, `hard` 3)
- A team design after Anthropic's multi-agent research system and its `deep-research` skill:
  the question sets the number of researchers (`start --researchers N`, 1 to 8); each gets an
  objective, a boundary ("Not yours") and source guidance; researchers return dense notes (one
  fact per bullet with its link, takeaway and gaps per question) within a budget of searches; a
  writer agent in a clean context writes the final document at `medium` and `hard`;
  `start --builds-on <run>` gives a follow-up run the earlier document as background
- Checks that use no model: every cited link is opened before the review and the dead ones are
  given to the reviewer; `digest.md` gives the orchestrator the takeaways, gaps and verdicts
  without the full documents; `check` lists every source in the final document that nobody on
  the team cited and every link that does not open. The link check never contacts private or
  local addresses; `setup --links off` turns it off
- `/deepsearch <low|medium|hard> <topic>`: the called session orchestrates a team of researchers
  and reviewers and writes one cited document from research that has been reviewed
- Degrees: `low` (2 researchers on fast models), `medium` (3 on thorough models), `hard` (4 on
  the strongest models, plus a second review panel); with no degree it asks
- The reviewer always runs on the strongest model of the first provider, and the second panel on
  another vendor where there is one; the verdict per researcher decides who revises
- Researchers run in parallel through the provider CLIs (Claude Code, Codex, Antigravity, Kiro)
  with web tools only: no shell, no file edits, no permission bypass
- A provider that fails, hits a usage limit or lacks a model is replaced by the next one; with no
  CLI at all the calling session plays every role itself
- `setup`, `verify`, `roster`, `init`, `status`: choose providers, models per tier (`fast`,
  `deep`, `top`), who reviews, the team size per degree, timeouts, output folder and language;
  `verify` pings every model, checks web search and drops what the account does not have
- `.deepsearch.json` for a project: output folder, language, focus, citation style, preferred
  and avoided sources, allowed providers. It cannot change binaries, models or team sizes
