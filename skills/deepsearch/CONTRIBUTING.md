# Contributing

The split is deliberate. `SKILL.md` tells the orchestrator what only it can do: frame the
question, cut the angles, cast the personas, reflect, write the final document;
`references/method.md` holds how. `roles/` holds what each agent is told. Everything mechanical (who runs on which model, which stage comes next, who was
sent back, what an agent is allowed to touch) is Go code in `internal/deepsearch/`, built into the
skillbook program (`skillbook deepsearch …`), and has a test.

## Changing the helper

- Go, standard library only, JSON on stdout. Windows counts: build paths with `filepath`, keep
  what differs per system in `proc_unix.go` and `proc_windows.go`. Expected failures are a `Stop` with a short
  `error` code and a `text` a person can act on.
- **Agents get web tools and nothing else.** A new provider command must not give a shell or
  write access, and must never pass a flag that skips permission checks. The test
  `TestAgentsGetWebToolsAndNothingElse` guards this; extend it for a new provider.
- A new CLI flag needs a fallback for CLIs that do not know it yet (the list `commands` returns
  is tried in order) and a test with `DEEPSEARCH_TEST_OLD`.
- The link check opens addresses that came out of a model: it must keep refusing private, loopback
  and link-local hosts (`isPublic`), also after a redirect. Tests run with `DEEPSEARCH_OFFLINE=1`.
- The project file is not trusted with the machine: a new key goes into `projectKeys` only if a
  stranger's repository could set it without harm.
- Model names are defaults and keywords, not truth: the CLI's own listing decides, and `setup
  --model` overrides both. When a provider renames its models, change `providers` in `config.go`.

## Changing what agents are told

`roles/*.md` are prompts. Keep them short, say why a rule exists, and do not add a rule the
helper could enforce. The reviewer's `VERDICT` lines are parsed by the helper: change their form
in `roles/reviewer.md` and in `verdictLine` together. The binary carries a copy of the roles
for a machine where the skill folder is missing; the installed files win.

## Tests

`internal/deepsearch/deepsearch_test.go` drives whole runs against the test binary itself, which
stands in for the four CLIs (`fake_test.go`).

```bash
go test ./internal/deepsearch/      # from the skillbook root
```

## Pull requests

Say which agent, which CLI versions and which degree you tested with. Update
the root `CHANGELOG.md` under "Unreleased", the line starting with `deepsearch`.
