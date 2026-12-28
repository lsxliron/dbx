package launch

import (
	"sort"
	"strings"

	"github.com/lsxliron/dbx/internal/secret"
)

// VaultPrefix is always removed from the client's environment, so a Vault
// token never reaches the database client.
const VaultPrefix = "VAULT_"

// BuildEnv returns the client's environment: inherited, minus every variable
// whose name starts with one of ownedPrefixes or with VAULT_, plus set, sorted
// by name. The result has no duplicate names.
func BuildEnv(inherited []string, ownedPrefixes []string, set map[string]secret.Value) []string {
	drop := append(append([]string(nil), ownedPrefixes...), VaultPrefix)
	seen := map[string]bool{}
	out := make([]string, 0, len(inherited)+len(set))
	for _, kv := range inherited {
		name, _, _ := strings.Cut(kv, "=")
		if seen[name] || hasAnyPrefix(name, drop) {
			continue
		}
		if _, overridden := set[name]; overridden {
			continue
		}
		seen[name] = true
		out = append(out, kv)
	}
	names := make([]string, 0, len(set))
	for n := range set {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		out = append(out, n+"="+set[n].Reveal())
	}
	return out
}

// RemovedNames lists the inherited names BuildEnv would drop, for --dry-run.
func RemovedNames(inherited []string, ownedPrefixes []string) []string {
	drop := append(append([]string(nil), ownedPrefixes...), VaultPrefix)
	var out []string
	for _, kv := range inherited {
		name, _, _ := strings.Cut(kv, "=")
		if hasAnyPrefix(name, drop) {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
