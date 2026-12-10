# Changelog

Changes to the repository itself (installer, layout, tooling). Each skill keeps its own changelog
in `skills/<skill>/CHANGELOG.md`.

Format: [Keep a Changelog](https://keepachangelog.com/en/1.1.0/). Since 0.3.0 the repository has
versions: a version is a release of the skillbook program, on GitHub and on npm.

## [Unreleased]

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
- The release publishes the npm launcher only after all six system packages can be downloaded.
  npm makes a new version visible after a few minutes; a launcher installed in that gap had no
  program to start (`the build for … is not installed`), and installing again did not repair it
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
