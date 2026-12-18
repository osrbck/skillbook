package agentack

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Project profile: what this repository is built with and how it is put together.
//
// `init` scans the repository once and writes the result to `.agentack.json` (key `project`),
// next to an optional `project_override` that always wins. Workers get only the part of the
// profile that their role needs, so the scan is the context; nobody asks the user about it.

var skipDirs = map[string]bool{}

func init() {
	for _, d := range strings.Fields(`.git node_modules vendor dist build out target .next .nuxt .svelte-kit
		.output bin obj .venv venv env __pycache__ .agentack coverage .turbo
		Pods .gradle .idea .vscode tmp storage public static assets deps
		_build .dart_tool android ios .expo docs testdata fixtures examples
		e2e cypress playwright-report test-results .angular .cache`) {
		skipDirs[d] = true
	}
}

const maxDepth = 4

var (
	kinds  = []string{"modular-monolith", "microservices", "fullstack-app", "monolith", "serverless", "frontend-only"}
	layers = []string{"backend", "frontend", "fullstack"}
)

// JavaScript / TypeScript frameworks, checked in this order: (dependency, framework, layer).
var jsFrameworks = [][3]string{
	{"next", "next", "web"}, {"nuxt", "nuxt", "web"}, {"@sveltejs/kit", "sveltekit", "web"},
	{"@remix-run/react", "remix", "web"}, {"@react-router/dev", "react-router", "web"},
	{"@tanstack/react-start", "tanstack-start", "web"}, {"@solidjs/start", "solid-start", "web"},
	{"astro", "astro", "frontend"},
	{"@angular/core", "angular", "frontend"}, {"expo", "react-native", "frontend"},
	{"react-native", "react-native", "frontend"}, {"vue", "vue", "frontend"},
	{"svelte", "svelte", "frontend"}, {"solid-js", "solid", "frontend"}, {"react", "react", "frontend"},
	{"@nestjs/core", "nest", "backend"}, {"fastify", "fastify", "backend"}, {"hono", "hono", "backend"},
	{"express", "express", "backend"}, {"koa", "koa", "backend"}, {"@hapi/hapi", "hapi", "backend"},
	{"@adonisjs/core", "adonis", "backend"}, {"elysia", "elysia", "backend"},
}

var (
	jsData = []string{"prisma", "@prisma/client", "drizzle-orm", "kysely", "typeorm", "mongoose", "sequelize",
		"@trpc/server", "next-auth", "@auth/core", "better-auth", "pg", "mysql2", "@supabase/supabase-js"}
	jsServerDirs = []string{"app/api", "src/app/api", "pages/api", "src/pages/api", "server", "src/server",
		"src/routes/api", "app/routes", "src/lib/server", "server/api"}
	pyFrameworks = []string{"django", "fastapi", "flask", "litestar", "starlette", "sanic", "aiohttp"}
	rustWeb      = []string{"axum", "actix-web", "rocket", "warp", "poem", "salvo", "tide", "loco-rs"}
	rustUI       = []string{"leptos", "yew", "dioxus"}
	jvmWeb       = [][2]string{{"spring-boot", "spring"}, {"quarkus", "quarkus"}, {"micronaut", "micronaut"},
		{"io.ktor", "ktor"}, {"ktor-server", "ktor"}, {"vertx", "vertx"}, {"dropwizard", "dropwizard"}}
	goFrameworks = [][2]string{{"gin-gonic/gin", "gin"}, {"go-chi/chi", "chi"}, {"labstack/echo", "echo"},
		{"gofiber/fiber", "fiber"}, {"connectrpc", "connect"}, {"grpc", "grpc"}}

	boundaryTools = [][2]string{
		{"eslint-plugin-boundaries", "eslint-plugin-boundaries"}, {"dependency-cruiser", "dependency-cruiser"},
		{"@nx/enforce-module-boundaries", "nx module boundaries"}, {"spring-modulith", "Spring Modulith"},
		{"archunit", "ArchUnit"}, {"netarchtest", "NetArchTest"}, {"packwerk", "packwerk"}, {"deptrac", "deptrac"},
		{"import-linter", "import-linter"},
	}
	moduleDirs = []string{"internal/modules", "src/modules", "modules", "Modules", "src/Modules", "app/Modules",
		"src/main/java/modules", "lib/modules", "packages/modules", "src/contexts", "contexts",
		"src/bounded-contexts", "src/domains", "domains"}
	contractDirs = []string{"contracts", "contract", "api", "apis", "openapi", "spec", "specs", "schemas", "proto",
		"protos", "schema", "graphql"}
)

// -- small file helpers --------------------------------------------------------------------

func read(path string) string { return readHead(path, 200_000) }

func readManifest(path string) *Obj {
	if o := parseObject(read(path)); o != nil {
		return o
	}
	return obj()
}

// rel is a path below root with forward slashes; "." for root itself.
func rel(root, path string) string {
	r, err := filepath.Rel(root, path)
	if err != nil {
		return "."
	}
	return filepath.ToSlash(r)
}

// under joins a slash-separated path onto a folder.
func under(dir, slashPath string) string { return filepath.Join(dir, filepath.FromSlash(slashPath)) }

type folder struct {
	path  string
	files []string // names of the files in it, sorted
	level int
}

