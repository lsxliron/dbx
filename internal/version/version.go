// Package version reports dbx's version from the build information the Go
// toolchain embeds in the binary.
package version

import (
	"regexp"
	"runtime/debug"
)

// String returns the version of the running binary: the module version for
// a build of a tagged commit (such as "v0.1.0"), otherwise "dev" and the
// short commit, with "-dirty" when the build had uncommitted changes (such
// as "dev 942bcd2-dirty"), or just "dev" without version-control
// information.
func String() string {
	bi, _ := debug.ReadBuildInfo()
	return fromBuildInfo(bi)
}

// pseudo matches a Go pseudo-version, which the toolchain makes for an
// untagged commit: v0.0.0-20261228181201-942bcd2aecc8.
var pseudo = regexp.MustCompile(`[-.](\d+\.)?\d{14}-[0-9a-f]{12}(\+dirty)?$`)

func fromBuildInfo(bi *debug.BuildInfo) string {
	if bi == nil {
		return "dev"
	}
	v := bi.Main.Version
	if v != "" && v != "(devel)" && !pseudo.MatchString(v) {
		return v
	}
	var rev string
	var dirty bool
	for _, s := range bi.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = s.Value
		case "vcs.modified":
			dirty = s.Value == "true"
		}
	}
	if rev == "" {
		return "dev"
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if dirty {
		rev += "-dirty"
	}
	return "dev " + rev
}
