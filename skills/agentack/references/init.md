# Init

How to run `/agentack init` (SKILL.md §1b). `$A` is the helper command from SKILL.md, written
out in full.

1. `$A init`: scans the repository and saves the profile in `.agentack.json` at the project root
   (safe to commit; `.agentack/` holds runtime files and is git-ignored). It returns the
   architecture with its evidence, the units (each with its language, framework, layer, builder
   name and commands), the contracts and their check command, migrations, boundary tools, and
   `attention`: what the scan could not settle.
2. **Settle `attention` yourself**, within about five cheap lookups (a README, the CI config, a
   Makefile, a directory listing). Record what you find with
   `$A init --set architecture=<kind>`, `--set contracts.check="<cmd>"`,
   `--set units.<name>.commands.test="<cmd>"` or `--set units.<name>.layer=backend|frontend|fullstack`.
   Corrections live in `project_override` and survive later scans. What you cannot settle stays
   in the report as "not found"; it never becomes a question.
3. **Report** in the user's language, at most six lines (`$A init --md` prints the base): the
   architecture and why; the units with their builder names (`be-go`, `fe-angular`, `fs-next` …);
   contracts and how they will be gated; what you corrected; what is missing.
4. If a task was given, continue with it straight away.