// walk lists the folders below root breadth first, skipping build output and dependencies.
func walk(root string, depth int) []folder {
	var out []folder
	queue := []folder{{path: root}}
	for len(queue) > 0 {
		f := queue[0]
		queue = queue[1:]
		entries, err := os.ReadDir(f.path)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if isFile(filepath.Join(f.path, e.Name())) {
				f.files = append(f.files, e.Name())
			}
		}
		out = append(out, f)
		if f.level >= depth {
			continue
		}
		for _, e := range entries {
			if e.IsDir() && !skipDirs[e.Name()] && !strings.HasPrefix(e.Name(), ".") { // a link to a folder is not followed
				queue = append(queue, folder{path: filepath.Join(f.path, e.Name()), level: f.level + 1})
			}
		}
	}
	return out
}

// subdirs returns the folders directly inside dir (links to folders included).
func subdirs(dir string) []string {
	entries, _ := os.ReadDir(dir)
	var out []string
	for _, e := range entries {
		if isDir(filepath.Join(dir, e.Name())) {
			out = append(out, e.Name())
		}
	}
	return out
}

// assigns reports whether a line of the text sets this key (`key = ...`).
func assigns(text, key string) bool {
	return regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(key) + `\s*=`).MatchString(text)
}

// -- units ---------------------------------------------------------------------------------

var (
	pmRun  = map[string]string{"npm": "npm run", "pnpm": "pnpm run", "yarn": "yarn", "bun": "bun run"}
	pmExec = map[string]string{"npm": "npx", "pnpm": "pnpm exec", "yarn": "yarn", "bun": "bunx"}
)

// packageManager is read from the lock file in the unit, else in the repository root.
func packageManager(unit, root string) string {
	for _, d := range []string{unit, root} {
		switch {
		case isFile(filepath.Join(d, "pnpm-lock.yaml")):
			return "pnpm"
		case isFile(filepath.Join(d, "yarn.lock")):
			return "yarn"
		case isFile(filepath.Join(d, "bun.lockb")), isFile(filepath.Join(d, "bun.lock")):
			return "bun"
		}
	}
	return "npm"
}

// dependencies are the packages a package.json names, of every kind.
func dependencies(pkg *Obj, groups ...string) map[string]bool {
	deps := map[string]bool{}
	for _, g := range groups {
		for _, name := range pkg.obj(g).names() {
			deps[name] = true
		}
	}
	return deps
}

func anyIn(set map[string]bool, names []string) bool {
	for _, n := range names {
		if set[n] {
			return true
		}
	}
	return false
}

func anyDir(base string, slashPaths []string) bool {
	for _, p := range slashPaths {
		if isDir(under(base, p)) {
			return true
		}
	}
	return false
}

func anyFile(dir string, names ...string) bool {
	for _, n := range names {
		if isFile(filepath.Join(dir, n)) {
			return true
		}
	}
	return false
}

var jsCommands = []struct {
	key   string
	names []string
}{
	{"test", []string{"test", "test:unit"}}, {"lint", []string{"lint"}},
	{"typecheck", []string{"typecheck", "type-check", "check-types", "tsc", "check"}},
	{"build", []string{"build"}}, {"e2e", []string{"e2e", "test:e2e"}}, {"format", []string{"format:check", "format"}},
}

func jsUnit(d, root string, pkg *Obj) *Obj {
	deps := dependencies(pkg, "dependencies", "devDependencies", "peerDependencies")
	fw, layer := "", ""
	for _, f := range jsFrameworks {
		if deps[f[0]] {
			fw, layer = f[1], f[2]
			break
		}
	}
	if fw == "" {
		return nil
	}
	if layer == "web" {
		layer = "frontend"
		if anyDir(d, jsServerDirs) || anyIn(deps, jsData) {
			layer = "fullstack"
		}
	}
	ts := isFile(filepath.Join(d, "tsconfig.json")) || deps["typescript"]
	pm := packageManager(d, root)
	scripts := pkg.obj("scripts")
	cmds := obj()
	for _, c := range jsCommands {
		for _, name := range c.names {
			if !scripts.has(name) {
				continue
			}
			if c.key != "test" || !strings.Contains(show(scripts.get(name)), "no test specified") {
				cmds.set(c.key, pmRun[pm]+" "+name)
			}
			break
		}
	}
	if ts && !cmds.has("typecheck") {
		cmds.set("typecheck", pmExec[pm]+" tsc --noEmit")
	}
	lang, stack := "javascript", fw
	if ts {
		lang = "typescript"
	}
	if layer == "backend" {
		stack = "node"
	}
	return obj("language", lang, "framework", fw, "layer", layer, "commands", cmds, "stack", stack)
}

func goUnit(d, root string) *Obj {
	mod := read(filepath.Join(d, "go.mod"))
	var fw any
	for _, f := range goFrameworks {
		if strings.Contains(mod, f[0]) {
			fw = f[1]
			break
		}
	}
	lint := "go vet ./..."
	for _, n := range []string{".golangci.yml", ".golangci.yaml", ".golangci.toml"} {
		if anyFile(d, n) || anyFile(root, n) {
			lint = "golangci-lint run"
		}
	}
	return obj("language", "go", "framework", fw, "layer", "backend", "stack", "go",
		"commands", obj("test", "go test ./...", "lint", lint, "build", "go build ./...", "format", "gofmt -l ."))
}

var testProject = regexp.MustCompile(`(?i)xunit|nunit|mstest`)

