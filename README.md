# skillbook

<p align="center">
  <img src="docs/skillbook.png" alt="skillbook: open-source skills for AI coding agents (agentack, gitcommit, deepsearch, worklog) for Claude Code, Codex, Antigravity and Kiro" width="100%">
</p>

A collection of open-source skills for AI coding agents. Each skill is a folder with a `SKILL.md`
(the open [Agent Skills](https://agentskills.io) format), so the same skill works in
**Claude Code**, **Codex**, **Antigravity** and **Kiro**. Every skill here is written for all four and
runs wherever the agent does: desktop app, IDE or CLI.

> 🇹🇷 Türkçe: [README.tr.md](README.tr.md)

## Skills

| Skill | What it does | Command |
|---|---|---|
| [**agentack**](skills/agentack/) | Conductor for full stack work in any language and architecture: reads the project once, sizes each task and routes it to the smallest crew of specialist agents across Claude, Codex, Antigravity, Cursor, Kiro and OpenCode, with contract and review gates. | `/agentack` |
| [**gitcommit**](skills/gitcommit/) | Turns the changes in your working tree into a few clean commits and pushes them, in one command: grouped by purpose, short messages in the repository's own convention and language, your name only (no co-author or AI attribution), secrets and junk left out. The messages are written by your provider's smallest current model, so it costs very few tokens. Works with any git server. | `/gitcommit` |
| [**deepsearch**](skills/deepsearch/) | Researches a topic with a team of agents: your session frames the question and gives each researcher a persona and an angle, they work in parallel on the web through the CLIs you have, a reviewer on the strongest model checks their sources and sends back what does not hold, and what survives becomes one cited document. A degree (`low`, `medium`, `hard`) sets the size and strength of the team. | `/deepsearch` |
| [**worklog**](skills/worklog/) | Scans your local AI coding sessions (Claude Code, Codex, Antigravity, Kiro, OpenCode) for a time range and writes a report of the work done, grouped by project, with time estimates, commits and issue keys. | `/worklog` |

Each skill's folder has its own README and contributing notes. All four carry one version, the
version of skillbook; [CHANGELOG.md](CHANGELOG.md) lists what changed in each.
How well they work is measured in [eval/](eval/README.md): small, with its limits stated.

## Install

skillbook is one small program with the skills inside it. Installing means getting that
program and running `skillbook install`, which copies the skills into your agents' folders.
There are two ways to get it; both install the same program and give the same result, so pick
the one that suits your machine:

| | [npm](#option-1-npm) | [One line, no Node](#option-2-one-line-no-nodejs) |
|---|---|---|
| Command | `npx @osrbck/skillbook install` | `curl … \| sh` (macOS, Linux) · `irm … \| iex` (Windows) |
| Needs | Node.js 16 or newer | nothing: `curl` or `wget`, or PowerShell, are part of the system |
| Same command on every system | yes | one for macOS and Linux, one for Windows |
| Downloads from | the npm registry | GitHub releases, checked against `SHA256SUMS` |

There is nothing to clone or build, and neither installing nor any skill needs Python, Node or
another runtime on the machine: every skill's helper is part of the program.

### Before you start

- **An agent:** Claude Code, Codex, Antigravity or Kiro, started at least once so that its
  folder exists (that is how skillbook finds it).
- **git**, for the `gitcommit` skill; `worklog` and `agentack` use it too when it is there.
- A build exists for **Linux, macOS and Windows**, each on **x86-64 and arm64** (Apple silicon,
  Windows on Arm, Raspberry Pi and other 64-bit Arm Linux included).

### Option 1: npm

1. Open a terminal (on Windows: PowerShell or Command Prompt).
2. Run:

   ```bash
   npx @osrbck/skillbook install
   ```

   The first time, npm asks whether it may download the package; answer `y`.
3. Read what it printed: one `installed:` line per skill and agent.
4. Restart your agent and type `/gitcommit` (or any other skill's command).

To have `skillbook` as a command of its own, install it globally instead:

```bash
npm install -g @osrbck/skillbook
skillbook install
```

The npm package is a small launcher. The program itself comes from an optional dependency for
your system, so no install script runs and nothing is downloaded outside the npm registry.

### Option 2: one line, no Node.js

**macOS and Linux** (also Git Bash and WSL on Windows):

1. Open a terminal.
2. Run:

   ```bash
   curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | sh
   ```

3. Restart your agent and type `/gitcommit`.

**Windows:**

1. Open PowerShell (Start → type "PowerShell"). It does not need to run as administrator.
2. Run:

   ```powershell
   irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex
   ```

3. Restart your agent and type `/gitcommit`.

The script works out your system and processor, downloads the matching build from the
[latest release](https://github.com/osrbck/skillbook/releases/latest), checks it against the
release's `SHA256SUMS`, and runs `skillbook install`. It is short; read
[install.sh](install.sh) or [install.ps1](install.ps1) before you run it if you like.

### Choosing skills and agents

Without arguments, every skill is installed for every agent found on the machine. Name skills
to install only those, and add agent flags to say where:

| To install | npm | macOS, Linux | Windows PowerShell |
|---|---|---|---|
| everything, detected agents | `npx @osrbck/skillbook install` | `curl -fsSL <url>/install.sh \| sh` | `irm <url>/install.ps1 \| iex` |
| some skills | `npx @osrbck/skillbook install gitcommit worklog` | `curl -fsSL <url>/install.sh \| sh -s -- gitcommit worklog` | `& ([scriptblock]::Create((irm <url>/install.ps1))) gitcommit worklog` |
| for all four agents | `npx @osrbck/skillbook install --all` | `curl -fsSL <url>/install.sh \| sh -s -- --all` | `& ([scriptblock]::Create((irm <url>/install.ps1))) --all` |
| one skill, one agent | `npx @osrbck/skillbook install gitcommit --codex` | `curl -fsSL <url>/install.sh \| sh -s -- gitcommit --codex` | `& ([scriptblock]::Create((irm <url>/install.ps1))) gitcommit --codex` |

`<url>` is `https://raw.githubusercontent.com/osrbck/skillbook/main`.

| Flag | Installs to |
|---|---|
| *(none)* | every agent whose folder exists on this machine (Claude Code when none does) |
| `--claude` | `~/.claude/skills/<skill>` (respects `CLAUDE_CONFIG_DIR`) |
| `--codex` | `~/.codex/skills/<skill>` (respects `CODEX_HOME`) |
| `--agy` | `~/.gemini/config/skills/<skill>` (Antigravity app, IDE and CLI) |
| `--kiro` | `~/.kiro/skills/<skill>` (Kiro IDE and CLI; respects `KIRO_HOME`) |
| `--all` | all four |

On Windows `~` is your user folder, `C:\Users\<you>`.

### What is on your machine afterwards

| Path | What it is |
|---|---|
| `~/.skillbook/bin/skillbook` (`skillbook.exe` on Windows) | the program: the installer, and the helper the skills call |
| `<agent folder>/skills/<skill>/` | each skill: its `SKILL.md` and the files it reads |

Nothing else is touched: no `PATH` change, no service, no administrator rights. The skills call
the program by its full path, so they keep working when npm's cache is cleaned or the download
is deleted. `SKILLBOOK_HOME` moves `~/.skillbook` somewhere else. Only the skill itself is
copied; READMEs and changelogs stay in the repository.

Whichever way you installed, the program can be used directly from then on:

```bash
~/.skillbook/bin/skillbook list                      # the skills in this version
~/.skillbook/bin/skillbook install worklog --codex   # install more, without a download
~/.skillbook/bin/skillbook version
```

In PowerShell: `& "$HOME\.skillbook\bin\skillbook.exe" list`.

### Update

Run the install again; it replaces the program and the skills with the latest version.

| Installed with | Update with |
|---|---|
| npm | `npx @osrbck/skillbook@latest install` (global: `npm install -g @osrbck/skillbook@latest`, then `skillbook install`) |
| one line | the same `curl` or `irm` line |

To install a particular version instead of the latest:

```bash
npx @osrbck/skillbook@0.3.0 install
curl -fsSL https://raw.githubusercontent.com/osrbck/skillbook/main/install.sh | SKILLBOOK_VERSION=v0.3.0 sh
```

```powershell
$env:SKILLBOOK_VERSION = 'v0.3.0'; irm https://raw.githubusercontent.com/osrbck/skillbook/main/install.ps1 | iex
```

### Remove

```bash
~/.skillbook/bin/skillbook uninstall            # every skill, from all four agents
~/.skillbook/bin/skillbook uninstall worklog    # one skill
```

With npm, `npx @osrbck/skillbook uninstall` does the same. To remove the program too, delete
the `~/.skillbook` folder (and run `npm uninstall -g @osrbck/skillbook` if you installed it
globally).

### Other ways

- **Download it yourself.** Take the file for your system from the
  [releases page](https://github.com/osrbck/skillbook/releases) (`skillbook-<os>-<arch>`, with
  `.exe` on Windows), make it executable on macOS and Linux (`chmod +x skillbook-darwin-arm64`)
  and run it with `install`. A file downloaded with a browser is not signed, so Windows
  SmartScreen and macOS Gatekeeper may ask before they run it.
- **With another skill installer, or by hand.** Each folder in [`skills/`](skills/) is a standard
  Agent Skill, so a tool that copies skills from GitHub can install it. Such a tool does not bring
  the program: install that once with `npm install -g @osrbck/skillbook`. The skill tells you when
  the program is missing.
- **With Go** (1.26 or newer): `go install github.com/osrbck/skillbook/cmd/skillbook@latest`, then
  `skillbook install`.

### Verify a download

The install scripts check the download against the release's `SHA256SUMS`. From v0.5.0 on, every
file also carries a signed attestation of where it was built. To check it with the
[GitHub CLI](https://cli.github.com):

```bash
gh attestation verify skillbook-linux-amd64 --repo osrbck/skillbook
```

### If something goes wrong

| What you see | What to do |
|---|---|
| The agent does not know `/gitcommit` | Restart the agent. If it still does not, the skill went to another agent's folder: run the install again with that agent's flag, for example `--claude`. |
| Nothing was installed for an agent you use | Its folder did not exist yet. Start the agent once, or name it: `--codex`, `--agy`, `--kiro`, `--all`. |
| npm: `the build for … is not installed` | npm could not download the program when it installed the launcher, or was told to skip optional dependencies (`--omit=optional`, or `optional=false` in `.npmrc`). Install from scratch: `npm uninstall -g @osrbck/skillbook && npm install -g @osrbck/skillbook`. Or use option 2. |
| The download fails behind a company proxy | Option 1 downloads from the npm registry and option 2 from GitHub; use the one your network allows. |
| Windows Defender (or another antivirus) removed `skillbook.exe`, for example as `Trojan:Win32/Bearfoos.A!ml`, and a skill says the program is missing | A false alarm: the program is not signed yet, and names ending in `!ml` are guesses by a machine-learning model, not matches with known malware. [Check the file](#verify-a-download) if you want to be sure. Then open Windows Security → Virus & threat protection → Protection history, choose the entry, Actions → Allow, and run the install again. Please [report it](https://github.com/osrbck/skillbook/issues) with the name Defender gave. |
| `the download does not match its checksum` | The download was cut short or changed on the way. Run the command again; if it repeats, [open an issue](https://github.com/osrbck/skillbook/issues). |
| `no build for …` | Your system is not one of the six builds. With Go installed, use `go install` (above). |

## Repository layout

```
skillbook/
├── install.sh, install.ps1     # download the program for this system and run `skillbook install`
├── npm/                        # the npm package: a launcher for the same program
├── cmd/skillbook/              # the one program: the installer and the skills' helpers
├── internal/<skill>/           # a skill's helper (Go), with its tests
├── internal/provider/          # the providers' CLIs: find one, list its models, ask its small model
├── internal/installer/         # `skillbook install` and `uninstall`
├── embed.go                    # builds skills/ into the program
├── skills/
│   └── <skill>/
│       ├── SKILL.md            # required: name + description frontmatter, then instructions
│       ├── references/ …       # optional: files the skill reads (references, roles, templates)
│       └── README.md           # repo-only: docs shown on GitHub
├── docs/<skill>/               # images and other docs assets
├── eval/                       # a small evaluation of the skills, with its results
├── template/                   # starting point for a new skill
└── scripts/
    ├── validate.py             # checks every skill's structure (runs in CI)
    └── npm-build.mjs           # makes the npm packages from the release binaries
```

## Development

```bash
go test ./...                                             # the program: the installer and every helper
go run ./cmd/skillbook install gitcommit --claude         # install from your working copy
python3 scripts/validate.py                               # structure and frontmatter of every skill
```

A release is built by the `release` workflow: push a tag (`v1.2.3`), or start it from the
Actions page with a version. It publishes the six binaries and their checksums as a GitHub
release, which is what the install scripts download, and the same binaries as npm packages.
[CONTRIBUTING.md](CONTRIBUTING.md#releasing) has the details and the one-time npm setup.

Want to add a skill? See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE). skillbook is a community project and is not affiliated with Anthropic, OpenAI,
Google, Cursor or AWS.
