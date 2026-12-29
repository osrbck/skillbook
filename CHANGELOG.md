# Changelog

Changes to skillbook: the program, the installer and the four skills. A line about a skill starts
with its name. Until 0.5.0 each skill had a version and a changelog of its own; that history is in
`skills/<skill>/CHANGELOG.md`.

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Since 0.3.0 the repository has
versions: a version is a release of the skillbook program, on GitHub and on npm.

## [Unreleased]

### Changed
- Every skill stops and tells the user when the program is missing or cannot be run, for example
  because an antivirus removed it, instead of doing the helper's work itself. The READMEs say what
  to do when Windows Defender flags `skillbook.exe`
- `agentack`: Antigravity's mechanical tier (S1) runs on Gemini Helium (released 2026-12-18,
  Hydrogen's successor at the same price) where `agy models` lists it, else on Gemini 4 Hydrogen
  as before; the default when the listing cannot be read is `gemini-helium`. The rating stays at 2
- `gitcommit`, `worklog`: in Antigravity the small model is Gemini Helium where it is listed and no
  Flash-Lite is, before Hydrogen; a dry run with `gemini-helium-low` returned a valid commit plan

### Fixed
- `gitcommit`, `worklog`: a model in `agy models` whose slug carries no version number
  (`gemini-helium-low`) was skipped, so the small model fell back to Hydrogen

## [0.5.0] - 2026-12-18

Skills work without our installer, release files prove where they were built, and there is a first
evaluation.

