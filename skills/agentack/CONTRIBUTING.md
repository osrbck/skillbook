# Contributing to Agentack

Thanks for helping. The most useful contributions right now:

1. **Verified command lines.** Run `/agentack doctor` (it pings each provider) and open an issue
   or PR with what worked and what did not: CLI version, the model ids your account accepts, the
   exact wording of a usage-limit error.
2. **New providers** (see below).
3. **Sizing rules** backed by real use: a task that got too much or too little crew, and why.
4. **Conductor hosts:** a `/agentack` run in a host or surface you use (app, IDE, CLI): what the
   host reported as its model, what broke.

## Adding a provider

The helper is Go, in `internal/agentack/`, built into the skillbook program
(`skillbook agentack …`). Add a `provider` to the list in `providers.go` (what it is: name,
label, vendor, the executable names in `bins`, a model per tier in `tiers`, ratings) and what
differs about its CLI in `adapters.go`:

```go
// the command line of one headless run and, when the prompt goes in on stdin, its text;
// mode is "read" or "write"
command func(binary string, spec *Obj, mode, prompt, cwd, outFile string) ([]string, *string)

// the final message of a run, and whether the provider itself reported an error
final func(stdout, outFile string) (string, bool)
```

Optional: `listModels` + `match` to resolve model slugs from the CLI's own listing,
`limitProbe` to measure usage, `auth` for a sign-in hint.

Rules:

- **Headless and non-interactive.** A run must never wait for input.
- **Read-only when asked.** Use the CLI's own switch if it has one and say so in the provider;
  every read-only run is checked with `git status` either way.
- **`vendor` is the model family** used for the reviewer-independence rule.
- **No "auto" in gate roles.** If the only model is a router, leave S3/S4 empty.
- Add the provider to `internal/agentack/fake_test.go` and cover: a normal run, a usage-limit error, read-only mode.

## Guidelines

- **Correctness first, then effort, then tokens.** Changes that let builders start before the
  contract gate, or weaken the review gate, need a strong reason.
- **Keep the skill generic.** Project-specific rules belong in the project guide.
- **Prefer measurable rules** ("more than 5 files") over vague ones ("complex tasks").
- The helper stays standard-library-only and makes no network calls. Windows counts: build paths
  with `filepath` and keep what differs per system in the `*_unix.go` and `*_windows.go` files.
- Note the change in the root `CHANGELOG.md` under "Unreleased", the line starting with `agentack`.

```bash
go test ./internal/agentack/      # from the skillbook root
```
