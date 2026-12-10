package agentack

import (
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"unicode/utf8"
)

// failure is an error that ends the command: Main prints it and exits with 1.
type failure struct{ err error }

// check stops the command on an error nothing can be done about (a file that cannot be written).
func check(err error) {
	if err != nil {
		panic(failure{err})
	}
}

// head and tail cut by characters, not bytes, so a cut never lands inside a letter.
func head(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func tail(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[len(r)-n:])
}

// oneLine folds every run of white space into one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// lines splits on every kind of line end and gives no empty last line.
func lines(s string) []string {
	s = unixLines(s)
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// unixLines turns Windows and old Mac line ends into "\n".
func unixLines(s string) string {
	if !strings.Contains(s, "\r") {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// readText reads a text file with "\n" line ends; ok is false when it cannot be read.
func readText(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	return unixLines(strings.ToValidUTF8(string(data), "�")), true
}

// readHead is readText for the first `limit` characters; "" when the file cannot be read.
func readHead(path string, limit int) string {
	fh, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer fh.Close()
	data, _ := io.ReadAll(io.LimitReader(fh, int64(limit)*4)) // a character is at most four bytes
	return head(unixLines(strings.ToValidUTF8(string(data), "\uFFFD")), limit)
}

func writeText(path, content string) {
	check(os.WriteFile(path, []byte(content), 0o644))
}

func isFile(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// or gives a sentence or a table cell something to show when there is nothing.
func or(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// round1 rounds to one decimal place.
func round1(f float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(f, 'f', 1, 64), 64)
	return r
}

// percent rounds a usage figure for a sentence (halves go to the even number).
func percent(f float64) int { return int(math.RoundToEven(f)) }

// quoted shows a value the user typed, in single quotes, inside an error message.
func quoted(s string) string {
	if strings.Contains(s, "'") && !strings.Contains(s, `"`) {
		return `"` + s + `"`
	}
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", `\'`) + "'"
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
