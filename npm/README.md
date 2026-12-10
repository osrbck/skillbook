# skillbook

Open-source skills for AI coding agents, in the open [Agent Skills](https://agentskills.io)
format. One command installs them for **Claude Code**, **Codex**, **Antigravity** and **Kiro**.

| Skill | What it does | Command |
|---|---|---|
| **agentack** | Conductor for full stack work: sizes each task and routes it to the smallest crew of specialist agents, with contract and review gates. | `/agentack` |
| **gitcommit** | Turns the changes in your working tree into a few clean commits and pushes them, under your name only. | `/gitcommit` |
| **deepsearch** | Researches a topic with a team of agents and writes one cited document. | `/deepsearch` |
| **worklog** | Reports the work done in your local AI coding sessions for a time range. | `/worklog` |

## Install

```bash
npx @osrbck/skillbook install
```

This installs every skill for the agents found on your machine. Restart the agent afterwards.

```bash
npx @osrbck/skillbook install gitcommit worklog   # only these skills
npx @osrbck/skillbook install --all               # Claude Code, Codex, Antigravity and Kiro
npx @osrbck/skillbook install gitcommit --codex   # one skill, one agent
npx @osrbck/skillbook list                        # the skills in this version
npx @osrbck/skillbook uninstall                   # remove them again
```

Agents: `--claude`, `--codex`, `--agy`, `--kiro`, `--all`. Without one, skillbook installs to
every agent whose folder exists (Claude Code when none does).

To keep the command around, install it globally: `npm install -g @osrbck/skillbook`, then
`skillbook install`.

Update with `npx @osrbck/skillbook@latest install`.

## What this package is

The program is a single native binary with the skills built in. This package is a small
launcher; the binary comes from an optional dependency for your system (Linux, macOS and
Windows, x86-64 and arm64), so nothing is downloaded by an install script. `install` keeps a
copy in `~/.skillbook/bin`, which is what the installed skills call, so they keep working
after npm's cache is cleaned.

No Node on the machine? The same program installs with one line of `curl` or PowerShell:
see the [repository](https://github.com/osrbck/skillbook#install), which also has the full
documentation of every skill.

## License

[MIT](https://github.com/osrbck/skillbook/blob/main/LICENSE). skillbook is a community project
and is not affiliated with Anthropic, OpenAI, Google, Cursor or AWS.
