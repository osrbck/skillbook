# Contributing to skillbook

Thanks for helping. You can improve an existing skill or add a new one.

## Improving a skill

Each skill has its own contributing notes, for example
[skills/agentack/CONTRIBUTING.md](skills/agentack/CONTRIBUTING.md),
[skills/gitcommit/CONTRIBUTING.md](skills/gitcommit/CONTRIBUTING.md),
[skills/deepsearch/CONTRIBUTING.md](skills/deepsearch/CONTRIBUTING.md) and
[skills/worklog/CONTRIBUTING.md](skills/worklog/CONTRIBUTING.md). Note your change under
"Unreleased" in the root `CHANGELOG.md`, the line starting with the skill's name: a skill has no
version or changelog of its own, it carries the version of the skillbook program.

## Adding a skill

1. Copy the template: `cp -R template skills/<your-skill>`. The folder name is the skill name:
   lowercase letters, digits and hyphens.
2. Fill in `SKILL.md`. The frontmatter needs:
   - `name`: the same as the folder name
   - `description`: what the skill does **and when to use it**, in one paragraph. Agents decide
     whether to load a skill from this line alone, so make it specific.
3. Keep `SKILL.md` focused. Put long reference material in `references/`, and tell the agent in
   `SKILL.md` when to read it. `scripts/validate.py` refuses a `SKILL.md` of 24,000 bytes or
   more: Antigravity cuts a longer one when it preloads it.
4. If the skill needs a helper (code that must do the same thing every time), write it in Go as
   `internal/<your-skill>/` and add it as a command in `cmd/skillbook/main.go`, with tests next
   to it. `SKILL.md` calls it as `"skillbook" <your-skill> …`, quotes included: a copy of the
   skill then works wherever the program is on PATH, and `skillbook install` writes the installed
   program's full path in place of `"skillbook"`. Copy the "If the shell cannot find `skillbook`"
   lines from another skill. See `internal/gitcommit` for the shape.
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

1. Move the "Unreleased" notes in `CHANGELOG.md` under the new version. It is the version of
   everything: the program, the npm packages and every skill.
2. Start the release: push a tag (`git tag v1.2.3 && git push origin v1.2.3`), or open
   Actions → release → "Run workflow" and type the version (the tag is made for you). The
   version is `v` and three numbers, nothing else.
3. The `release` job tests, builds the six binaries with their `SHA256SUMS`, signs a build
   provenance attestation for each file and publishes them as a GitHub release: a draft first,
   which is published once every file is on it. `install.sh` and `install.ps1` download from
   the latest release.
4. The `npm` job downloads those same files, checks them against `SHA256SUMS` and their
   attestations, turns them into packages with `scripts/npm-build.mjs` and publishes them: one
   package per system (`@osrbck/skillbook-<platform>-<arch>`), then, once npm has made all six
   downloadable, `@osrbck/skillbook`, the launcher that depends on them.

Running the workflow again for the same version is safe and goes on from where it stopped: a
published release is left as it is (a draft left by a run that was cut off is deleted and made
again), and only the npm packages that are missing are published. npm scans every new version
before anyone can download it, which may take 15 minutes or more; if the `npm` job gives up
after 45 minutes, run it again later. Versions before v0.5.0 have no attestation, so the `npm`
job no longer publishes them.

To check a release by hand: `gh attestation verify skillbook-linux-amd64 --repo osrbck/skillbook`
for a downloaded file, and `npm view @osrbck/skillbook@1.2.3 _npmUser` shows
`GitHub Actions <npm-oidc-no-reply@github.com>` when npm trusted publishing was used.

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

### One-time setup

npm publishes through trusted publishing (OIDC): GitHub Actions proves to npm which workflow is
running, and no npm token is stored anywhere. Until that is set up for a package, the `npm`
job falls back to the repository secret `NPM_TOKEN`, if there is one. The `npm` job is
skipped until the repository variable `NPM_PUBLISH` is `true`.

1. Immutable releases: repository Settings → General → "Releases" → tick "Enable release
   immutability". It applies to releases published from then on, not to earlier ones.
2. The `npm` environment: Settings → Environments → "New environment", name `npm`. Under
   "Deployment branches and tags" choose "Selected branches and tags" and add a branch rule
   `main` and a tag rule `v*`. A required reviewer here is optional: it makes the `npm` job
   wait for your approval.
3. Trusted publishing, for each of the seven packages, at most two days before the next
   release (a configuration that has not published within two days expires). With npm 11.15
   or later, signed in as the owner of `@osrbck` with two-factor authentication:

   ```bash
   for p in skillbook skillbook-linux-x64 skillbook-linux-arm64 skillbook-darwin-x64 \
            skillbook-darwin-arm64 skillbook-win32-x64 skillbook-win32-arm64; do
     npm trust github "@osrbck/$p" --repo osrbck/skillbook --file release.yml --env npm --allow-publish
     sleep 2
   done
   ```

   Or on npmjs.com, per package: Settings → "Trusted Publisher" → GitHub Actions, with
   organization or user `osrbck`, repository `skillbook`, workflow filename `release.yml`,
   environment name `npm`, and under allowed actions only `npm publish` (new configurations
   allow only `npm stage publish` unless you change it).
4. `NPM_PUBLISH` stays `true` (Settings → Secrets and variables → Actions → Variables).
5. Release. Then check that every package of the new version was published by
   `GitHub Actions` (`npm view <package>@<version> _npmUser`).
6. Only then: on each package's npmjs.com Settings, under "Publishing access", choose "Require
   two-factor authentication and disallow tokens"; delete the `NPM_TOKEN` repository secret;
   and delete the token itself on npmjs.com (Access Tokens).

To publish under another npm name, change `name` in `npm/package.json`; everything else
follows it.