func dotnetUnit(d string, files []string) *Obj {
	proj := ""
	for _, f := range files {
		if strings.HasSuffix(f, ".csproj") || strings.HasSuffix(f, ".fsproj") {
			proj = f
			break
		}
	}
	if proj == "" {
		return nil
	}
	text := read(filepath.Join(d, proj))
	name := strings.ToLower(proj[:strings.LastIndex(proj, ".")])
	if testProject.MatchString(text) || strings.HasSuffix(name, "tests") || strings.HasSuffix(name, ".test") {
		return nil
	}
	layer, fw := "backend", "aspnetcore"
	switch {
	case strings.Contains(text, "Microsoft.NET.Sdk.BlazorWebAssembly"):
		layer, fw = "frontend", "blazor"
	case !strings.Contains(text, "Microsoft.NET.Sdk.Web"):
		return nil // class library: part of a host
	}
	lang := "csharp"
	if strings.HasSuffix(proj, ".fsproj") {
		lang = "fsharp"
	}
	stack := lang
	if fw == "blazor" {
		stack = "blazor"
	}
	return obj("language", lang, "framework", fw, "layer", layer, "stack", stack,
		"commands", obj("test", "dotnet test", "build", "dotnet build", "format", "dotnet format --verify-no-changes"))
}

func jvmUnit(d string, files []string) *Obj {
	text := ""
	for _, f := range []string{"pom.xml", "build.gradle", "build.gradle.kts"} {
		if contains(files, f) {
			text += read(filepath.Join(d, f))
		}
	}
	if text == "" || strings.Contains(text, "<packaging>pom</packaging>") { // nothing, or an aggregator
		return nil
	}
	if strings.Contains(text, "com.android.application") {
		return obj("language", "kotlin", "framework", "android", "layer", "frontend", "stack", "android",
			"commands", obj("test", "./gradlew test", "build", "./gradlew assembleDebug"))
	}
	fw := ""
	for _, f := range jvmWeb {
		if strings.Contains(text, f[0]) {
			fw = f[1]
			break
		}
	}
	if fw == "" {
		return nil
	}
	lang := "java"
	kotlin := contains(files, "build.gradle.kts") || strings.Contains(text, "kotlin")
	if kotlin && !strings.Contains(text, "src/main/java") && !isDir(under(d, "src/main/java")) {
		lang = "kotlin"
	}
	var cmds *Obj
	if contains(files, "pom.xml") {
		mvn := "mvn"
		if anyFile(d, "mvnw") {
			mvn = "./mvnw"
		}
		cmds = obj("test", mvn+" test", "build", mvn+" -q -DskipTests package")
	} else {
		gw := "gradle"
		if anyFile(d, "gradlew") {
			gw = "./gradlew"
		}
		cmds = obj("test", gw+" test", "build", gw+" build -x test")
	}
	return obj("language", lang, "framework", fw, "layer", "backend", "stack", lang, "commands", cmds,
		"modulith", strings.Contains(text, "spring-modulith"), "archunit", strings.Contains(strings.ToLower(text), "archunit"))
}

// namesPackage reports whether a Python manifest names a package as a whole word.
func namesPackage(text, pkg string) bool {
	return regexp.MustCompile(`(?m)(^|[\s"'\[=])` + regexp.QuoteMeta(pkg) + `([\s"'<>=~\[,]|$)`).MatchString(text)
}

func pyUnit(d string, files []string) *Obj {
	text := ""
	for _, f := range []string{"pyproject.toml", "requirements.txt", "Pipfile", "setup.cfg"} {
		if contains(files, f) {
			text += read(filepath.Join(d, f))
		}
	}
	text = strings.ToLower(text)
	fw := ""
	for _, k := range pyFrameworks {
		if namesPackage(text, k) {
			fw = k
			break
		}
	}
	if fw == "" {
		return nil
	}
	layer := "backend"
	if fw == "django" && !strings.Contains(text, "djangorestframework") && !strings.Contains(text, "django-ninja") {
		templates := isDir(filepath.Join(d, "templates"))
		for _, sub := range subdirs(d) {
			templates = templates || exists(filepath.Join(d, sub, "templates"))
		}
		if templates {
			layer = "fullstack"
		}
	}
	run := ""
	if anyFile(d, "uv.lock") {
		run = "uv run "
	} else if anyFile(d, "poetry.lock") {
		run = "poetry run "
	}
	test := "pytest"
	if fw == "django" && !strings.Contains(text, "pytest") && !anyFile(d, "pytest.ini") && !isDir(filepath.Join(d, "tests")) {
		test = "python manage.py test"
	}
	cmds := obj("test", run+test)
	if strings.Contains(text, "ruff") {
		cmds.set("lint", run+"ruff check .").set("format", run+"ruff format --check .")
	}
	if strings.Contains(text, "mypy") {
		cmds.set("typecheck", run+"mypy .")
	} else if strings.Contains(text, "pyright") {
		cmds.set("typecheck", run+"pyright")
	}
	return obj("language", "python", "framework", fw, "layer", layer, "stack", "python", "commands", cmds)
}

func railsUnit(d string) *Obj {
	cmds := obj("test", "bin/rails test")
	if isDir(filepath.Join(d, "spec")) {
		cmds.set("test", "bundle exec rspec")
	}
	if anyFile(d, ".rubocop.yml") {
		cmds.set("lint", "bundle exec rubocop")
	}
	layer := "fullstack"
	if strings.Contains(read(under(d, "config/application.rb")), "api_only = true") {
		layer = "backend"
	}
	return obj("language", "ruby", "framework", "rails", "layer", layer, "stack", "ruby", "commands", cmds)
}