### Added
- `agentack`: OpenCode (`opencode`) as a sixth provider, for workers on any model set up in
  OpenCode, local ones and OpenAI-compatible gateways included. Models are read from `opencode
  models` (embedding, speech and other utility models are left out), read-only roles run as
  OpenCode's `plan` agent, and a tier is pointed at a model with `setup --model
  opencode:S2=<provider>/<model>`. Its usage cannot be measured ahead of a limit, and it is rated 3
  throughout until it has been used more. Contributed by @gurkan0791
- Release files carry a signed build provenance attestation (`gh attestation verify <file> --repo
  osrbck/skillbook`), and the `npm` job checks it before it publishes the same files
- `eval/`: a small evaluation of `gitcommit`'s grouping and of `agentack`'s sizing and review, with
  its cases, raw results and limits. `go run ./eval report` rebuilds the tables; CI calls no model
- `scripts/validate.py` also checks for leftover placeholders, the size of `SKILL.md` (under 24,000
  bytes) and the length of `compatibility`

### Changed
- `agentack`: setup, changing the roster, init and how to use the strongest model moved from
  `SKILL.md` to `references/` (`setup.md`, `roster.md`, `init.md`, `strongest-model.md`), which
  `SKILL.md` points to where they are needed. No rule changed. `SKILL.md` is now about 21 KB, under
  the 24,000 bytes Antigravity loads in full
- `agentack`: Codex's S3 and S4 default to GPT-6.3 Astra (released 2026-12-11); the listing still
  picks the newest Astra an account has, so GPT-6.2 Astra serves where 6.3 is missing. Ratings are
  unchanged until 6.3 has independent numbers
- `agentack`: Gemini 4 Argon is retired (2026-11-30) and is never used, even where `agy models`
  still lists it: Antigravity's S2 to S4 run on Neon or Carbon, and Argon no longer counts as a
  conducting model in Antigravity or Kiro
- `deepsearch`: Codex's `top` and `deep` default to GPT-6.3 Astra (released 2026-12-11); the newest
  Astra an account lists is still preferred
- `deepsearch`: Gemini 4 Argon is retired (2026-11-30) and is never used, even where `agy models`
  still lists it
- One version for everything: a skill no longer has a version of its own. `skillbook version` and
  every helper (`skillbook gitcommit --version` and the others) report the version of the program,
  and the skills' changes are listed here, each line starting with the skill's name. `agentack` was
  2.1.0 before, `gitcommit` and `worklog` 0.3.0, `deepsearch` 0.1.0; the changelogs in the skills'
  folders keep that history
- Skills call the program as `"skillbook"` instead of the `{{skillbook}}` placeholder, so a skill
  copied without `skillbook install` works wherever the program is on PATH, and says what to install
  when it is missing. `install` still writes the program's full path
- npm publishing signs in through trusted publishing (OIDC); the `NPM_TOKEN` secret is only a
  fallback until that is set up (see "One-time setup" in `CONTRIBUTING.md`)
- The release workflow fits GitHub's immutable releases, removes a draft left by a run that was cut
  off, accepts only `vX.Y.Z`, and runs once per version at a time

### Fixed
- `agentack`: two examples in `references/sizing.md` contradicted the sizing rules: a page with its
  own table and transfers of credits are Heavy (schema change, money), not Standard
- `agentack`: `dispatch` and `new-brief` work when the skill is in no agent's own skills folder (a
  project's skills folder, a copy made by another tool): the helper writes the copy of the skill
  built into the program to its state folder once and uses that. It used to refuse
- The release waits up to 45 minutes for npm's scan of the six system packages (it was 15 per
  package), and running it again goes on from where it stopped
- The release publishes the npm launcher only after all six system packages can be downloaded. npm
  makes a new version visible after a few minutes; a launcher installed in that gap had no program
  to start (`the build for … is not installed`), and installing again did not repair it
- `worklog` reads the files of a Codex `apply_patch` on Windows in full: a path was cut at its first
  backslash
- `agentack init` lists a migrations folder once on macOS and Windows, whose file systems do not
  tell `Migrations` from `migrations`

## [0.4.0] - 2026-12-10

Every helper is in the program; no skill needs Python.

### Changed
- Every skill's helper is part of the skillbook program now: `worklog`, `deepsearch` and
  `agentack` followed `gitcommit` (`skillbook worklog …`, `skillbook deepsearch …`,
  `skillbook agentack …`). No skill needs Python any more, and all four run on Windows as well
  as macOS and Linux. Each skill's changelog has the details
- `worklog` 0.3.0: the report is written by the provider's smallest current model, as
  `gitcommit`'s plan is (see `skills/worklog/CHANGELOG.md`)
- The code that finds a provider's CLI, lists its models, picks the small one and asks it a
  question moved out of `gitcommit` into `internal/provider`, which `worklog` shares
- The program is built with Go 1.26 and has one dependency outside the standard library:
  `modernc.org/sqlite`, SQLite in pure Go, which `worklog` needs to read Antigravity and
  OpenCode sessions. It still needs no C compiler and builds for all six systems from one
  machine. With every helper and SQLite inside, a binary is about 12 MB (it was 4)
- `skillbook install` says so when a Claude Code status line still calls agentack's old Python
  helper, and how to point it at the program
- CI no longer runs Python tests; the `go` job covers every helper. `scripts/validate.py` (the
  check of a skill's structure) is the only Python left, and it is a tool for contributors

### Fixed
- A Windows checkout no longer turns line endings into CRLF (`.gitattributes`), which failed
  the `gofmt` check there and would have changed the skills built into a Windows build

## [0.3.0] - 2026-12-10

The first release of the skillbook program: on GitHub, and on npm as `@osrbck/skillbook`.

### Added
- One program, `skillbook`, replaces the bash installer and is where the skills' helpers are
  moving to. It is built for Linux, macOS and Windows on x86-64 and arm64, has the skills inside
  it, and installs them with `skillbook install [skill...] [--claude|--codex|--agy|--kiro|--all]`
  without Python, bash or a clone of the repository
- `install.sh` (macOS, Linux, Git Bash) and `install.ps1` (Windows PowerShell) download the
  right build from the latest release, check it against the release's `SHA256SUMS` and run it:
  `curl -fsSL …/install.sh | sh`
- An npm package, `@osrbck/skillbook`, as a second way to install: `npx @osrbck/skillbook install`
  is the same command on Linux, macOS and Windows. It is a launcher; the program comes from an
  optional dependency per system (`@osrbck/skillbook-<platform>-<arch>`), so no install script
  runs. `scripts/npm-build.mjs` makes the packages from the release binaries
- A `release` workflow that builds the six binaries and their checksums and publishes them, on
  a version tag or started by hand with a version; a second job publishes the same binaries to
  npm once `NPM_PUBLISH` is turned on (see "Releasing" in `CONTRIBUTING.md`)
- The root READMEs describe installing step by step: both ways, choosing skills and agents,
  what ends up on the machine, updating, pinning a version, removing, and what to do when it
  goes wrong
- With no agent named, skills are installed for every agent whose folder exists on the machine
- `gitcommit`'s helper is the first one moved into the program (see
  `skills/gitcommit/CHANGELOG.md`)
- `deepsearch` 0.1.0: a research team of agents sized by a degree, reviewed on the strongest
  model before one cited document is written (see `skills/deepsearch/CHANGELOG.md`)
- `gitcommit` 0.2.0: clean commits under your own name, written by the provider's smallest
  current model and pushed to any git server (see `skills/gitcommit/CHANGELOG.md`)
- Kiro as a fourth install target: `install.sh --kiro` (`~/.kiro/skills`); `--all` now means
  Claude Code, Codex, Antigravity and Kiro, and every skill is written for all four
- `worklog` 0.2.0 reads Antigravity sessions; `agentack` can be conducted from Kiro

### Changed
- An installed skill calls the program by the path it was installed to (`~/.skillbook/bin`),
  which `skillbook install` writes into the skill in place of `{{skillbook}}`
- Per-skill `install.hook.sh` files are gone; what they did after an install is in
  `internal/installer` (for agentack: moving 0.1's global subagents to a backup and folding the
  `agentack2` previews in). Two things were dropped: the list of session sources after
  installing `worklog` (`worklog.py --doctor` shows it) and the repair of a status line that
  still pointed at an `agentack2` preview
- CI: a `go` job tests the program on Linux, macOS and Windows, cross-builds every release
  target, runs an install smoke test and installs the npm packages built from them; it replaces
  the bash installer job
- CI: Python 3.8 runs on an image that still carries it, actions are on current versions, and
  the macOS job passes again (a `worklog` path bug, see `skills/worklog/CHANGELOG.md`)
- `agentack` updated to 2.1.0 (see `skills/agentack/CHANGELOG.md`)
- CI: the installer smoke test also runs on macOS, under the system `/bin/bash` 3.2

### Fixed
- `install.sh --everything` failed on macOS with `mapfile: command not found`: the system bash
  there is 3.2, which has no `mapfile`. The installer now runs on bash 3.2 and later
- A skill written as an option (`--worklog`) now gets a hint to drop the dashes instead of
  only `unknown option`

## 2026-11-11

### Added
- skillbook: one repository for all skills
- `agentack` 2.0.0, moved from github.com/osrbck/agentack
- `worklog` 0.1.0, moved from github.com/osrbck/worklog
- One installer for every skill (`install.sh <skill>... [--codex|--agy|--all|--uninstall]`), with
  optional per-skill `install.hook.sh`
- `template/` for new skills, `scripts/validate.py` and a GitHub Actions workflow that validates
  every skill and runs its tests
