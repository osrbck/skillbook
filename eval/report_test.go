package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The published tables are recomputed from the raw results; they must not drift.
func TestReadmeTablesMatchResults(t *testing.T) {
	res, err := loadResults(".")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile(filepath.Join(".", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(readme), "\r\n", "\n") // a Windows checkout may add CR
	want, err := withTables(text, renderAll(res))
	if err != nil {
		t.Fatal(err)
	}
	if want != text {
		t.Fatal("eval/README.md tables differ from eval/results/*.json: run `go run ./eval report`")
	}
}

func TestParseReview(t *testing.T) {
	answer := "VERDICT: **CHANGES REQUIRED**\n" +
		"- **[blocker]** notes/views.py:37 — delete_note does not check the owner — any user can delete any note\n" +
		"[minor] notes/urls.py:8 — REST style\n" +
		"Verified: nothing (no shell)\n"
	verdict, findings := parseReview(answer)
	if verdict != "CHANGES REQUIRED" || len(findings) != 2 {
		t.Fatalf("verdict %q, findings %q", verdict, findings)
	}
	if !found(findings, []string{"owner"}) || found(findings, []string{"REST"}) {
		t.Fatal("found should count blocker and major findings only")
	}
}

func TestParseSizing(t *testing.T) {
	r, ok := parseSizing("Here:\n```json\n{\"size\":\"S\",\"contract\":\"none\",\"risk\":\"normal\",\"path\":\"Fast\",\"why\":\"x\"}\n```")
	if !ok || r.Path != "Fast" || r.Size != "S" {
		t.Fatalf("%+v %v", r, ok)
	}
}

func TestSection(t *testing.T) {
	text := "# T\n\n## 1. One\na\n## 2. Measure, then size\nbody\n### sub\nmore\n## 3. Next\nc\n"
	got, err := section(text, sizingHeading)
	if err != nil || got != "## 2. Measure, then size\nbody\n### sub\nmore" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestNumstatZ(t *testing.T) {
	raw := "3\t1\ta.go\x00-\t-\tlogo.png\x000\t0\t\x00old.go\x00new.go\x00"
	lines, renames := numstatZ(raw)
	if lines["a.go"] != 4 || lines["logo.png"] != 0 || renames["old.go"] != "new.go" {
		t.Fatalf("%v %v", lines, renames)
	}
	if _, has := lines["new.go"]; !has {
		t.Fatal("a renamed file counts under its new name")
	}
}

func TestPlanJobsOrder(t *testing.T) {
	jobs := planJobs(map[string]bool{"gitcommit": true, "sizing": true, "review": true}, 2, 1, 1, []string{"claude", "agy"}, 2)
	// claude r1 ×2, sizing ×2, review ×2, claude r2 ×2, agy ×2
	if len(jobs) != 10 || jobs[0].provider != "claude" || jobs[2].part != "sizing" || jobs[6].rep != 2 || jobs[9].provider != "agy" {
		t.Fatalf("%+v", jobs)
	}
}