func phpUnit(d string) *Obj {
	composer := readManifest(filepath.Join(d, "composer.json"))
	fw := ""
	for _, k := range composer.obj("require").names() {
		if k == "laravel/framework" {
			fw = "laravel"
			break
		}
		if strings.HasPrefix(k, "symfony/framework") {
			fw = "symfony"
		}
	}
	if fw == "" {
		return nil
	}
	cmds := obj("test", "vendor/bin/phpunit")
	if fw == "laravel" {
		cmds.set("test", "php artisan test")
	}
	if anyFile(d, "phpstan.neon", "phpstan.neon.dist") {
		cmds.set("typecheck", "vendor/bin/phpstan analyse")
	}
	if exists(under(d, "vendor/bin/pint")) || strings.Contains(dumps(composer), "laravel/pint") {
		cmds.set("format", "vendor/bin/pint --test")
	}
	layer := "backend"
	if isDir(under(d, "resources/views")) || isDir(filepath.Join(d, "templates")) {
		layer = "fullstack"
	}
	return obj("language", "php", "framework", fw, "layer", layer, "stack", "php", "commands", cmds)
}

func phoenixUnit(text string) *Obj {
	cmds := obj("test", "mix test", "format", "mix format --check-formatted")
	if strings.Contains(text, ":credo") {
		cmds.set("lint", "mix credo")
	}
	layer := "backend"
	if strings.Contains(text, "phoenix_live_view") {
		layer = "fullstack"
	}
	return obj("language", "elixir", "framework", "phoenix", "layer", layer, "stack", "elixir", "commands", cmds)
}

// rustUnit returns the unit, and whether the folder is settled (a bare workspace is not a unit
// and nothing else in it is looked at).
func rustUnit(text string) (*Obj, bool) {
	if strings.Contains(text, "[workspace]") && !strings.Contains(text, "[package]") {
		return nil, true
	}
	for _, kind := range []struct {
		crates       []string
		layer, stack string
	}{{rustWeb, "backend", "rust"}, {rustUI, "frontend", "rust-ui"}} {
		for _, crate := range kind.crates {
			if assigns(text, crate) {
				return obj("language", "rust", "framework", crate, "layer", kind.layer, "stack", kind.stack,
					"commands", obj("test", "cargo test", "lint", "cargo clippy -- -D warnings",
						"format", "cargo fmt --check", "build", "cargo build")), true
			}
		}
	}
	return nil, false
}

func otherUnit(d string, files []string) *Obj {
	if contains(files, "Gemfile") && strings.Contains(read(filepath.Join(d, "Gemfile")), "rails") {
		return railsUnit(d)
	}
	if contains(files, "composer.json") {
		if u := phpUnit(d); u != nil {
			return u
		}
	}
	if contains(files, "mix.exs") {
		if text := read(filepath.Join(d, "mix.exs")); strings.Contains(text, ":phoenix") {
			return phoenixUnit(text)
		}
	}
	if contains(files, "Cargo.toml") {
		if u, settled := rustUnit(read(filepath.Join(d, "Cargo.toml"))); settled {
			return u
		}
	}
	if contains(files, "pubspec.yaml") && strings.Contains(read(filepath.Join(d, "pubspec.yaml")), "flutter") {
		return obj("language", "dart", "framework", "flutter", "layer", "frontend", "stack", "flutter",
			"commands", obj("test", "flutter test", "lint", "flutter analyze"))
	}
	return nil
}

// unitsAt finds every unit rooted in this folder. One folder can hold two: a Go or Java backend
// with the frontend's package.json next to it is common, and both must be found.
func unitsAt(d string, files []string, root string) []*Obj {
	var found []*Obj
	if contains(files, "package.json") {
		found = append(found, jsUnit(d, root, readManifest(filepath.Join(d, "package.json"))))
	}
	if contains(files, "go.mod") {
		found = append(found, goUnit(d, root))
	}
	found = append(found, dotnetUnit(d, files), jvmUnit(d, files), pyUnit(d, files), otherUnit(d, files))
	seen := map[string]bool{}
	var out []*Obj
	for _, u := range found {
		if u != nil && !seen[u.str("language")] {
			seen[u.str("language")] = true
			out = append(out, u)
		}
	}
	return out
}

// agents is the builder name a unit gets: be-go, fe-angular, or fs-next for a unit that is both.
func agents(layer, stack string) []string {
	prefix := "fs-"
	switch layer {
	case "backend":
		prefix = "be-"
	case "frontend":
		prefix = "fe-"
	}
	return []string{prefix + stack}
}

var notInName = regexp.MustCompile(`[^a-zA-Z0-9_-]+`)

// partOf: a unit inside another unit of the same language is one of its parts (a Java or Go
// submodule).
func partOf(path string, u *Obj, found []*Obj) bool {
	for _, o := range found {
		inside := path != "." && (o.str("path") == "." || strings.HasPrefix(path, o.str("path")+"/"))
		if inside && o.str("language") == u.str("language") && o.str("layer") != "frontend" && u.str("layer") == o.str("layer") {
			return true
		}
	}
	return false
}

