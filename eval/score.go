package main

import (
	"path"
	"sort"
	"strings"
)

// A partition maps each file to the label of the group it is in.
type partition map[string]int

// ari is the adjusted Rand index of two labelings of the same items (Hubert and Arabie, 1985).
// When both labelings put every item in one group, or both put every item in its own group, the
// index is undefined; it is 1 then, as in scikit-learn, because the two agree completely.
func ari(a, b []int) float64 {
	n := len(a)
	if n != len(b) {
		panic("ari: labelings of different length")
	}
	if n < 2 {
		return 1
	}
	pair := func(x int) float64 { return float64(x) * float64(x-1) / 2 }
	cells := map[[2]int]int{}
	rows, cols := map[int]int{}, map[int]int{}
	for i := range a {
		cells[[2]int{a[i], b[i]}]++
		rows[a[i]]++
		cols[b[i]]++
	}
	var index, sumRows, sumCols float64
	for _, c := range cells {
		index += pair(c)
	}
	for _, c := range rows {
		sumRows += pair(c)
	}
	for _, c := range cols {
		sumCols += pair(c)
	}
	expected := sumRows * sumCols / pair(n)
	most := (sumRows + sumCols) / 2
	if most == expected {
		return 1
	}
	return (index - expected) / (most - expected)
}

// labelsOf lists the labels of files in the given order.
func labelsOf(p partition, files []string) []int {
	out := make([]int, len(files))
	for i, f := range files {
		out[i] = p[f]
	}
	return out
}

// sameGrouping: do two partitions group these files identically (labels may differ)?
func sameGrouping(a, b partition, files []string) bool {
	ab, ba := map[int]int{}, map[int]int{}
	for _, f := range files {
		x, y := a[f], b[f]
		if v, ok := ab[x]; ok && v != y {
			return false
		}
		if v, ok := ba[y]; ok && v != x {
			return false
		}
		ab[x], ba[y] = y, x
	}
	return true
}

// groupCount is the number of distinct groups among these files.
func groupCount(p partition, files []string) int {
	seen := map[int]bool{}
	for _, f := range files {
		seen[p[f]] = true
	}
	return len(seen)
}

// fromGroups turns a list of groups of paths into a partition.
func fromGroups(groups [][]string) partition {
	p := partition{}
	for i, g := range groups {
		for _, f := range g {
			if _, has := p[f]; !has {
				p[f] = i
			}
		}
	}
	return p
}

// allInOne is the baseline that makes one commit of everything.
func allInOne(files []string) partition {
	p := partition{}
	for _, f := range files {
		p[f] = 0
	}
	return p
}

// byTopDir is the baseline that makes one commit per top-level directory; files at the root
// are one group.
func byTopDir(files []string) partition {
	p, ids := partition{}, map[string]int{}
	for _, f := range files {
		top := "."
		if i := strings.IndexByte(f, '/'); i >= 0 {
			top = f[:i]
		}
		if _, has := ids[top]; !has {
			ids[top] = len(ids)
		}
		p[f] = ids[top]
	}
	return p
}

// touch is one original commit's change to one file.
type touch struct {
	Commit int // index of the commit in the run, oldest first
	Lines  int // added plus deleted lines (0 for a binary file)
}

// truthOf assigns each file to the commit that changed the most lines in it, the earlier
// commit on a tie. It also returns the files that exactly one commit touched.
func truthOf(touches map[string][]touch) (partition, []string) {
	p := partition{}
	var single []string
	for f, ts := range touches {
		best := ts[0]
		owners := map[int]bool{}
		for _, t := range ts {
			owners[t.Commit] = true
			if t.Lines > best.Lines || (t.Lines == best.Lines && t.Commit < best.Commit) {
				best = t
			}
		}
		p[f] = best.Commit
		if len(owners) == 1 {
			single = append(single, f)
		}
	}
	sort.Strings(single)
	return p, single
}

// score is how one grouping compares with the truth on one case.
type score struct {
	ARI       float64  `json:"ari"`
	ARISingle *float64 `json:"ari_single_owner"` // nil when fewer than two such files
	Exact     bool     `json:"exact"`
	Groups    int      `json:"groups"`
}

func scoreOf(pred, truth partition, files, single []string) score {
	s := score{
		ARI:    ari(labelsOf(truth, files), labelsOf(pred, files)),
		Exact:  sameGrouping(pred, truth, files),
		Groups: groupCount(pred, files),
	}
	if len(single) >= 2 {
		v := ari(labelsOf(truth, single), labelsOf(pred, single))
		s.ARISingle = &v
	}
	return s
}

// resolveRenames follows a path through the renames made later in the run, so that a file
// edited under its old name counts under its final one.
func resolveRenames(p string, renames []map[string]string, from int) string {
	for i := from; i < len(renames); i++ {
		if to, ok := renames[i][p]; ok {
			p = to
		}
	}
	return path.Clean(p)
}
