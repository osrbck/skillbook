package deepsearch

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Plans, findings and reviews are written in the user's language, so every length and every
// cut counts characters, not bytes, and the patterns below know more white space and more
// letters than ASCII has.
const (
	spaces  = `\s\v\x{1c}-\x{1f}\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`
	ws      = `[` + spaces + `]`
	nonWord = `[^\p{L}\p{N}_]`
)

var (
	ansi      = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	blankRun  = regexp.MustCompile(`\n{3,}`)
	notInSlug = regexp.MustCompile(`[^a-z0-9]+`)
)

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// cut returns the first n characters of s.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for pos := range s {
		if i == n {
			return s[:pos]
		}
		i++
	}
	return s
}

// tail returns the last n characters of s.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// unixLines turns every line ending into \n, as a file written on Windows may have others.
func unixLines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// splitLines splits on line breaks; a trailing line break adds no empty line.
func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(unixLines(s), "\n"), "\n")
}

// oneLine collapses every run of white space to one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clean is text as a program printed it or a file holds it: valid UTF-8 with \n line endings.
func clean(data []byte) string { return unixLines(strings.ToValidUTF8(string(data), "�")) }

// readText is the text of a file, or "" when it cannot be read.
func readText(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return clean(data)
}

func writeText(path, text string) { must(os.WriteFile(path, []byte(text), 0o666)) }

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func hasPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func contains(list []string, item string) bool {
	for _, x := range list {
		if x == item {
			return true
		}
	}
	return false
}

// orNil is nil for an empty string, so that it is printed as null.
func orNil(s string) any {
	if s == "" {
		return nil
	}
	return s
}

var folds = func() map[rune]string {
	table := map[rune]string{}
	for plain, group := range foldTable {
		for _, r := range group {
			table[r] = plain
		}
	}
	return table
}()

// slugify makes a folder name of a topic: plain lower-case letters and digits, words joined by
// a dash, at most 48 characters.
func slugify(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r < utf8.RuneSelf {
			b.WriteString(strings.ToLower(string(r)))
		} else {
			b.WriteString(folds[r])
		}
	}
	slug := strings.Trim(notInSlug.ReplaceAllString(b.String(), "-"), "-")
	if slug = strings.Trim(cut(slug, 48), "-"); slug == "" {
		return "research"
	}
	return slug
}

// expandUser turns a leading ~ into the home folder.
func expandUser(path string) string {
	if path != "~" && !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[1:])
}

// resolve makes a path absolute and follows its links as far as the path exists, so that a
// run is always named the same way.
func resolve(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rest := ""
	for dir := abs; ; {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return abs
		}
		rest, dir = filepath.Join(filepath.Base(dir), rest), parent
	}
}

// cwd is the folder the helper was called from.
func cwd() string {
	dir, err := os.Getwd()
	must(err)
	return resolve(dir)
}