func units(root string) []*Obj {
	found := []*Obj{}
	perPath := map[string]int{}
	for _, f := range walk(root, maxDepth) {
		path := rel(root, f.path)
		for _, u := range unitsAt(f.path, f.files, root) {
			if !partOf(path, u, found) {
				found = append(found, u.set("path", path))
				perPath[path]++
			}
		}
	}
	names := map[string]int{}
	for _, u := range found {
		path := u.str("path")
		base := filepath.Base(root)
		if path != "." {
			base = path[strings.LastIndex(path, "/")+1:]
		}
		if perPath[path] > 1 {
			// with a backend in the same folder, the JS side is only the frontend
			if lang := u.str("language"); u.str("layer") == "fullstack" && (lang == "typescript" || lang == "javascript") {
				u.set("layer", "frontend")
			}
			base += "-" + u.str("stack")
		}
		base = or(strings.ToLower(strings.Trim(notInName.ReplaceAllString(base, "-"), "-")), "app")
		names[base]++
		u.set("name", base)
		if names[base] > 1 {
			u.set("name", fmt.Sprintf("%s-%d", base, names[base]))
		}
		u.set("agents", agents(u.str("layer"), u.str("stack")))
		u.set("modules", []string{})
		if u.str("layer") != "frontend" {
			u.set("modules", modules(under(root, path)))
		}
	}
	return found
}

var sharedModules = []string{"shared", "common", "core", "platform", "kernel"}

// modules: the folder that holds a unit's modules, then their names; empty when it has none.
func modules(unit string) []string {
	for _, dir := range moduleDirs {
		var mods []string
		for _, name := range subdirs(under(unit, dir)) {
			if !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "_") && !contains(sharedModules, name) {
				mods = append(mods, name)
			}
		}
		if len(mods) >= 2 {
			return append([]string{dir + "/"}, mods[:min(len(mods), 30)]...)
		}
	}
	return []string{}
}

var sourceExt = map[string]string{".go": "go", ".java": "java", ".kt": "kotlin", ".cs": "csharp", ".py": "python",
	".rb": "ruby", ".php": "php", ".rs": "rust", ".ex": "elixir"}

var notApps = []string{"scripts", "tools", "tests", "test", "hack", "ci", ".github"}

type tally struct {
	name  string
	count int
	parts []*tally
}

// add counts one more under name, keeping the order names were first seen in.
func (t *tally) add(name string) *tally {
	for _, p := range t.parts {
		if p.name == name {
			p.count++
			return p
		}
	}
	p := &tally{name: name, count: 1}
	t.parts = append(t.parts, p)
	return p
}

// unclaimed is source code in a backend language that no unit accounts for: the scan missed an
// app.
func unclaimed(root string, found []*Obj) []*Obj {
	have := map[string]bool{}
	for _, u := range found {
		have[u.str("language")] = true
	}
	var langs tally
	for _, f := range walk(root, 6) {
		top, _, _ := strings.Cut(rel(root, f.path), "/")
		if contains(notApps, top) {
			continue
		}
		for _, name := range f.files {
			if lang := sourceExt[filepath.Ext(strings.TrimLeft(name, "."))]; lang != "" && !have[lang] {
				langs.add(lang).add(top)
			}
		}
	}
	out := []*Obj{}
	for _, lang := range langs.parts {
		if lang.count < 8 {
			continue
		}
		where := lang.parts[0]
		for _, top := range lang.parts {
			if top.count > where.count {
				where = top
			}
		}
		out = append(out, obj("language", lang.name, "files", lang.count, "mostly_in", strings.TrimSuffix(where.name, "/")+"/"))
	}
	sort.SliceStable(out, func(a, b int) bool { return integer(out[a].get("files")) > integer(out[b].get("files")) })
	return out
}

// -- contracts, data, tooling --------------------------------------------------------------

var (
	apiName    = regexp.MustCompile(`openapi|swagger|asyncapi|api\.`)
	openapiKey = regexp.MustCompile(`(?m)^\s*["']?(openapi|swagger)["']?\s*:`)
	asyncKey   = regexp.MustCompile(`(?m)^\s*["']?asyncapi["']?\s*:`)
	notSpecs   = []string{"package.json", "tsconfig.json", "composer.json", "package-lock.json"}
)

func hasSuffix(s string, suffixes ...string) bool {
	for _, x := range suffixes {
		if strings.HasSuffix(s, x) {
			return true
		}
	}
	return false
}

// contractKind says which kind of contract a file is, or "".
func contractKind(dir, name string, inContractDir bool) string {
	low := strings.ToLower(name)
	switch {
	case hasSuffix(low, ".proto"):
		return "protobuf"
	case hasSuffix(low, ".graphql", ".graphqls", ".gql"):
		return "graphql"
	case !hasSuffix(low, ".yaml", ".yml", ".json") || !(inContractDir || apiName.MatchString(low)) || contains(notSpecs, low):
		return ""
	}
	top := readHead(filepath.Join(dir, name), 600)
	switch {
	case openapiKey.MatchString(top):
		return "openapi"
	case asyncKey.MatchString(top):
		return "asyncapi"
	case hasSuffix(low, ".schema.json") && inContractDir:
		return "json-schema"
	}
	return ""
}

var contractMarkers = [][2]string{{"redocly.yaml", "redocly"}, {".redocly.yaml", "redocly"}, {".spectral.yaml", "spectral"},
	{".spectral.yml", "spectral"}, {"buf.yaml", "buf"}, {"buf.gen.yaml", "buf"},
	{"orval.config.ts", "orval"}, {"orval.config.js", "orval"}, {"codegen.ts", "graphql-codegen"},
	{"codegen.yml", "graphql-codegen"}, {"nswag.json", "nswag"}, {"openapitools.json", "openapi-generator"}}

