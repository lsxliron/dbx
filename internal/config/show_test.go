package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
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

func TestEntryTOML(t *testing.T) {
	raw := []byte(`
[db.mydb1]
# a comment
database = "myPgDatabase"
params = { sslmode = "disable", connect_timeout = 5, "odd key" = true }
username = "myVault://db/mydb1#username"
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
password = "myVault://db/mydb1#password"
tags = ["dev", "it's \"quoted\""]
zeta = 1.5

[db.leaky]
family = "postgres"
password = "hunter2-SECRET"
creds = { password = "nested-SECRET" }
`)
	got, err := EntryTOML(raw, "mydb1")
	if err != nil {
		t.Fatal(err)
	}
	want := `[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
database = "myPgDatabase"
tags = ["dev", "it's \"quoted\""]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { connect_timeout = 5, "odd key" = true, sslmode = "disable" }
zeta = 1.5
`
	if got != want {
		t.Errorf("EntryTOML =\n%s\nwant\n%s", got, want)
	}
	// The output is valid TOML with the same values.
	var back map[string]any
	if _, err := toml.Decode(got, &back); err != nil {
		t.Errorf("output doesn't parse: %v", err)
	}

	leaky, err := EntryTOML(raw, "leaky")
	if err != nil || strings.Contains(leaky, "SECRET") || strings.Count(leaky, "[redacted]") != 2 {
		t.Errorf("leaky = %q, %v", leaky, err)
	}
	if _, err := EntryTOML(raw, "missing"); err == nil {
		t.Error("missing entry gave no error")
	}
	if _, err := EntryTOML([]byte("x = ["), "mydb1"); err == nil {
		t.Error("broken file gave no error")
	}
	if got, _ := EntryTOML([]byte("[db.\"my db\"]\nfamily = \"postgres\"\n"), "my db"); !strings.HasPrefix(got, `[db."my db"]`) {
		t.Errorf("quoted alias = %q", got)
	}
}

func TestStoreTOML(t *testing.T) {
	raw := []byte(`
[secretStore.myVault]
mountPath = "secret"
# a comment
url = "http://localhost:1234"
kvVersion = 2
kind = "vault"

[secretStore.myPass]
storeDir = "~/.password-store"
kind = "pass"
token = "hunter2"
password = "SECRET"
`)
	got, err := StoreTOML(raw, "myVault")
	if err != nil {
		t.Fatal(err)
	}
	want := "[secretStore.myVault]\nkind = \"vault\"\nurl = \"http://localhost:1234\"\nmountPath = \"secret\"\nkvVersion = 2\n"
	if got != want {
		t.Errorf("StoreTOML =\n%s\nwant\n%s", got, want)
	}
	// Unknown keys follow, sorted; a password is redacted.
	got, _ = StoreTOML(raw, "myPass")
	want = "[secretStore.myPass]\nkind = \"pass\"\nstoreDir = \"~/.password-store\"\npassword = \"[redacted]\"\ntoken = \"hunter2\"\n"
	if got != want {
		t.Errorf("StoreTOML =\n%s\nwant\n%s", got, want)
	}
	if _, err := StoreTOML(raw, "missing"); err == nil {
		t.Error("missing store gave no error")
	}
	// Stores and entries are separate sections.
	if _, err := EntryTOML(raw, "myVault"); err == nil {
		t.Error("EntryTOML found a store")
	}
}
