package agentack

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// Raster images through a provider's own CLI (experimental).

var imageMagic = []struct {
	magic  string
	format string
}{{"\x89PNG\r\n\x1a\n", "png"}, {"\xff\xd8\xff", "jpg"}, {"GIF8", "gif"}}

var imageExt = []string{".png", ".jpg", ".jpeg", ".webp", ".gif"}

// A path to an image in a CLI's answer: from the root on Unix, from a drive letter on Windows.
var (
	imagePath        = regexp.MustCompile("(?i)(/[^\\s`'\"<>]+\\.(?:png|jpe?g|webp|gif))")
	imagePathWindows = regexp.MustCompile("(?i)([a-z]:[\\\\/][^\\s`'\"<>]+\\.(?:png|jpe?g|webp|gif))")
)

// imageFormat is png / jpg / webp / gif when the file really is a raster image, else "".
func imageFormat(path string) string {
	fh, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer fh.Close()
	top := make([]byte, 16)
	n, _ := fh.Read(top)
	top = top[:n]
	if len(top) >= 12 && string(top[:4]) == "RIFF" && string(top[8:12]) == "WEBP" {
		return "webp"
	}
	for _, m := range imageMagic {
		if bytes.HasPrefix(top, []byte(m.magic)) {
			return m.format
		}
	}
	return ""
}

// imageProviders are the selected, working providers whose CLI can generate raster images, in
// the user's order.
func imageProviders(cfg *Obj) []string {
	var out []string
	for _, p := range usableProviders(cfg) {
		if providers[p].image {
			out = append(out, p)
		}
	}
	return out
}

// newImages lists the image files below these folders that changed since a moment, newest first.
func newImages(dirs []string, since time.Time, depth int) []string {
	type found struct {
		path string
		at   time.Time
	}
	var hits []found
	var look func(dir string, level int)
	look = func(dir string, level int) {
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			path := filepath.Join(dir, e.Name())
			st, err := os.Stat(path)
			switch {
			case err != nil:
			case st.IsDir() && level < depth:
				look(path, level+1)
			case st.Mode().IsRegular() && contains(imageExt, strings.ToLower(filepath.Ext(path))) && !st.ModTime().Before(since.Add(-time.Second)):
				hits = append(hits, found{path, st.ModTime()})
			}
		}
	}
	for _, dir := range dirs {
		look(dir, 0)
	}
	sort.SliceStable(hits, func(a, b int) bool { return hits[a].at.After(hits[b].at) })
	var out []string
	for _, h := range hits {
		out = append(out, h.path)
	}
	return out
}

// imageModel is the model a provider draws with: its build model, else the nearest it has.
func imageModel(cfg, state *Obj, name string) *Obj {
	gone := missingModels(state)
	for _, t := range []string{"S2", "S1", "S3", "S4"} {
		if spec := tierSpec(cfg, name, t); spec != nil && !gone[[2]string{name, spec.str("model")}] {
			return spec
		}
	}
	return nil
}

func imagePrompt(target, aspect, description string) string {
	if aspect != "" {
		aspect = "- Aspect ratio: " + aspect + "\n"
	}
	return "Generate exactly one raster image with your image generation tool.\n" +
		"- Do not write code, and do not draw it as SVG, HTML or with a script.\n" +
		"- Do not create, change or delete any other file.\n" +
		"- Save it as: " + target + "\n" +
		"  If your tool saves it somewhere else, leave it there and give the full path in your answer.\n" +
		aspect +
		"- Answer with the path of the image file and nothing else.\n\n" +
		"Image description:\n" + strings.TrimSpace(description) + "\n"
}

// mentionedImages are the image paths a CLI named in its answer.
func mentionedImages(text string) []string {
	found := imagePath.FindAllString(text, -1)
	if runtime.GOOS == "windows" {
		found = imagePathWindows.FindAllString(text, -1)
	}
	return found
}