var contractDeps = [][2]string{{"@redocly/cli", "redocly"}, {"@stoplight/spectral-cli", "spectral"}, {"orval", "orval"},
	{"openapi-typescript", "openapi-typescript"}, {"@graphql-codegen/cli", "graphql-codegen"},
	{"@asyncapi/cli", "asyncapi-cli"}, {"@hey-api/openapi-ts", "hey-api"}}

func contracts(root string, found []*Obj) *Obj {
	byKind := map[string][]string{}
	var files []string
	for _, f := range walk(root, 5) {
		relDir := rel(root, f.path)
		inContractDir := false
		for _, part := range strings.Split(relDir, "/") {
			inContractDir = inContractDir || contains(contractDirs, part)
		}
		for _, name := range f.files {
			if kind := contractKind(f.path, name, inContractDir); kind != "" {
				path := strings.TrimPrefix(relDir+"/"+name, "./")
				byKind[kind] = append(byKind[kind], path)
				files = append(files, path)
			}
		}
	}
	deps := dependencies(readManifest(filepath.Join(root, "package.json")), "dependencies", "devDependencies")
	unitPaths := []string{}
	for _, u := range found {
		unitPaths = append(unitPaths, u.str("path"))
		for name := range dependencies(readManifest(filepath.Join(under(root, u.str("path")), "package.json")), "dependencies", "devDependencies") {
			deps[name] = true
		}
	}
	typed := deps["@trpc/server"] || deps["@ts-rest/core"] || deps["@orpc/server"]

	roots := []string{}
	for _, f := range files {
		if top, _, nested := strings.Cut(f, "/"); nested && !contains(roots, top) {
			roots = append(roots, top)
		}
	}
	sort.Strings(roots)
	perModule := false
	for _, r := range roots {
		subs := map[string]bool{}
		for _, f := range files {
			if strings.HasPrefix(f, r+"/") && strings.Count(f, "/") >= 2 {
				subs[strings.Split(f, "/")[1]] = true
			}
		}
		perModule = perModule || (len(subs) >= 2 && contains(contractDirs, r))
	}
	tools := []string{}
	for _, m := range contractMarkers {
		for _, dir := range append(append([]string{"."}, roots...), unitPaths...) {
			if isFile(filepath.Join(under(root, dir), m[0])) {
				tools = append(tools, m[1])
				break
			}
		}
	}
	for _, d := range contractDeps {
		if deps[d[0]] {
			tools = append(tools, d[1])
		}
	}
	sort.Strings(tools)

	listed := []string{}
	for _, k := range []string{"openapi", "asyncapi", "protobuf", "graphql", "json-schema"} {
		if len(byKind[k]) > 0 {
			listed = append(listed, k)
		}
	}
	if typed {
		listed = append(listed, "typed")
	}
	var only any
	withSlash := []string{}
	for _, r := range roots {
		withSlash = append(withSlash, r+"/")
	}
	if len(roots) == 1 {
		only = withSlash[0]
	}
	return obj("kinds", listed, "root", only, "roots", withSlash, "per_module", perModule,
		"files", len(files), "tools", uniq(tools), "check", nil)
}

var (
	wantedScripts = []string{"check", "verify", "ci", "test", "lint", "build", "generate", "codegen", "contracts",
		"contract", "contracts-check", "api-check", "openapi", "proto", "typecheck", "e2e"}
	contractWords = []string{"contract", "openapi", "codegen", "generate"}
	taskTarget    = regexp.MustCompile(`(?m)^  ([a-zA-Z0-9_:-]+):\s*$`)
)

func targetChar(c byte, extra string) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte(extra, c) >= 0
}

// makeTargets are the names before a ":" at the start of a Makefile line, a ":=" assignment
// not being one.
func makeTargets(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		n := 0
		for n < len(line) && targetChar(line[n], "_.:-") {
			n++
		}
		// the name may itself hold colons: the longest one that still ends before ": "
		for end := n; end > 0; end-- {
			if end < len(line) && line[end] == ':' && (end+1 == len(line) || line[end+1] != '=') {
				out = append(out, line[:end])
				break
			}
		}
	}
	return out
}

// justTargets are the recipe names of a justfile: a name, optionally its parameters, then ":"
// (and not ":=").
func justTargets(text string) []string {
	var out []string
	for pos := 0; pos < len(text); {
		n := pos
		for n < len(text) && targetChar(text[n], "_-") {
			n++
		}
		end := n
		if n > pos && n < len(text) && strings.IndexByte(" \t\n\r\f\v", text[n]) >= 0 {
			end = n + 1
			for end < len(text) && text[end] != ':' && text[end] != '\n' {
				end++
			}
		}
		if n > pos && end < len(text) && text[end] == ':' && (end+1 == len(text) || text[end+1] != '=') {
			out = append(out, text[pos:n])
			pos = end
		}
		next := strings.IndexByte(text[pos:], '\n')
		if next < 0 {
			break
		}
		pos += next + 1
	}
	return out
}

