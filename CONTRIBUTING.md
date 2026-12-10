# Contributing to skillbook

Thanks for helping. You can improve an existing skill or add a new one.

## Improving a skill

Each skill has its own contributing notes, for example
[skills/agentack/CONTRIBUTING.md](skills/agentack/CONTRIBUTING.md),
[skills/gitcommit/CONTRIBUTING.md](skills/gitcommit/CONTRIBUTING.md),
[skills/deepsearch/CONTRIBUTING.md](skills/deepsearch/CONTRIBUTING.md) and
[skills/worklog/CONTRIBUTING.md](skills/worklog/CONTRIBUTING.md). Note your change under
"Unreleased" in that skill's `CHANGELOG.md`.

## Adding a skill

1. Copy the template: `cp -R template skills/<your-skill>`. The folder name is the skill name:
   lowercase letters, digits and hyphens.
2. Fill in `SKILL.md`. The frontmatter needs:
   - `name`: the same as the folder name
   - `description`: what the skill does **and when to use it**, in one paragraph. Agents decide
     whether to load a skill from this line alone, so make it specific.
3. Keep `SKILL.md` focused. Put long reference material in `references/`, and tell the agent in
   `SKILL.md` when to read it.
4. If the skill needs a helper (code that must do the same thing every time), write it in Go as
   `internal/<your-skill>/` and add it as a command in `cmd/skillbook/main.go`, with tests next
   to it. `SKILL.md` calls it as `"{{skillbook}}" <your-skill> …`: `skillbook install` replaces
   `{{skillbook}}` with the path of the program. See `internal/gitcommit` for the shape.
5. Write `README.md` for people (what it does, how to use it, an example). A Turkish
   `README.tr.md` is welcome.
6. If the skill needs a step after installing (a check, a message), add it to `afterInstall` in
   `internal/installer/installer.go`.
7. Add a row to the skills table in both root READMEs.
8. Run the checks:

   ```bash
   python3 scripts/validate.py
   go vet ./... && go test ./...
   go run ./cmd/skillbook install <your-skill> --claude && ls ~/.claude/skills/<your-skill>
   ```

## Guidelines

- **Four providers.** Every skill works in Claude Code, Codex, Antigravity and Kiro. Write for any
  agent that reads `SKILL.md`, test or reason through all four, and note provider-specific parts
  clearly. A frontmatter field one of them does not know (for example `disable-model-invocation`)
  must not be the only thing a rule rests on: say it in the description too.
- **No runtime to install.** A skill's helper is part of the skillbook program: Go, standard
  library where it can be, no cgo, so that one machine builds it for Linux, macOS and Windows on x86-64 and
  arm64. A new dependency needs a reason a reader of `go.mod` would accept, and must be pure
  Go (today there is one: SQLite for `worklog`). No Python, Node or shell helpers.
- **Windows counts.** Use `filepath`, do not assume a Unix tool is on `PATH`, keep command lines
  short. CI runs the Go tests on Windows.
- **`install.sh` is POSIX sh**, not bash, and `install.ps1` runs on Windows PowerShell 5.1. They
  only download the program and start it; logic belongs in `internal/installer`.
- **The npm package is a launcher**, nothing more: `npm/bin/skillbook.js` finds the binary that
  npm installed for the system and runs it. No dependencies, no install script, no logic that
  the binary should have. The package name lives in `npm/package.json` only.
- **No network calls** from a helper unless that is the skill's purpose and the README says so.
- **Safe by default.** A skill must not delete, push or send anything without the user asking.
- **No personal data in fixtures.** Use synthetic data; never commit real transcripts or secrets.
- One skill per pull request, with a short description of what you tested and on which agent.

## Releasing

For maintainers. One workflow, `.github/workflows/release.yml`, publishes a version everywhere:

1. Move the "Unreleased" notes in the changelogs under the new version.
2. Start the release: push a tag (`git tag v1.2.3 && git push origin v1.2.3`), or open
   Actions → release → "Run workflow" and type the version (the tag is made for you).
3. The `release` job tests, builds the six binaries with their `SHA256SUMS` and publishes them
   as a GitHub release. `install.sh` and `install.ps1` download from the latest release.
4. The `npm` job downloads those same files from the release, checks them, turns them into
   packages with `scripts/npm-build.mjs` and publishes them: one package per system
   (`@osrbck/skillbook-<platform>-<arch>`) and then `@osrbck/skillbook`, the launcher that
   depends on them.

Running the workflow again for a version that is out already is safe: it publishes only what
is missing, which is also how a release made before npm was set up gets its packages.

To try the packages without publishing:

```bash
for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64; do
  os="${target%/*}"; arch="${target#*/}"; ext=""; [ "$os" = windows ] && ext=".exe"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -o "dist/skillbook-$os-$arch$ext" ./cmd/skillbook
done
node scripts/npm-build.mjs --version v0.0.1     # writes the seven packages to dist/npm
(cd dist/npm/skillbook && npm pack --dry-run)   # what would be published
```

The `go` job in CI does this on Linux, macOS and Windows and installs the result.

### One-time npm setup

The `npm` job is skipped until this is done.

1. Have an npm account that owns the `@osrbck` scope (the user `osrbck`, or an organisation of
   that name), with two-factor authentication on. To publish under another name, change `name`
   in `npm/package.json`; everything else follows it.
2. For the first release, create a granular access token on npmjs.com with read and write
   access to the scope's packages, and save it as the repository secret `NPM_TOKEN`
   (Settings → Secrets and variables → Actions).
3. Set the repository variable `NPM_PUBLISH` to `true` (same page, "Variables").
4. After the first release, the seven packages exist. On npmjs.com, open each package's
   settings and add a trusted publisher: GitHub Actions, this repository, workflow
   `release.yml`. Then delete the `NPM_TOKEN` secret: later releases sign in through OIDC and
   no token is stored anywhere.
