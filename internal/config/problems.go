package config

import (
	"sort"
	"strings"

	"github.com/lsxliron/dbx/internal/problem"
)

// ProblemsError carries every problem found in a config file. It is wrapped
// in an exitcode.Error with code exitcode.Config.
type ProblemsError struct {
	Path     string
	Problems []problem.Problem // errors first, then warnings
}

func (e *ProblemsError) Error() string {
	return strings.Join(FormatAll(e.Path, e.Problems), "\n")
}

// FormatAll formats problems one per line, errors first, keeping the order
// within each severity.
func FormatAll(path string, probs []problem.Problem) []string {
	sorted := SortProblems(probs)
	out := make([]string, len(sorted))
	for i, p := range sorted {
		out[i] = p.String(path)
	}
	return out
}

// SortProblems returns errors first, then warnings, keeping the order within
// each severity.
func SortProblems(probs []problem.Problem) []problem.Problem {
	sorted := append([]problem.Problem(nil), probs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Severity < sorted[j].Severity })
	return sorted
}

func hasErrors(probs []problem.Problem) bool {
	for _, p := range probs {
		if p.Severity == problem.Error {
			return true
		}
	}
	return false
}

// Credential problems name the key and the rule, never the value.

func credNotString(where string) problem.Problem {
	return problem.Errorf(where, "must be a string")
}

func credPlainPassword(where string) problem.Problem {
	return problem.Errorf(where, "must be a reference such as \"<store>://<path>\"; dbx doesn't accept a password in the config file")
}

func credBadRef(where string, err error) problem.Problem {
	return problem.Errorf(where, "invalid reference: %v", err)
}

func credUnknownStore(where string, defined []string) problem.Problem {
	if len(defined) == 0 {
		return problem.Errorf(where, "refers to a secret store that isn't defined; no [secretStore.<name>] tables are defined")
	}
	return problem.Errorf(where, "refers to a secret store that isn't defined; defined stores: %s", strings.Join(defined, ", "))
}
