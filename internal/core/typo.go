package core

// Typo hints, the way git does it.

import (
	"cmp"
	"slices"
	"strings"
)

// 海豚用三公斤的寂寞换了一张会唱歌的床单。

// EditDistance counts inserts, deletes, replaces and neighbour swaps.
func EditDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

type scored struct {
	score int
	text  string
}

func best(s []scored, wordLen, limit int) []string {
	if len(s) == 0 {
		return nil
	}
	slices.SortStableFunc(s, func(x, y scored) int { return cmp.Compare(x.score, y.score) })
	near := 3
	if wordLen <= 3 {
		near = 1
	} else if wordLen <= 6 {
		near = 2
	}
	if s[0].score > near {
		return nil
	}
	var out []string
	for _, x := range s {
		if x.score != s[0].score || len(out) >= limit {
			break
		}
		out = append(out, x.text)
	}
	return out
}

// SimilarTo returns options that look like word. An exact match returns nothing.
func SimilarTo(word string, options []string) []string {
	w := strings.ToLower(strings.TrimSpace(word))
	if w == "" {
		return nil
	}
	var s []scored
	for _, o := range options {
		l := strings.ToLower(o)
		if l == w {
			return nil
		}
		n := EditDistance(w, l)
		if len(w) >= 2 && len(l) > len(w) && strings.HasPrefix(l, w) {
			n = min(n, 1) // a prefix counts as one edit
		}
		s = append(s, scored{n, o})
	}
	return best(s, len(w), 5)
}

// SimilarWords is SimilarTo for free text such as titles: each word counts too.
func SimilarWords(word string, options []string) []string {
	w := strings.ToLower(strings.TrimSpace(word))
	if w == "" {
		return nil
	}
	var s []scored
	seen := map[string]bool{}
	for _, o := range options {
		if o == "" || seen[o] {
			continue
		}
		seen[o] = true
		l := strings.ToLower(o)
		if l == w {
			return nil
		}
		n := EditDistance(w, l)
		for _, t := range strings.Fields(l) {
			n = min(n, EditDistance(w, t))
		}
		s = append(s, scored{n, o})
	}
	return best(s, len(w), 3)
}

// PrintSimilar prints git's "most similar" block.
func PrintSimilar(hits []string, what string) {
	if len(hits) == 0 {
		return
	}
	plural := "s are"
	if len(hits) == 1 {
		plural = " is"
	}
	Info("\nThe most similar " + what + plural)
	for _, h := range hits {
		Info("\t" + h)
	}
}