// scripts are the project-wide commands: Makefile / justfile / Taskfile targets and root
// package scripts.
func scripts(root string, rootIsUnit bool) *Obj {
	out := obj()
	add := func(tool string, targets []string) {
		for _, t := range targets {
			if contains(wantedScripts, t) && !out.has(t) {
				out.set(t, tool+" "+t)
			}
		}
	}
	firstOf := func(names ...string) string {
		for _, n := range names {
			if text := read(filepath.Join(root, n)); text != "" {
				return text
			}
		}
		return ""
	}
	for _, t := range makeTargets(firstOf("Makefile", "makefile")) {
		if contains(wantedScripts, t) {
			out.set(t, "make "+t)
		}
	}
	add("just", justTargets(firstOf("justfile", "Justfile")))
	var tasks []string
	for _, m := range taskTarget.FindAllStringSubmatch(firstOf("Taskfile.yml", "Taskfile.yaml"), -1) {
		tasks = append(tasks, m[1])
	}
	add("task", tasks)
	if rootIsUnit {
		return out
	}
	run := pmRun[packageManager(root, root)]
	for _, t := range readManifest(filepath.Join(root, "package.json")).obj("scripts").names() {
		key := strings.ReplaceAll(t, ":", "-")
		if (contains(wantedScripts, key) || containsAny(t, contractWords)) && !out.has(key) {
			out.set(key, run+" "+t)
		}
	}
	return out
}

func contractCheck(scripts, contracts *Obj) any {
	for _, name := range []string{"contracts-check", "contracts", "contract", "api-check", "openapi", "proto", "codegen", "generate"} {
		for _, k := range scripts.names() {
			if k == name || (strings.Contains(k, name) && !strings.Contains(k, "watch")) {
				return scripts.get(k)
			}
		}
	}
	if contains(strs(contracts.get("kinds")), "protobuf") && contains(strs(contracts.get("tools")), "buf") {
		return "buf lint && buf breaking --against '.git#branch=main'"
	}
	return nil
}

var migrationDirs = []string{"migrations", "migration", "db/migrate", "prisma/migrations", "drizzle", "Migrations",
	"src/main/resources/db/migration", "src/main/resources/db/changelog", "priv/repo/migrations",
	"database/migrations", "alembic"}

// isDirAsSpelled: a folder with exactly this name. Where file names ignore case (macOS,
// Windows) "Migrations" would otherwise also find "migrations" and list the folder twice.
func isDirAsSpelled(path string) bool {
	if !isDir(path) {
		return false
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return true
	}
	for _, e := range entries {
		if e.Name() == filepath.Base(path) {
			return true
		}
	}
	return false
}

func data(root string, found []*Obj) *Obj {
	hits := []string{}
	for _, u := range found {
		base := under(root, u.str("path"))
		for _, p := range migrationDirs {
			cands := []string{under(base, p)}
			for _, sub := range subdirs(base) {
				cands = append(cands, under(filepath.Join(base, sub), p))
			}
			for _, sub := range subdirs(filepath.Join(base, "internal")) {
				cands = append(cands, under(filepath.Join(base, "internal", sub), p))
			}
			for _, c := range cands {
				if isDirAsSpelled(c) {
					hits = append(hits, rel(root, c)+"/")
				}
			}
		}
	}
	for _, p := range migrationDirs {
		if isDirAsSpelled(under(root, p)) {
			hits = append(hits, p+"/")
		}
	}
	sort.Strings(hits)
	hits = uniq(hits)
	return obj("migrations", asList(hits[:min(len(hits), 10)]))
}

var composeBuild = regexp.MustCompile(`(?m)^\s+build\s*:`)

type infra struct {
	composeBuilds int
	kubernetes    bool
	serverless    []string
	servicesDir   string
}

func scanInfra(root string) infra {
	var in infra
	for _, name := range []string{"docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"} {
		in.composeBuilds = max(in.composeBuilds, len(composeBuild.FindAllString(read(filepath.Join(root, name)), -1)))
	}
	in.kubernetes = anyDir(root, []string{"k8s", "kubernetes", "helm", "charts", "deploy/k8s", "manifests"})
	for _, n := range []string{"serverless.yml", "serverless.yaml", "sst.config.ts", "template.yaml", "samconfig.toml",
		"netlify.toml", "firebase.json", "wrangler.toml", "wrangler.jsonc"} {
		if anyFile(root, n) {
			in.serverless = append(in.serverless, n)
		}
	}
	for _, d := range []string{"services", "microservices", "svc"} {
		if in.servicesDir == "" && isDir(filepath.Join(root, d)) {
			in.servicesDir = d
		}
	}
	return in
}

func boundaries(root string, found []*Obj) []string {
	paths := []string{}
	for _, n := range []string{"package.json", ".eslintrc.json", "eslint.config.js", "eslint.config.mjs", "nx.json",
		".dependency-cruiser.js", ".dependency-cruiser.cjs", "pyproject.toml", ".importlinter", "deptrac.yaml",
		"packwerk.yml", ".go-arch-lint.yml"} {
		paths = append(paths, filepath.Join(root, n))
	}
	for _, u := range found {
		for _, n := range []string{"package.json", "pom.xml", "build.gradle", "build.gradle.kts", "pyproject.toml",
			".go-arch-lint.yml", "eslint.config.js", ".eslintrc.json", "Directory.Packages.props"} {
			paths = append(paths, filepath.Join(under(root, u.str("path")), n))
		}
	}
	blob := ""
	for _, p := range paths {
		if isFile(p) {
			blob += filepath.Base(p) + "\n" + strings.ToLower(readHead(p, 60_000))
		}
	}
	out := []string{}
	for _, t := range boundaryTools {
		if strings.Contains(blob, t[0]) {
			out = append(out, t[1])
		}
	}
	if strings.Contains(blob, ".go-arch-lint.yml") {
		out = append(out, "go-arch-lint")
	}
	if strings.Contains(blob, "depguard") {
		out = append(out, "depguard")
	}
	sort.Strings(out)
	return append([]string{}, uniq(out)...)
}

