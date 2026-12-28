package version

import (
	"runtime/debug"
	"testing"
)

func TestFromBuildInfo(t *testing.T) {
	vcs := func(rev, modified string) []debug.BuildSetting {
		return []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: modified}}
	}
	tests := []struct {
		name    string
		version string
		set     []debug.BuildSetting
		want    string
	}{
		{"tagged", "v0.1.0", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "false"), "v0.1.0"},
		{"tagged, uncommitted changes", "v0.1.0+dirty", vcs("942bcd2aecc8", "true"), "v0.1.0+dirty"},
		{"prerelease", "v1.2.0-rc.1", nil, "v1.2.0-rc.1"},
		{"pseudo-version", "v0.0.0-20261228181201-942bcd2aecc8", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "false"), "dev 942bcd2"},
		{"pseudo-version, dirty", "v0.0.0-20261228181201-942bcd2aecc8+dirty", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "true"), "dev 942bcd2-dirty"},
		{"pseudo-version after a tag", "v0.1.1-0.20261228181201-942bcd2aecc8", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "false"), "dev 942bcd2"},
		{"pseudo-version after a pre-release", "v0.1.0-rc.1.0.20261228181201-942bcd2aecc8", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "false"), "dev 942bcd2"},
		{"pseudo-version after a pre-release, dirty", "v0.1.0-rc.1.0.20261228181201-942bcd2aecc8+dirty", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "true"), "dev 942bcd2-dirty"},
		{"pre-release tag", "v0.1.0-rc.1", vcs("942bcd2aecc863585ddb31c3f9254a6564dc89aa", "false"), "v0.1.0-rc.1"},
		{"devel", "(devel)", vcs("abc", "false"), "dev abc"},
		{"no vcs", "(devel)", nil, "dev"},
		{"empty", "", nil, "dev"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			bi := &debug.BuildInfo{Main: debug.Module{Path: "github.com/lsxliron/dbx", Version: tt.version}, Settings: tt.set}
			if got := fromBuildInfo(bi); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
	if got := fromBuildInfo(nil); got != "dev" {
		t.Errorf("nil build info = %q", got)
	}
	if String() == "" {
		t.Error("String is empty")
	}
}
