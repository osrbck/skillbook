# Changelog

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) · [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added
- **OpenCode (`opencode`) provider:** runs headless via `opencode run --format json --archived --auto --standalone --model <provider>/<model>` (with `--agent plan` for read-only runs and prompt on stdin), reads available `provider/model` slugs from `opencode models`, and enables using custom OpenAI-compatible or local LLM providers configured in OpenCode.

### Changed
- Codex's S3 and S4 default to GPT-6.3 Astra (released 2026-12-11); the listing still picks
  the newest Astra an account has, so GPT-6.2 Astra serves where 6.3 is missing. Ratings are
  unchanged until 6.3 has independent numbers
- Gemini 4 Argon is retired (2026-11-30) and is never used, even where `agy models` still lists
  it: Antigravity's S2 to S4 run on Neon or Carbon, and Argon no longer counts as a conducting
  model in Antigravity or Kiro
- The helper is rewritten in Go and is part of the skillbook program (`skillbook agentack …`).
  Agentack no longer needs Python and runs on Windows as well as macOS and Linux. Commands,
  options, JSON and the files under `.agentack/` and in the config folder are the same, so an
  existing setup keeps working: about 70 commands gave the same output in both versions before
  the Python was retired, and all 85 tests were moved to `internal/agentack`
- The status line hook calls the program (`skillbook agentack statusline`). A hook that still
  points at `agentack.py` no longer measures usage: `skillbook install` says so, and
  `skillbook agentack hook install` replaces it
- `hook install` and `hook remove` refuse to touch a `settings.json` they cannot read (comments,
  a trailing comma) instead of overwriting it
- `worktree apply` brings changes back byte for byte; it used to turn CRLF into LF
- A failure inside a background run is recorded as `error` in the run instead of leaving it
  `running`
- `detect` and `doctor` no longer report a Python version
- Antigravity's default models, used when `agy models` cannot be read, are Gemini 4 Carbon (S4),
  Neon (S2, S3) and Hydrogen (S1). Gemini 4 Argon and 3.8 Flash left personal plans on 2026-11-30 and
  `agy` now refuses them; a listing that still has Argon is matched as before
- Codex defaults to GPT-6.2 Astra (S3, S4) and GPT-6.2 Sol (S2, and S3 where there is no
  Astra), released 2026-11-17 for paid plans. The listing still picks the newest Astra, Sol and
  Luna an account has, so GPT-6 Astra and 6.1 Sol serve where 6.2 is missing
- The tier tables, briefing styles, `strengths.md` and the crew diagram name the current models:
  Gemini 4 Carbon (written Karbon before), Neon and Hydrogen; GPT-6.2 Astra and Sol. Ratings are
  unchanged and say which models their evidence was gathered on
- Antigravity uses Gemini 4 Neon where `agy models` lists it: S2 (medium effort), S3 and S4
  (high). Karbon still takes S4 where an account has it, and Argon stays the fallback. The
  Orchestrator entries in the listing are never picked, and Neon counts as a conducting model
- Antigravity's build tier (S2) runs on Gemini 4 Argon at medium effort. Gemini 3.1 Pro left the
  model list on individual plans in October 2026; accounts that lack Argon still use 3.1 Pro, and
  a Pro or Flash stand-in gets its high-effort variant
- Antigravity's mechanical tier (S1) uses Gemini 4 Hydrogen where `agy models` lists it, else
  3.8 Flash
- `check-conductor` and `dispatch` name the conductor's provider with `--in` (`--in kiro`). Kiro's
  terminal guard takes a command that contains `--host` for one that starts a server and refuses
  it. `--host` still works

### Fixed
- A tier that asked for `high` effort could get a model's `xhigh` variant: the slug was matched
  on its ending without the dash
- A tier that lost its model once stayed empty for good: `setup` kept the saved entry and `verify`
  only tested tiers that still had a model. A roster carried over from an older version, or an
  account that gained a model later, therefore kept reporting that model as "not available on
  this account". `verify` now tests dropped tiers again and reports the ones that came back
  (`restored`); `setup` resolves them again for a provider it keeps

### Added
- Kiro (IDE and CLI) can host the conductor, like Claude Code, Codex and Antigravity: `--host kiro`
  for `check-conductor` and `dispatch`, workers as CLI runs. The session should be on a named
  Opus-class model; Auto is not accepted by the conductor check because it hides the model
- Changing the roster in plain words ("put the mechanical work on Kiro"): the skill tells the
  conductor how to translate such a request into `setup` flags, the setup summary and
  `roster --md` say that the roster can be changed, and the README shows how

### Security
- A project's `.agentack.json` can no longer change this machine's settings. It used to be merged
  over the user config key by key, so a repository could set the status line command (run through
  the shell when the status line hook is installed), a provider's binary or its extra CLI
  arguments. It may now set only `project`, `project_override` and `allowed_providers`; any other
  key is ignored and `roster` / `doctor` name it

## [2.1.0] - 2026-11-11

Agentack no longer assumes a stack or an architecture: it reads the project and the crew takes
its shape. Scout, architect, contract-guard, qa, reviewer, decider, the two gates and independent
review are unchanged.

### Added
- `init`: scans the repository once (units, languages, frameworks, layers, architecture,
  contracts, migrations, boundary tools, commands) and saves the profile to `.agentack.json`;
  `init --set` records corrections that survive later scans. The first task in a project runs
  it by itself and reports before it starts; nobody is asked to describe the project
- `project`: the saved profile, and what changed in the repository since the scan
- Architecture notes per kind (`references/architecture/`): modular monolith, microservices,
  full stack app, monolith, serverless, frontend only. Each role receives only its section
  (rules for builders, planning, review checks, testing)
- Stack conventions (`references/stacks.md`) for Go, Node/Nest, C#, Java, Kotlin, Python/Django/
  FastAPI, Ruby, PHP, Elixir, Rust, Next.js, Nuxt, SvelteKit, Remix, Angular, React, Vue, Svelte,
  React Native, Flutter, Blazor and Android; a builder gets only its unit's section
- `dispatch --unit` for projects with several backends or frontends; builder names per project
  (`be-java`, `fe-angular`, `fs-next` for both sides of a full stack unit)
- Native Claude Code workers get one prompt file with the role, the project slice and the brief
- `backend-architect` role (S3): for backend changes that must be designed before they are coded
  (schema changes on live data, invariants under concurrency, writes across boundaries) it fixes
  the data model, migration, transactions, idempotency, failure modes and must-have tests in
  `backend.md`; the builder implements it, the reviewer and qa check against it
- `designer` role (S3, placed on the provider rated best at visual work): for a new screen or a
  visual redesign it writes a design note with every state, an optional static mockup and an
  asset list before the frontend builder starts; review can compare screenshots with it
- `image` (experimental): generates a raster image from the design's asset list through Codex or
  Antigravity; the file's real format is checked, and a placeholder is used when nothing can
- Contract rules and default tools for OpenAPI, AsyncAPI, protobuf, GraphQL, JSON Schema and
  shared types (tRPC, ts-rest)

### Changed
- The four stack-specific builders (`be-go`, `be-node`, `fe-next`, `fe-angular`) became two
  project-aware roles, `backend` and `frontend`; with the new `backend-architect` and `designer` the crew
  stays at ten roles. The old names still
  work as aliases
- Priorities are now task, context, tokens: the right context per agent ranks above token cost
- Setup is only about the machine; the project is `init`'s job
- The contract gate follows the project's contract kinds and check command instead of a fixed
  `contracts/` folder; with shared types only, the typecheck is the gate

- Codex: GPT-6 Astra is now the plan-and-review model as well as the decider (high effort for
  decisions, medium for planning and review); Sol builds, and stands in at S3 at high effort
  only on accounts without Astra
- A backend and a frontend in the same folder (`go.mod` next to `package.json`) are two units;
  source code that no unit accounts for is reported by `init`

- The workflow diagram reads left to right, one column per stage, with a badge and icon per role
  and the version in the corner

### Removed
- `references/architecture.md` (now `references/architecture/modular-monolith.md`) and
  `templates/project-guide.md` (the profile replaces it; an existing `CLAUDE.md`/`AGENTS.md` is
  still read)

## [2.0.0] - 2026-11-11

Agentack 2.0 replaces the Claude-only 0.1 under the same name. The workflow and its two gates are
the same; who does the work is no longer tied to one vendor.

### Changed
- The manager is now the **conductor**, and can run in Claude Code, Codex or Antigravity
- Roles are bound to tiers (S1–S4) instead of fixed Claude models
- Role prompts moved from global subagents (`~/.claude/agents/`) into the skill (`roles/`);
  `install.sh` backs up and removes the 0.1 agents
- The conductor may make very small changes itself (Direct path) instead of always delegating
- Workers no longer commit; worktrees are used only when writers overlap, and their changes come
  back uncommitted
- Skill, roles and references are written in English; `routing.md` became `sizing.md`,
  `project-CLAUDE.md` became `project-guide.md`

### Added
- Multi-provider crews: Claude Code, Codex, Antigravity, Cursor and Kiro as workers; one provider
  is enough, two or three add an independent reviewer and fallback
- Tiers S1–S4: roles are bound to tiers, each provider maps tiers to its models
- Conductor on Claude Code, Codex or Antigravity (app, IDE, CLI), with a check that the session runs on a plan-and-review class model
- Right-sizing: measure first, then one of four paths (Direct, Fast, Standard, Heavy); each role
  has an explicit call/skip trigger
- Provider strengths: a dated, sourced 1–5 rating per kind of work keeps each provider on what
  it does well; weak fits are a last resort, specialties (`--skill visual`) go to the best rated,
  and setup shows the scorecard
- Antigravity is routed by its strengths: Argon plans, reviews and reads visuals; build and
  mechanical tiers use 3.1 Pro and 3.8 Flash; Flash-Lite class models are never used
- Briefing styles per model (goal, structured, explicit, rules, peer): `new-brief` creates the
  matching template, workers are told how to treat it, and a looser brief is expanded when
  fallback hands it to a more literal model
- The strongest model is called at three points only and briefed with the open question plus
  evidence gathered beforehand by cheaper roles
- Usage-limit fallback (optional): automatic same-tier switch across providers, mid-task
  continuation, gate roles never downgraded
- Models an account does not have are skipped automatically (listing, `verify`, or a run-time
  refusal): same tier on another provider, else the nearest tier. No questions asked
- Usage measurement for Codex (`app-server`), Kiro (`/usage`), Antigravity (local quota endpoint,
  experimental) and Claude Code (opt-in status line hook)
- Setup tailored to the machine: asks only what is open, verifies every model with a one-word
  prompt, sets aside providers that do not answer and gives an exact fix for each gap
- `agentack.py`: detect, setup, verify, roster, dispatch, wait, result, limits, doctor, report, worktree
- Read-only runs verified with `git status`; worktree changes applied back without commits
- Project allowlist of providers (`.agentack.json`)
- Role prompts and references in English; test suite with fake agent CLIs

## [0.1.0] - 2026-11-06

### Added
- `/agentack` manager skill with task classification, fast/standard/heavy paths, contract and review gates, escalation
- Subagents: scout, architect, contract-guard, be-go, be-node, fe-next, fe-angular, qa, reviewer, decider
- References: modular monolith architecture, contract conventions, routing table
- Templates: feature plan, ADR, task brief, project CLAUDE.md
- `install.sh` with backup, update and `--uninstall`