// -- architecture --------------------------------------------------------------------------

// architecture names the kind of system, how sure the scan is, and why.
func architecture(found []*Obj, contracts *Obj, in infra, bounds []string) (string, string, []string) {
	var back, front, modular, services []*Obj
	modulith := false
	for _, u := range found {
		if u.str("layer") == "frontend" {
			front = append(front, u)
			continue
		}
		back = append(back, u)
		if len(strs(u.get("modules"))) > 0 {
			modular = append(modular, u)
		}
		if in.servicesDir != "" && strings.HasPrefix(u.str("path"), in.servicesDir+"/") {
			services = append(services, u)
		}
		modulith = modulith || u.truthy("modulith")
	}
	why := []string{}
	perModule := contracts.truthy("per_module")
	if len(back) >= 2 && (len(services) >= 2 || in.kubernetes || in.composeBuilds >= 2) {
		why = append(why, fmt.Sprintf("%d deployable backends", len(back)))
		if len(services) >= 2 {
			why = append(why, fmt.Sprintf("%s/ holds %d services", in.servicesDir, len(services)))
		}
		if in.kubernetes {
			why = append(why, "Kubernetes manifests")
		}
		if in.composeBuilds >= 2 {
			why = append(why, fmt.Sprintf("compose builds %d images", in.composeBuilds))
		}
		return "microservices", confidence(len(why) >= 3, "high", "medium"), why
	}
	if len(modular) > 0 || modulith || (perModule && len(back) > 0) {
		if len(modular) > 0 {
			mods := strs(modular[0].get("modules"))
			why = append(why, fmt.Sprintf("%s has modules in %s (%s)", modular[0].str("name"), mods[0],
				strings.Join(mods[1:min(len(mods), 6)], ", ")))
		}
		if perModule {
			why = append(why, "one contract folder per module")
		}
		if len(bounds) > 0 {
			why = append(why, "boundary checks: "+strings.Join(bounds, ", "))
		}
		if modulith {
			why = append(why, "Spring Modulith")
		}
		return "modular-monolith", confidence(len(why) >= 2, "high", "medium"), why
	}
	if len(in.serverless) > 0 {
		deploy := "deployment config: " + strings.Join(in.serverless, ", ")
		if len(back) == 0 {
			return "serverless", "high", []string{deploy}
		}
		why = append(why, deploy)
	}
	if len(back) == 1 && back[0].str("layer") == "fullstack" {
		why = append(why, fmt.Sprintf("%s (%s) serves pages and data", back[0].str("name"), show(back[0].get("framework"))))
		return "fullstack-app", "high", why
	}
	if len(back) > 0 {
		why = append(why, fmt.Sprintf("%d backend%s, no module structure found", len(back), plural(len(back))))
		if len(back) >= 2 {
			why = append(why, "several backends without deployment config: could also be services")
		}
		return "monolith", confidence(len(back) == 1, "medium", "low"), why
	}
	if len(front) > 0 {
		return "frontend-only", "high", []string{fmt.Sprintf("%d frontend app%s, no backend in this repository", len(front), plural(len(front)))}
	}
	return "monolith", "low", []string{"no application manifest recognised"}
}

func confidence(yes bool, a, b string) string {
	if yes {
		return a
	}
	return b
}

// -- the scan ------------------------------------------------------------------------------

func firstFile(root string, pairs [][2]string) any {
	for _, p := range pairs {
		if anyFile(root, p[0]) {
			return p[1]
		}
	}
	return nil
}

func scan(root string) *Obj {
	root = resolve(root)
	found := units(root)
	cons := contracts(root, found)
	rootIsUnit := false
	for _, u := range found {
		rootIsUnit = rootIsUnit || u.str("path") == "."
	}
	cmds := scripts(root, rootIsUnit)
	cons.set("check", contractCheck(cmds, cons))
	bounds := boundaries(root, found)
	kind, sure, why := architecture(found, cons, scanInfra(root), bounds)
	var e2e any
	for _, n := range []string{"playwright.config.ts", "playwright.config.js", "cypress.config.ts", "cypress.config.js"} {
		here := anyFile(root, n)
		for _, u := range found {
			here = here || anyFile(under(root, u.str("path")), n)
		}
		if here {
			e2e, _, _ = strings.Cut(n, ".")
			break
		}
	}
	guides := []string{}
	for _, n := range []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md", ".cursorrules"} {
		if anyFile(root, n) {
			guides = append(guides, n)
		}
	}
	profile := obj(
		"agentack", "2.1", // the format of this profile, not a version of the skill
		"architecture", obj("kind", kind, "confidence", sure, "why", why),
		"units", found,
		"unclaimed", unclaimed(root, found),
		"contracts", cons,
		"commands", cmds,
		"data", data(root, found),
		"boundaries", bounds,
		"monorepo", firstFile(root, [][2]string{{"nx.json", "nx"}, {"turbo.json", "turbo"}, {"pnpm-workspace.yaml", "pnpm"},
			{"lerna.json", "lerna"}, {"go.work", "go-work"}, {"rush.json", "rush"}}),
		"e2e", e2e,
		"guide", guides,
	)
	// the same shapes a saved profile has when it is read back, so the two compare and merge alike
	return parseObject(dumps(profile))
}