// image generates one raster image through a provider's own CLI and saves it at outPath.
//
// It tries each image-capable provider in the user's order; a provider that returns no real
// image file is skipped. The error is a noModel when none of them delivers.
func image(project string, cfg *Obj, description, outPath, aspect string, timeout time.Duration) (*Obj, error) {
	names := imageProviders(cfg)
	if len(names) == 0 {
		return nil, noModelf("no selected provider can generate images (Codex and Antigravity can)")
	}
	fb := cfg.obj("limit_fallback")
	state := loadLimits()
	attempts := []*Obj{}
	for _, name := range names {
		prov := providers[name]
		if fb.truthy("enabled") {
			if ok, reason := availability(name, cfg, state); !ok {
				attempts = append(attempts, obj("provider", name, "outcome", reason))
				continue
			}
		}
		binary, spec := prov.find(cfg), imageModel(cfg, state, name)
		if binary == "" {
			attempts = append(attempts, obj("provider", name, "outcome", "not installed"))
			continue
		}
		if spec == nil {
			attempts = append(attempts, obj("provider", name, "outcome", "no model"))
			continue
		}
		runDir := filepath.Join(subDir(project, "images"), fmt.Sprintf("%s-image-%s", runStamp(), shortID()))
		check(os.Mkdir(runDir, 0o755))
		target := filepath.Join(runDir, "image.png")
		started := time.Now()
		outFile := filepath.Join(runDir, "last-message.txt")
		argv, stdin := prov.imageRun(binary, spec, imagePrompt(target, aspect, description), runDir, outFile)
		countCall(name)
		code, stdout, stderr, timedOut := runWorker(argv, stdin, runDir, timeout, runDir, 1)
		text, _ := prov.answer(stdout, outFile)
		evidence := strings.Join([]string{tail(stderr, 3000), tail(stdout, 3000), head(text, 2000)}, "\n")
		if hit := limitRx.FindString(evidence); code != 0 && hit != "" {
			markExhausted(name, hit, integer(fb.get("cooldown_minutes")))
			attempts = append(attempts, obj("provider", name, "outcome", "limit"))
			continue
		}
		var dirs []string
		if prov.imageDirs != nil {
			dirs = prov.imageDirs()
		}
		cands := append([]string{target}, newImages([]string{runDir}, started, 2)...)
		cands = append(append(cands, newImages(dirs, started, 3)...), mentionedImages(text)...)
		hit, format := "", ""
		for _, c := range cands {
			if format = imageFormat(c); isFile(c) && format != "" {
				hit = c
				break
			}
		}
		if hit == "" {
			outcome := "no image file produced"
			if timedOut {
				outcome = "timeout"
			}
			attempts = append(attempts, obj("provider", name, "model", spec.str("model"), "outcome", outcome))
			continue
		}
		dest := outPath
		if ext := filepath.Ext(dest); strings.ReplaceAll(strings.TrimLeft(strings.ToLower(ext), "."), "jpeg", "jpg") != format {
			dest = strings.TrimSuffix(dest, ext) + "." + format // never save a JPEG under a .png name
		}
		data, err := os.ReadFile(hit)
		check(err)
		check(os.MkdirAll(filepath.Dir(dest), 0o755))
		check(os.WriteFile(dest, data, 0o644))
		seconds := int(time.Since(started).Seconds() + 0.5)
		attempts = append(attempts, obj("provider", name, "model", spec.str("model"), "outcome", "done"))
		logEvent(project, "event", "image", "provider", name, "model", spec.str("model"), "path", dest, "seconds", seconds)
		return obj("ok", true, "path", dest, "format", format, "bytes", len(data), "provider", name,
			"model", spec.str("model"), "seconds", seconds, "renamed", dest != outPath, "attempts", attempts), nil
	}
	var why []string
	for _, a := range attempts {
		why = append(why, a.str("provider")+": "+a.str("outcome"))
	}
	return nil, noModelf("no image was produced: %s", strings.Join(why, "; "))
}
