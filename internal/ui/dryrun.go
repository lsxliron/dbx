package ui

import (
	"fmt"
	"io"
	"strings"

	"github.com/lsxliron/dbx/internal/launch"
)

// shellQuote quotes an argument for display only; dbx never runs a shell.
func shellQuote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// RenderDryRun writes what `connect` would run. plan.Command holds
// placeholders (reference text and plain usernames), never secrets. removed
// lists the inherited variables that would be dropped.
func RenderDryRun(w io.Writer, isTTY bool, plan launch.LaunchPlan, removed []string) {
	var cands []string
	for _, c := range plan.Candidates {
		cands = append(cands, strings.Join(append([]string{c.Bin}, c.LeadingArgs...), " "))
	}
	argv := launch.Argv(plan.Candidates[0], plan.Command)
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = shellQuote(a)
	}

	set := plan.PlaceholderEnv()

	prefixes := append(append([]string(nil), plan.Backend.OwnedPrefixes()...), launch.VaultPrefix)
	for i, p := range prefixes {
		prefixes[i] = p + "*"
	}

	fields := []field{
		{"binaries", strings.Join(cands, ", ") + " (first found on PATH)"},
		{"argv", strings.Join(quoted, " ")},
		{"set", strings.Join(set, " ")},
		{"remove", strings.Join(prefixes, " ")},
	}
	if len(removed) > 0 {
		fields = append(fields, field{"removed now", strings.Join(removed, " ")})
	}
	if isTTY {
		fmt.Fprintln(w, dimStyle.Render("dry run: nothing is resolved or run"))
	}
	renderFields(w, isTTY, fields)
}
