package backend

import (
	"reflect"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/internal/problem"
)

type fakeBackend struct{ name string }

func (f fakeBackend) Name() string            { return f.name }
func (f fakeBackend) Keys() []string          { return nil }
func (f fakeBackend) Candidates() []Candidate { return nil }
func (f fakeBackend) OwnedPrefixes() []string { return nil }
func (f fakeBackend) Decode(string, toml.Primitive, toml.MetaData, DecodeContext) (Entry, []problem.Problem) {
	return nil, nil
}
func (f fakeBackend) Command(Entry, Creds, []string) Command { return Command{} }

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
	Register(fakeBackend{"zz-b"})
	Register(fakeBackend{"zz-a"})
	if _, ok := Lookup("zz-a"); !ok {
		t.Error("Lookup failed")
	}
	if _, ok := Lookup("nope"); ok {
		t.Error("Lookup found an unregistered family")
	}
	if got := Names(); !reflect.DeepEqual(got, []string{"zz-a", "zz-b"}) {
		t.Errorf("Names = %v", got)
	}
	mustPanic(t, "duplicate", func() { Register(fakeBackend{"zz-a"}) })
	mustPanic(t, "empty", func() { Register(fakeBackend{""}) })
}
