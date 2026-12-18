package main

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Known values, from the scikit-learn documentation of adjusted_rand_score and by hand.
func TestARIKnownValues(t *testing.T) {
	cases := []struct {
		a, b []int
		want float64
	}{
		{[]int{0, 0, 1, 1}, []int{0, 0, 1, 1}, 1},
		{[]int{0, 0, 1, 1}, []int{1, 1, 0, 0}, 1},         // labels do not matter
		{[]int{0, 0, 1, 2}, []int{0, 0, 1, 1}, 4.0 / 7.0}, // 0.571428…
		{[]int{0, 0, 1, 1}, []int{0, 0, 1, 2}, 4.0 / 7.0}, // symmetric
		{[]int{0, 0, 0, 0}, []int{0, 1, 2, 3}, 0},         // one group against all apart
		{[]int{0, 0, 1, 1}, []int{0, 1, 0, 1}, -0.5},      // worse than chance
		{[]int{0, 0, 0, 0}, []int{0, 0, 0, 0}, 1},         // undefined; agreement
		{[]int{0, 1, 2, 3}, []int{0, 1, 2, 3}, 1},         // undefined; agreement
		{[]int{0, 0, 0, 1, 1, 1}, []int{0, 0, 1, 1, 2, 2}, 0.24242424242424243},
		{[]int{0, 0, 0, 0, 1}, []int{0, 0, 0, 0, 0}, 0}, // one predicted group, truth two
	}
	for _, c := range cases {
		if got := ari(c.a, c.b); !near(got, c.want) {
			t.Errorf("ari(%v, %v) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestBaselinesAndExact(t *testing.T) {
	files := []string{"README.md", "go.mod", "cmd/a.go", "cmd/b.go", "docs/x.md"}
	top := byTopDir(files)
	if top["README.md"] != top["go.mod"] || top["cmd/a.go"] != top["cmd/b.go"] || top["cmd/a.go"] == top["docs/x.md"] {
		t.Fatalf("byTopDir grouped wrongly: %v", top)
	}
	if groupCount(top, files) != 3 || groupCount(allInOne(files), files) != 1 {
		t.Fatal("wrong group counts")
	}
	a := fromGroups([][]string{{"README.md", "go.mod"}, {"cmd/a.go", "cmd/b.go"}, {"docs/x.md"}})
	if !sameGrouping(a, top, files) || sameGrouping(a, allInOne(files), files) {
		t.Fatal("sameGrouping is wrong")
	}
}

func TestTruthOfMultiTouchedFiles(t *testing.T) {
	touches := map[string][]touch{
		"a.go": {{0, 10}},
		"b.go": {{0, 3}, {1, 7}}, // more lines in the later commit
		"c.go": {{0, 5}, {2, 5}}, // a tie goes to the earlier commit
		"d.go": {{2, 1}, {2, 4}}, // one commit, listed twice: still one owner
	}
	p, single := truthOf(touches)
	if p["a.go"] != 0 || p["b.go"] != 1 || p["c.go"] != 0 || p["d.go"] != 2 {
		t.Fatalf("truth = %v", p)
	}
	if len(single) != 2 || single[0] != "a.go" || single[1] != "d.go" {
		t.Fatalf("single owners = %v", single)
	}
}

func TestScoreOf(t *testing.T) {
	files := []string{"a", "b", "c", "d"}
	truth := partition{"a": 0, "b": 0, "c": 1, "d": 1}
	s := scoreOf(allInOne(files), truth, files, []string{"a", "c"})
	if s.ARI != 0 || s.Exact || s.Groups != 1 || s.ARISingle == nil || *s.ARISingle != 0 {
		t.Fatalf("all in one: %+v", s)
	}
	s = scoreOf(partition{"a": 5, "b": 5, "c": 2, "d": 2}, truth, files, []string{"a"})
	if s.ARI != 1 || !s.Exact || s.Groups != 2 || s.ARISingle != nil {
		t.Fatalf("exact: %+v", s)
	}
}

func TestResolveRenames(t *testing.T) {
	renames := []map[string]string{{"old.go": "mid.go"}, {}, {"mid.go": "new.go"}}
	if got := resolveRenames("old.go", renames, 0); got != "new.go" {
		t.Fatalf("got %s", got)
	}
	if got := resolveRenames("mid.go", renames, 1); got != "new.go" {
		t.Fatalf("got %s", got)
	}
	if got := resolveRenames("old.go", renames, 3); got != "old.go" {
		t.Fatalf("got %s", got)
	}
}
