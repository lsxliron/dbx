package all

import (
	"os"
	"reflect"
	"sort"
	"testing"

	"github.com/lsxliron/dbx/backend"
)

// TestEveryFamilyRegistered fails when a family directory exists under
// backend/ but isn't imported by all.go.
func TestEveryFamilyRegistered(t *testing.T) {
	entries, err := os.ReadDir("..")
	if err != nil {
		t.Fatal(err)
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && e.Name() != "all" {
			dirs = append(dirs, e.Name())
		}
	}
	sort.Strings(dirs)
	if got := backend.Names(); !reflect.DeepEqual(got, dirs) {
		t.Errorf("registered %v, directories %v", got, dirs)
	}
}
