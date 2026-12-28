package pass

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/store"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func decode(t *testing.T, body string, env map[string]string, home string) (*Instance, []problem.Problem) {
	t.Helper()
	var raw struct {
		SecretStore map[string]toml.Primitive `toml:"secretStore"`
	}
	md, err := toml.Decode("[secretStore.p]\nkind = \"pass\"\n"+body, &raw)
	if err != nil {
		t.Fatalf("toml: %v", err)
	}
	in, probs := Pass{}.Decode("p", raw.SecretStore["p"], md, backend.DecodeContext{Env: envOf(env), Home: home})
	return in.(*Instance), probs
}

// fakePass writes a shell script that records its args and environment, then
// prints the given output and exits with the given code.
func fakePass(t *testing.T, output string, code int) (bin, logFile string) {
	t.Helper()
	dir := t.TempDir()
	bin = filepath.Join(dir, "pass")
	logFile = filepath.Join(dir, "log")
	outFile := filepath.Join(dir, "out")
	if err := os.WriteFile(outFile, []byte(output), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n" +
		"echo \"args:$*\" >> '" + logFile + "'\n" +
		"env | grep -c '^PASSWORD_STORE_DIR=' | sed 's/^/count:/' >> '" + logFile + "'\n" +
		"echo \"dir:$PASSWORD_STORE_DIR\" >> '" + logFile + "'\n" +
		"cat '" + outFile + "'\n" +
		"exit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin, logFile
}

// setup returns an instance whose store directory holds the given entries.
func setup(t *testing.T, bin string, entries ...string) *Instance {
	t.Helper()
	dir := t.TempDir()
	for _, e := range entries {
		p := filepath.Join(dir, e+".gpg")
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	in, probs := decode(t, `storeDir = "`+dir+`"`, nil, "/home/u")
	if len(probs) > 0 {
		t.Fatalf("problems: %+v", probs)
	}
	in.passBin = func() (string, error) { return bin, nil }
	in.environ = func() []string { return []string{"PATH=/usr/bin:/bin", "PASSWORD_STORE_DIR=/elsewhere"} }
	in.stdin, in.stderr = nil, nil
	return in
}

func resolveOne(t *testing.T, in *Instance, path string) (string, error) {
	t.Helper()
	r, err := in.ParseRef(path)
	if err != nil {
		t.Fatalf("ParseRef: %v", err)
	}
	got, err := in.Resolve(context.Background(), []store.Ref{r, r})
	if err != nil {
		return "", err
	}
	return got[r.Key()].Reveal(), nil
}

func TestReadFirstLine(t *testing.T) {
	tests := []struct{ output, want string }{
		{"hunter2\nuser: alice\n", "hunter2"},
		{"hunter2\r\nmore\r\n", "hunter2"},
		{"no newline", "no newline"},
	}
	for _, tt := range tests {
		bin, logFile := fakePass(t, tt.output, 0)
		in := setup(t, bin, "work/ch")
		got, err := resolveOne(t, in, "work/ch")
		if err != nil || got != tt.want {
			t.Errorf("output %q: got %q, %v", tt.output, got, err)
		}
		log, _ := os.ReadFile(logFile)
		if strings.Count(string(log), "args:") != 1 {
			t.Errorf("pass ran %d times for one path", strings.Count(string(log), "args:"))
		}
		if !strings.Contains(string(log), "args:show -- work/ch") {
			t.Errorf("args: %s", log)
		}
		if !strings.Contains(string(log), "count:1") || !strings.Contains(string(log), "dir:"+in.dir) {
			t.Errorf("PASSWORD_STORE_DIR not replaced exactly once: %s", log)
		}
	}
}

func TestFailures(t *testing.T) {
	bin, _ := fakePass(t, "\nsecond line\n", 0)
	if _, err := resolveOne(t, setup(t, bin, "e"), "e"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("empty first line: %v", err)
	}

	bin, logFile := fakePass(t, "x\n", 0)
	in := setup(t, bin, "folder/entry")
	if _, err := resolveOne(t, in, "folder"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("folder path: %v", err)
	}
	if _, err := os.Stat(logFile); err == nil {
		t.Error("pass ran for a missing entry")
	}

	bin, _ = fakePass(t, "", 2)
	if _, err := resolveOne(t, setup(t, bin, "e"), "e"); !errors.Is(err, store.ErrAuth) {
		t.Errorf("non-zero exit: %v", err)
	}

	in = setup(t, "", "e")
	in.passBin = func() (string, error) { return "", errors.New("not found") }
	if _, err := resolveOne(t, in, "e"); !errors.Is(err, store.ErrUnavailable) {
		t.Errorf("missing binary: %v", err)
	}
}

func TestDirectory(t *testing.T) {
	tests := []struct {
		body string
		env  map[string]string
		want string
	}{
		{`storeDir = "~/secrets"`, nil, "/home/u/secrets"},
		{`storeDir = "/abs/dir/"`, map[string]string{"PASSWORD_STORE_DIR": "/env"}, "/abs/dir"},
		{``, map[string]string{"PASSWORD_STORE_DIR": "/env"}, "/env"},
		{``, map[string]string{"PASSWORD_STORE_DIR": ""}, "/home/u/.password-store"},
		{``, nil, "/home/u/.password-store"},
	}
	for _, tt := range tests {
		in, probs := decode(t, tt.body, tt.env, "/home/u")
		if len(probs) > 0 || in.Location() != tt.want {
			t.Errorf("%q: %q, %+v; want %q", tt.body, in.Location(), probs, tt.want)
		}
	}
	for _, bad := range []string{`storeDir = "relative/dir"`, `storeDir = 3`} {
		if _, probs := decode(t, bad, nil, "/home/u"); len(probs) != 1 {
			t.Errorf("%q: problems %+v", bad, probs)
		}
	}
}

func TestParseRef(t *testing.T) {
	in, _ := decode(t, "", nil, "/home/u")
	r, err := in.ParseRef("work/clickhouse/analytics")
	if err != nil || r.String() != "p://work/clickhouse/analytics" || r.Key().Field != "" {
		t.Errorf("ParseRef = %v, %v", r, err)
	}
	for _, bad := range []string{"work/../x", "a#b", "", "/a"} {
		if _, err := in.ParseRef(bad); err == nil {
			t.Errorf("ParseRef(%q) succeeded", bad)
		}
	}
	if in.Kind() != "pass" || in.Name() != "p" {
		t.Error("Kind/Name")
	}
}

func TestExpandHome(t *testing.T) {
	cases := map[string]string{"~": "/h", "~/a": "/h/a", "/x": "/x", "~user/x": "~user/x"}
	for in, want := range cases {
		if got := ExpandHome(in, "/h"); got != want {
			t.Errorf("ExpandHome(%q) = %q", in, got)
		}
	}
}
