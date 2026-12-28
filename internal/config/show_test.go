package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "redact.toml"))
	if err != nil {
		t.Fatal(err)
	}
	out, _, _, err := Redact(raw)
	if err != nil {
		t.Fatalf("Redact: %v", err)
	}
	text := string(out)
	for _, leaked := range []string{"plain-SECRET", "dotted-SECRET", "quoted-SECRET", "inline-SECRET", "param-SECRET", "array-SECRET"} {
		if strings.Contains(text, leaked) {
			t.Errorf("output contains %q:\n%s", leaked, text)
		}
	}
	for _, kept := range []string{"myVault://db/mydb1#password", "readonly", "localhost:5432"} {
		if !strings.Contains(text, kept) {
			t.Errorf("output lost %q:\n%s", kept, text)
		}
	}
	if strings.Count(text, "[redacted]") != 6 {
		t.Errorf("redacted %d values, want 6:\n%s", strings.Count(text, "[redacted]"), text)
	}
}

func TestRedactBroken(t *testing.T) {
	out, line, col, err := Redact([]byte("[db.x]\npassword = \"hunter2\n"))
	if err == nil || out != nil || line != 2 || col == 0 {
		t.Errorf("Redact = %q, %d, %d, %v", out, line, col, err)
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error echoes the text: %v", err)
	}
}
