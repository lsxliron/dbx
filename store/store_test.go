package store

import (
	"errors"
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
)

type fakeStore struct{ kind string }

func (f fakeStore) Kind() string   { return f.kind }
func (f fakeStore) Keys() []string { return nil }
func (f fakeStore) Decode(string, toml.Primitive, toml.MetaData, backend.DecodeContext) (Instance, []problem.Problem) {
	return nil, nil
}

func mustPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Errorf("%s: no panic", name)
		}
	}()
	f()
}

func TestRegistry(t *testing.T) {
	Register(fakeStore{"zz-test-b"})
	Register(fakeStore{"zz-test-a"})
	if _, ok := Lookup("zz-test-a"); !ok {
		t.Error("Lookup failed")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("Lookup found an unregistered kind")
	}
	if got := Names(); !reflect.DeepEqual(got[len(got)-2:], []string{"zz-test-a", "zz-test-b"}) {
		t.Errorf("Names = %v", got)
	}
	mustPanic(t, "duplicate", func() { Register(fakeStore{"zz-test-a"}) })
	mustPanic(t, "empty", func() { Register(fakeStore{""}) })
}

func TestError(t *testing.T) {
	err := Errorf(ErrAuth, "store %s: no token", "v")
	if err.Error() != "store v: no token" || !errors.Is(err, ErrAuth) || errors.Is(err, ErrNotFound) {
		t.Errorf("Errorf = %v", err)
	}
}
