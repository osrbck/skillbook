# Contributing

Most contributions are new adapters or fixes for changed session formats. Tools change their
on-disk formats often, so small, well-tested adapters matter more than clever ones.

The helper is Go, in `internal/worklog/`, and is built into the skillbook program
(`skillbook worklog …`). Standard library only, apart from the pure Go SQLite driver that the
Antigravity and OpenCode adapters need.

## Adapter contract

Create `internal/worklog/<tool>.go` and add the adapter to `adapters` in `adapter.go`.

```go
var mytoolAdapter = adapter{name: "mytool", label: "My Tool", locate: mytoolLocate, collect: mytoolCollect}

// the data folder, "" when the tool is not on this machine
func mytoolLocate(cfg config) string

// one session per conversation with activity in [start, end)
func mytoolCollect(root string, start, end time.Time, cfg config, st *stats) []*session
```

Rules:

1. **Read-only.** Never write, lock or migrate the tool's files. Open SQLite with `openReadOnly`.
2. **Never crash.** Skip records you don't understand. Put problems in `st.errors` (`st.fail`).
   Session records are JSON of any shape: read them through `text`, `child`, `list` and
   `truthy`, which return nothing for a field that is missing or of another type.
3. **Only real user requests go in `prompts`.** Filter out injected context, tool results,
   notifications, synthetic messages and subagent instructions. Use `addPrompt` (dedupes).
4. **Only activity inside the range.** Check each record's timestamp with `inRange`.
5. **Be cheap.** Skip files by modification time or session metadata before parsing; read large
   files line by line (`eachRecord`).
6. **Subagents / workflows** set `parent` (and `agent`) so they fold into the root session.
7. Pass all user text through `cleanPrompt`; it strips tags and masks secrets.
8. **Windows counts.** Build paths with `filepath`; Go's regexp has no lookarounds or
   backreferences.

## Tests

Add a synthetic fixture for your tool in `internal/worklog/worklog_test.go` (never commit real
transcripts) and cover: prompt filtering, file edits, commands, subagent merge, out-of-range
records.

```bash
go test ./internal/worklog/      # from the skillbook root
```

The report is written by a model, so its rules live in `internal/worklog/report.go`
(`bulletRules`, `dataNotes`, `sectionFormat`). When you change them, run a real report and read
it: `go run ./cmd/skillbook worklog report yesterday --in claude`.

## Pull requests

Describe the tool version you tested against and what a real session looked like (shape only,
no content). Note the change in the root `CHANGELOG.md` under "Unreleased", the line starting with `worklog`.
