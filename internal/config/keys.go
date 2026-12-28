package config

import (
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/internal/problem"
)

// checkKeys walks every key in the file and reports keys that aren't known for
// their table. known returns the valid keys for a table path (such as
// ["db", "mydb1"]), and false when the table's contents aren't checked.
//
// The TOML library matches struct fields case-insensitively, so this check is
// what catches "mountpath" for "mountPath".
func checkKeys(md toml.MetaData, known func(table []string) ([]string, bool)) []problem.Problem {
	var probs []problem.Problem
	for _, key := range md.Keys() {
		if len(key) == 0 {
			continue
		}
		table, name := key[:len(key)-1], key[len(key)-1]
		valid, check := known(table)
		if !check || contains(valid, name) {
			continue
		}
		where := strings.Join(key, ".")
		if s := suggest(name, valid); s != "" {
			probs = append(probs, problem.Errorf(where, "unknown key %q; did you mean %q?", name, s))
		} else {
			probs = append(probs, problem.Errorf(where, "unknown key %q; valid keys: %s", name, strings.Join(valid, ", ")))
		}
	}
	return probs
}

// suggest returns the valid key nearest to name (case ignored), if it is
// within edit distance 2.
func suggest(name string, valid []string) string {
	best, bestDist := "", 3
	for _, v := range valid {
		if d := levenshtein(strings.ToLower(name), strings.ToLower(v)); d < bestDist {
			best, bestDist = v, d
		}
	}
	return best
}

func levenshtein(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Suggest returns the entry of valid nearest to name (case ignored), if it is
// within edit distance 2, else "".
func Suggest(name string, valid []string) string { return suggest(name, valid) }
