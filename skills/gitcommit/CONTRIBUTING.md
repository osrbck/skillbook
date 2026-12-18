# Contributing

The split is deliberate. `SKILL.md` is a few lines for the agent the user is working with: run
one command, print its report. How to group changes and word a subject is written once, in the
prompt the helper builds for the provider's small model (`buildPrompt`). Anything that must hold
every time (whose name is on a commit, what a message may contain, what is never pushed, what a
model is never shown) is code in `internal/gitcommit` and has a test.

The order of priorities is **task, context, tokens**: the commits must be right, the small model
must see enough of the diff to name them truthfully, and only then do we save tokens. Do not cut
context to save tokens, and do not add words to `SKILL.md` that the helper could enforce.

## Where things are

The helper is Go and is part of the one skillbook program (`skillbook gitcommit …`), so the
skill needs no interpreter on the user's machine. `SKILL.md` calls the program as
`"skillbook"`, so a copy of the skill works wherever the program is on PATH; `skillbook install`
writes the path it was installed to in its place.

| File in `internal/gitcommit` | Holds |
|---|---|
| `git.go` | running git, the repository, the remote |
| `changes.go` | what changed, and what must stay out (secrets, credentials, junk, large files) |
| `style.go` | the repository's convention, and the rules a message must meet |
| `commands.go` | `inspect`, `init`, `commit`, `check`, `push`, and the help for a refused sign-in |
| `model.go` | the provider CLIs: listing models, picking the small one, asking it |
| `plan.go` | the prompt, reading a plan, `consolidate` |
| `run.go` | `run` and `apply`, the report, the command line |

## Changing the helper

- Standard library only, no cgo: the program must build for Linux, macOS and Windows on x86-64
  and arm64 from one machine. JSON on stdout. An expected failure is a `Stop` with a short
  `error` code and a `text` a person can act on.
- Windows is a target, not an afterthought: build paths with `filepath`, compare the paths git
  prints with `/`, keep command lines short (see `stage`), and do not assume a Unix tool is on
  `PATH` (the silent password program is the helper itself, see `promptGuard`).
- Count characters, not bytes: a subject is Turkish as often as English. Use `runeLen`, `cut`
  and `tail`, never `len` or a slice, on text a person wrote.
- It must stay safe to call: no force, no `--no-verify`, no history rewriting, no change to git
  configuration or remotes, no network request except `git push`.
- A new rule for messages goes in `messageProblems`, so that `commit` and `check` agree.
- How work is grouped is said once in `buildPrompt` and enforced in `consolidate`. A small model
  follows the first most of the time, not always; what must hold every time belongs in the
  second. `consolidate` must never merge two things a reviewer would want apart: when in doubt
  it leaves them, and every new case gets a line in `TestWhatCountsAsTheSameWork`.
- A new kind of flag needs a low false-positive rate. A file left out by mistake is reported and
  can be included; a secret that got pushed cannot be taken back. Name and size rules apply only
  to files git does not track yet.
- Never print a secret: flags carry the kind and the line, not the value.

## Tests

`internal/gitcommit/gitcommit_test.go` drives the helper as its own process against throwaway
repositories and bare remotes; `fake_test.go` stands in for the four provider CLIs (the test
binary is copied under their names). A new provider flag needs a fallback for CLIs that do not
know it yet (see `askModel`) and a test with `FAKE_OLD`. Build token-shaped fixtures at run time
(`"ghp_" + strings.Repeat("a", 36)`), never as a literal, so that no scanner trips over the test
file.

```bash
go test ./internal/gitcommit        # from the skillbook root
go run ./cmd/skillbook gitcommit run --in claude --dry-run   # try it on a repository of yours
```

CI runs the tests on Linux, macOS and Windows.

## Pull requests

Say which agent and which git version you tested with. Update
the root `CHANGELOG.md` under "Unreleased", the line starting with `gitcommit`. And yes: commit
it with `/gitcommit`.
