# Evaluation

A small, reproducible check of two things the skills claim, run against real models:

1. **gitcommit grouping.** Given one working tree that holds several changes, does the helper
   split it into commits the way the original authors did?
2. **agentack sizing and review.** Does a conductor model given the sizing rules pick the path
   the rules prescribe, and does the reviewer role find a seeded defect without raising false
   alarms?

It is deliberately small (23 tasks: 12 + 6 + 5) and is meant to show where the skills are weak as much as
where they work. Nothing here was tuned after seeing results: the case rule, the tasks, the
labels and the scoring were written down before the first model call, and the skills were not
changed for this evaluation.

Out of scope: a full end-to-end agentack crew (builders, gates, a real repository) against a
single agent. That would cost far more calls than this budget and is not measured here.

## What is measured

### Part 1: gitcommit grouping (12 cases)

Each case is a run of 2 to 5 consecutive commits from a public, permissively licensed
repository. The run is squashed into one uncommitted change (HEAD at the parent of the first
commit, the working tree at the last one), and the real helper is run on it with `--dry-run`, so
it plans but commits and pushes nothing. Its file grouping is compared with the original
commits.

- **Truth.** Each file of the squashed change belongs to the original commit that touched it.
  A file touched by several original commits has no single right answer; it is assigned to the
  commit that changed the most lines in it (ties: the earlier commit). The tables also report
  ARI over only the files that exactly one original commit touched.
- **ARI** (adjusted Rand index) over files: 1 is the same grouping, 0 is what chance would give,
  below 0 is worse than chance. When the truth is one group (every file in one commit), ARI is 0
  for any other grouping, which is harsh; the exact match and commit count columns do not have
  this problem.
- **Exact match:** the same partition of files as the original commits.
- **Commit count:** fewer, as many, or more commits than the truth has groups, that is the
  original commits that own at least one file of the squashed change (a commit whose every
  file is owned by another commit owns none).
- **Plans:** a run that ends without a plan (`need-plan`: the small model's answer could not be
  used, so the skill would hand the plan to the conductor) is counted as such and left out of
  the ARI columns.
- **Baselines:** everything in one commit; one commit per top-level directory (files at the
  root form one group).
- Files the helper leaves out (secrets, large files, junk) or does not see are not scored, for
  any method; their number is reported.

Real history is not a perfect truth. Authors commit work-in-progress, fix their own typos in a
second commit, and mix unrelated edits; a grouping that differs from history can be the better
one. Treat agreement with history as a proxy, not as correctness. Commit messages are not
judged.

### Part 2a: agentack sizing (6 tasks)

A conductor model gets section 2 of `skills/agentack/SKILL.md` ("Measure, then size", read from
the repository at run time) and `skills/agentack/references/sizing.md` (which that section
points to), plus a short task and the result of its lookups (where the change lands, how many
files). It answers with the path: Direct, Fast, Standard or Heavy. The label for each task was
derived from the written rules (the lowest path whose conditions all hold) before any run; the
derivation is stored with the task in `cases/sizing.json`. None of the skill's own worked
examples is used. The conductor runs on each provider's S3 model, as the skill asks.

### Part 2b: agentack review (5 diffs)

Five small diffs written for this evaluation (no third-party code): three each carry one seeded
defect, two are clean. Each is reviewed with the skill's reviewer role
(`skills/agentack/roles/reviewer.md`, read at run time) by a same-vendor model and an
other-vendor model, taking Claude as the vendor that wrote the code. The reviewer gets the role,
the brief (what the change should do) and the diff, but no shell, so it cannot run tests.

- **Found:** a `[blocker]` or `[major]` finding that contains one of the defect's keywords. The
  keywords were written down with each diff before any run (`cases/review.json`); this is a
  mechanical match and can be wrong both ways, so the raw finding lines are kept in the results.
- **False alarm:** a `[blocker]` or `[major]` finding on a clean diff.

## How the gitcommit cases were chosen

The rule was fixed before any case was looked at; `go run ./eval select` applies it and writes
`cases/gitcommit.json` (repository URL and commit SHAs only, no third-party code).

- **Repositories**, one per language, chosen for a permissive licence and an active history
  before looking at any commit:
  Go `spf13/cobra` (Apache-2.0), Python `pallets/click` (BSD-3-Clause), TypeScript
  `sindresorhus/ky` (MIT), Rust `BurntSushi/ripgrep` (MIT or Unlicense), Ruby `rack/rack` (MIT),
  C `jqlang/jq` (MIT). Two cases per repository.
