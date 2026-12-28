package logging

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lsxliron/dbx/internal/secret"
)

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func newTest(t *testing.T) (*Logger, *bytes.Buffer, *bytes.Buffer, string) {
	t.Helper()
	state := filepath.Join(t.TempDir(), "state")
	var out, errb bytes.Buffer
	l := NewDefault(&out, &errb, envOf(map[string]string{"XDG_STATE_HOME": state}), "/nonexistent")
	l.now = func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) }
	return l, &out, &errb, filepath.Join(state, "dbx.log")
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	return string(b)
}

func TestDefaultPath(t *testing.T) {
	if p := DefaultPath(envOf(map[string]string{"XDG_STATE_HOME": "/s"}), "/h"); p != "/s/dbx.log" {
		t.Errorf("XDG: %q", p)
	}
	for _, env := range []map[string]string{nil, {"XDG_STATE_HOME": ""}, {"XDG_STATE_HOME": "rel"}} {
		if p := DefaultPath(envOf(env), "/h"); p != "/h/.local/state/dbx.log" {
			t.Errorf("%v: %q", env, p)
		}
	}
}

func TestCopiesLinesWithModes(t *testing.T) {
	l, out, errb, path := newTest(t)
	fmt.Fprint(l.Stdout(), "mydb1\tpostgres\x1b[1m bold\x1b[0m\npart")
	fmt.Fprintln(l.Stdout(), "ial")
	l.Info("connecting to mydb1 (postgres, localhost:5432)...")
	l.Warn("careful")

	if out.String() != "mydb1\tpostgres\x1b[1m bold\x1b[0m\npartial\n" {
		t.Errorf("stdout = %q", out.String())
	}
	if errb.String() != "dbx: connecting to mydb1 (postgres, localhost:5432)...\ndbx: warning: careful\n" {
		t.Errorf("stderr = %q", errb.String())
	}
	want := "2026-12-23T10:00:00Z stdout mydb1\tpostgres bold\n" +
		"2026-12-23T10:00:00Z stdout partial\n" +
		"2026-12-23T10:00:00Z stderr dbx: connecting to mydb1 (postgres, localhost:5432)...\n" +
		"2026-12-23T10:00:00Z stderr dbx: warning: careful\n"
	if got := read(t, path); got != want {
		t.Errorf("file =\n%s\nwant\n%s", got, want)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v", fi.Mode().Perm())
	}
	di, _ := os.Stat(filepath.Dir(path))
	if di.Mode().Perm() != 0o700 {
		t.Errorf("dir mode %v", di.Mode().Perm())
	}
}

func TestLevels(t *testing.T) {
	l, _, errb, path := newTest(t)
	l.Configure("warn", "", false)
	l.Info("hidden")
	l.Warn("shown")
	if strings.Contains(errb.String(), "hidden") || strings.Contains(read(t, path), "hidden") {
		t.Error("info message logged at level warn")
	}
	l.Configure("warn", "", true)
	l.WithField("store", "myVault").Debug("resolving")
	if !strings.Contains(errb.String(), "dbx: resolving store=myVault") {
		t.Errorf("verbose didn't enable debug: %q", errb.String())
	}
	l.Configure("bogus", "", false)
	if l.Level.String() != "info" {
		t.Errorf("bad level → %v", l.Level)
	}
}

func TestConfigureFile(t *testing.T) {
	l, _, _, defPath := newTest(t)
	custom := filepath.Join(t.TempDir(), "sub", "custom.log")
	l.Configure("info", custom, false)
	l.Info("hello")
	if !strings.Contains(read(t, custom), "dbx: hello") {
		t.Error("custom file not written")
	}
	if _, err := os.Stat(defPath); err == nil {
		t.Error("default file created although the config names another")
	}
	if l.Path() != custom {
		t.Errorf("Path = %q", l.Path())
	}
}

func TestUnwritableWarnsOnce(t *testing.T) {
	var out, errb bytes.Buffer
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	l := NewDefault(&out, &errb, envOf(map[string]string{"XDG_STATE_HOME": filepath.Join(blocker, "x")}), "/h")
	l.Info("one")
	l.Info("two")
	if n := strings.Count(errb.String(), "can't write the log file"); n != 1 {
		t.Errorf("%d warnings:\n%s", n, errb.String())
	}
	if !strings.Contains(errb.String(), "dbx: two") {
		t.Error("dbx stopped printing after the file failed")
	}
}

func TestCloseReopenAppends(t *testing.T) {
	l, _, _, path := newTest(t)
	l.Info("before")
	fmt.Fprint(l.Stderr(), "partial")
	l.Close()
	if !strings.Contains(read(t, path), "stderr partial") {
		t.Error("Close didn't flush a partial line")
	}
	l.Info("while closed")
	l.Reopen()
	l.Info("after")
	got := read(t, path)
	if !strings.Contains(got, "dbx: before") || !strings.Contains(got, "dbx: after") || strings.Contains(got, "while closed") {
		t.Errorf("file =\n%s", got)
	}
}

func TestSecretFieldRedacted(t *testing.T) {
	l, _, errb, path := newTest(t)
	l.Configure("debug", "", false)
	l.WithField("password", secret.New("hunter2-MARKER")).Debug("x")
	if strings.Contains(errb.String(), "hunter2") || strings.Contains(read(t, path), "hunter2") {
		t.Error("secret logged")
	}
	if !strings.Contains(errb.String(), "password=[redacted]") {
		t.Errorf("stderr = %q", errb.String())
	}
}

func TestStripANSI(t *testing.T) {
	cases := map[string]string{
		"\x1b[31mred\x1b[0m":                   "red",
		"\x1b]8;;http://x\x07link\x1b]8;;\x07": "link",
		"plain":                                "plain",
	}
	for in, want := range cases {
		if got := StripANSI(in); got != want {
			t.Errorf("StripANSI(%q) = %q", in, got)
		}
	}
}