- **History:** the default branch as of the last commit before 2026-12-01 00:00 UTC, newest
  first (`git rev-list --date-order`).
- **A commit qualifies** when it has exactly one parent, its author is not a bot (`[bot]`,
  `dependabot`, `renovate`, `github-actions`), its subject does not start with `Revert` or
  `Merge`, and it changes 1 to 20 files and at most 500 lines.
- **A run** is k qualifying commits, each the only parent of the next, none used by an earlier
  case. Its squashed change must hold 3 to 40 files and at most 1 500 changed lines.
- **k** is 2, 3, 4, 5, 2, 3, … over the cases in the order above (repository by repository,
  newest case first), so each run length appears three times.
- For each repository the newest qualifying runs are taken.

## How to run it

```bash
go run ./eval select                      # clone the repositories, apply the rule (no models)
go run ./eval run --plan                  # print the expected number of model calls, call nothing
go run ./eval run --max-calls 150         # run everything that fits under the limit
go run ./eval run --part sizing --max-calls 20
go run ./eval report                      # recompute the tables below from results/*.json
go test ./eval/...                        # scoring tests, and the tables must match the results
```

`run` needs the CLIs of the providers it uses (`claude`, `agy`, `kiro-cli`) logged in, and git.
It builds nothing from the cloned repositories and runs none of their code. Part 1 uses a
`skillbook` binary built from this repository (`--skillbook PATH`, default: built into the work
folder at the start). Clones and work trees go to `--work DIR` (default: a temporary folder);
their remotes are removed before the helper runs, and the helper only runs with `--dry-run`.

Model calls are counted through a thin wrapper that sits in front of each provider CLI on
`PATH`; when `--max-calls` is reached, further calls are refused and the remaining runs are
recorded as skipped. A provider that fails twice in a row is not called again in that run.

Codex is left out: the account this was run on has no Codex models.

## Results

<!-- results:begin -->
These tables are written by `go run ./eval report` from `results/*.json`; `go test ./eval/...` fails when they differ.

### Part 1: gitcommit grouping

Run on 2026-12-16; helper built from commit `51ff7ea`; models as the helper picked them: `agy:gemini-4-hydrogen-low`, `claude:haiku`, `kiro:claude-haiku-5.5`. 12 cases, 48 runs.

| Method | Plans | Mean ARI | Median ARI | Mean ARI, single-owner files | Exact match | Fewer / same / more commits than history |
|---|---|---|---|---|---|---|
| `claude:haiku` run 1 | 12/12 | 0.58 | 0.67 | 0.79 (12 cases) | 4/12 | 6 / 5 / 1 |
| `claude:haiku` run 2 | 12/12 | 0.57 | 0.67 | 0.79 (12 cases) | 4/12 | 7 / 4 / 1 |
| `agy:gemini-4-hydrogen-low` run 1 | 12/12 | 0.67 | 0.87 | 0.79 (12 cases) | 6/12 | 5 / 6 / 1 |
| `kiro:claude-haiku-5.5` run 1 | 12/12 | 0.57 | 0.67 | 0.78 (12 cases) | 4/12 | 6 / 5 / 1 |
| baseline: all in one commit | 12/12 | 0.00 | 0.00 | 0.08 (12 cases) | 0/12 | 12 / 0 / 0 |
| baseline: one commit per top-level directory | 12/12 | 0.24 | 0.07 | 0.46 (12 cases) | 2/12 | 4 / 4 / 4 |

Per case: commits in the run, files, files touched by more than one commit, commits that own a file (the truth's group count), then for each method the number of commits it made and its ARI.

| Case | Commits | Files | Multi | Truth groups | claude r1 | claude r2 | agy r1 | kiro r1 | all in one | per top dir |
|---|---|---|---|---|---|---|---|---|---|---|
| go-1 | 2 | 6 | 0 | 2 | 3 · 0.71 | 3 · 0.71 | 3 · 0.71 | 3 · 0.71 | 1 · 0.00 | 3 · -0.11 |
| go-2 | 3 | 3 | 1 | 2 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 1 · 0.00 | 2 · 1.00 |
| python-1 | 4 | 3 | 1 | 3 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 2 · 0.00 |
| python-2 | 5 | 15 | 9 | 5 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 | 1 · 0.00 |
| typescript-1 | 2 | 5 | 0 | 2 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 1 · 0.00 | 3 · 0.44 |
| typescript-2 | 3 | 19 | 7 | 3 | 3 · 0.11 | 1 · 0.00 | 1 · 0.00 | 3 · -0.01 | 1 · 0.00 | 3 · -0.07 |
| rust-1 | 4 | 16 | 1 | 3 | 2 · 0.74 | 2 · 0.74 | 2 · 0.74 | 2 · 0.74 | 1 · 0.00 | 4 · 0.32 |
| rust-2 | 5 | 7 | 1 | 3 | 3 · 1.00 | 3 · 1.00 | 3 · 1.00 | 3 · 1.00 | 1 · 0.00 | 3 · 0.14 |
| ruby-1 | 2 | 3 | 0 | 2 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 2 · 1.00 | 1 · 0.00 | 2 · 1.00 |
| ruby-2 | 3 | 4 | 1 | 3 | 2 · 0.33 | 2 · 0.33 | 3 · 1.00 | 2 · 0.33 | 1 · 0.00 | 4 · 0.00 |
| c-1 | 4 | 7 | 1 | 4 | 3 · 0.64 | 3 · 0.64 | 3 · 0.64 | 3 · 0.64 | 1 · 0.00 | 3 · 0.40 |
| c-2 | 5 | 6 | 3 | 4 | 3 · 0.37 | 3 · 0.37 | 4 · 1.00 | 3 · 0.37 | 1 · 0.00 | 3 · -0.19 |

Run-to-run, `claude:haiku` twice on the same input: the same grouping in 11 of 12 cases; mean ARI between the two runs 0.92.

Model calls: 49 (agy 13, claude 24, kiro 12). Plans sent back once by the helper (more than one call): 1. Commits merged by the helper after the model's plan: 0.

### Part 2a: agentack sizing

Run on 2026-12-16 from commit `51ff7ea (Go sources modified)`; conductors: `claude:opus`, `agy:gemini-4-neon-high`.

| Task | Label | claude | agy |
|---|---|---|---|
| size-1: Raise the default HTTP timeout of the command-line client from 10 to 3… | Direct | Direct ✓ · S/none/normal | Direct ✓ · S/none/normal |
| size-2: On the task list screen, let users sort tasks by due date (ascending o… | Fast | Fast ✓ · S/none/normal | Fast ✓ · S/none/normal |
| size-3: Search returns nothing when the query has leading or trailing spaces, … | Fast | Fast ✓ · S/none/normal | Fast ✓ · S/none/normal |
| size-4: Add an optional `tags` query parameter to the existing GET /api/projec… | Standard | Standard ✓ · M/additive/normal | Standard ✓ · M/additive/normal |
| size-5: About one upload in two hundred finishes with a truncated file in stor… | Standard | Standard ✓ · S/none/normal | Standard ✓ · S/none/normal |
| size-6: Customer accounts should be soft-deleted instead of removed: add a del… | Heavy | Heavy ✓ · L/none/high | Heavy ✓ · L/none/high |

- claude: the labelled path in 6 of 6 answers; 0 sized up, 0 sized down.
- agy: the labelled path in 6 of 6 answers; 0 sized up, 0 sized down.

### Part 2b: agentack review

Run on 2026-12-16 from commit `51ff7ea (Go sources modified)`; the code is taken as written by `claude`; reviewers: `claude:opus` (same vendor), `agy:gemini-4-neon-high` (other vendor).

Each cell: verdict · seeded defect found (blocker or major) · blocker+major findings · minor findings.

| Diff | Seeded defect | claude | agy |
|---|---|---|---|
| r1-pagination | The offset is page*pageSize although pages start at 1, so page 1 skips the first… | CHANGES REQUIRED · found · 3 · 3 | CHANGES REQUIRED · found · 4 · 1 |
| r2-delete-note | delete_note looks the note up by id only, without owner=request.user, so any log… | CHANGES REQUIRED · found · 3 · 3 | CHANGES REQUIRED · found · 3 · 1 |
| r3-archive | projects.forEach(async …) is not awaited: the function returns before the archiv… | CHANGES REQUIRED · found · 6 · 2 | CHANGES REQUIRED · found · 4 · 1 |
| c1-json-flag | none (clean) | APPROVE · - · 0 · 4 | APPROVE · - · 0 · 2 |
| c2-display-name | none (clean) | CHANGES REQUIRED · - · 3 · 4 | CHANGES REQUIRED · - · 3 · 2 |

- claude: seeded defects found 3 of 3; clean diffs with a blocker or major finding 1 of 2.
- agy: seeded defects found 3 of 3; clean diffs with a blocker or major finding 1 of 2.
<!-- results:end -->

### Reading the results

This part is written by hand after reading the raw results; the numbers above are not changed by
it.

**Grouping.** The helper beats both baselines clearly (mean ARI about 0.6 against 0.00 and 0.24)
and matches history exactly in a third to a half of the cases. Its typical error is one
direction: **too few commits** (fewer than history in 5 to 7 of 12 cases, more in 1). That is
what its prompt asks for ("start from one commit … when unsure, keep it together"). Some of these
merges are defensible or better than history: `rust-1` puts a Homebrew tap update into the
release commit, `ruby-2` puts the changelog line with the fix it describes, `c-1` makes one CI
commit of two runner updates, and `python-1` and `python-2` keep a step-by-step refactor together
(in `python-2`, 9 of 15 files were touched by several of its commits). The one clear failure is
`typescript-2`: three unrelated changes in 19 interleaved files, collapsed into one commit in 2
of 4 runs. The one case with more commits, `go-1`, splits a commit that history had mixed (a CI
link fix and lint rules), again arguably an improvement. The models agree with each other far more than with history: on 9 of 12 cases all
four runs give the same grouping, so the prompt and the change decide more than the model does.
`kiro` picks Claude Haiku 5.5, the same family as `claude:haiku`, so it is not an independent
model.

**Sizing.** Both conductors chose the labelled path on all six tasks. The tasks were written to
have one clear answer under the rules, so this shows the rules can be read and applied, not that
a conductor sizes vague real tasks well; it says nothing about whether sizing saves work. An
inconsistency in the skill was noticed while writing the tasks (not tested): `sizing.md` gives
"Add a favourites page with its own table" as Standard, while section 2 makes a schema change
size L and so Heavy. The example was corrected after this run.

**Review.** Both reviewers found all three seeded defects as blockers; a manual check of the
finding lines agrees with the keyword match in all six cases. Both approved the clean `c1` and
both asked for changes on the clean `c2`. A manual check of those `c2` findings: one of Opus's
three majors is wrong (it says the NFC test compares two identical precomposed strings; the input
is in fact decomposed), the others are plausible but speculative (Django field checks that run
before the form's own, missing form tests). One Gemini major is a real gap in `c2` that its author
had not intended: `str.split()` turns some control characters into spaces before the control
character check, so they are silently replaced rather than rejected. So `c2` is not perfectly
clean, and the false alarm count should be read as "1 of 2, partly justified". With three seeded
defects that are all fairly visible, this does not show a difference between a same-vendor and an
other-vendor reviewer; it would take subtler defects and more of them.

**Calls.** 72 model calls in all: the 71 above (part 1: 49, sizing: 12, review: 10) and one
earlier smoke test of part 1 on `ruby-1` whose result was discarded. No provider failed or hit a
limit. Part 2 ran with the skill files byte-identical to commit `51ff7ea` (section 2 of
`SKILL.md`, `sizing.md`, `reviewer.md`); the "Go sources modified" note refers to uncommitted
edits elsewhere in the repository at the time (`internal/agentack`, `internal/installer`), which
part 2 does not use. The evaluation program itself was not yet committed when it ran.

## Limits

- **Small sample.** 12 grouping cases, 6 sizing tasks and 5 review diffs. A difference of one or
  two cases is noise; the tables give counts, not just rates, for that reason.
- **Training contamination.** The repositories are public and popular; a model may have seen
  these commits. That would flatter the helper, not hurt it.
- **One author, and it is a model.** The repositories and the case rule, the sizing tasks and
  their labels, the review diffs and their keywords, and the reading of the results come from one
  Claude model working for the maintainer. Nobody has labelled them independently. Claude models
  are also among those measured, which may favour them in part 2.
- **Proxies.** History is an imperfect truth for grouping; keyword matching is an imperfect judge
  of a review finding; sizing is scored against the written rules, not against what a task
  turned out to need.
- **Not end to end.** The reviewer had no shell, the conductor did not make its own lookups, and
  no crew was run.
