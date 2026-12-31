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

func TestRedactURL(t *testing.T) {
	tests := map[string]string{
		"mongodb://u:p@h/db":                                           "mongodb://[redacted]@h/db",
		"mongodb://u@h":                                                "mongodb://[redacted]@h",
		"mongodb://u:pa/ss@h/db?x=1":                                   "mongodb://[redacted]",
		"mongodb://u:p@ss@h1,h2/":                                      "mongodb://[redacted]@h1,h2/",
		"mongodb+srv://u:p@c.example.net":                              "mongodb+srv://[redacted]@c.example.net",
		"mongodb://h/db?appName=a@b":                                   "mongodb://[redacted]",
		"mongodb://h/?appName=x@SECRET":                                "mongodb://[redacted]",
		"mongodb://u:pa?ss@h/":                                         "mongodb://[redacted]",
		"mongodb://h/?proxyHost=p&proxyPassword=SECRET":                "mongodb://h/?proxyHost=p&proxyPassword=[redacted]",
		"mongodb://h:27017/db":                                         "mongodb://h:27017/db",
		"http://localhost:8200":                                        "http://localhost:8200",
		"mongodb://h/?tlsCertificateKeyFilePassword=k-SECRET&tls=true": "mongodb://h/?tlsCertificateKeyFilePassword=[redacted]&tls=true",
		"mongodb://h/?SSLPEMKEYPASSWORD=k-SECRET":                      "mongodb://h/?SSLPEMKEYPASSWORD=[redacted]",
		"mongodb://h/?authMechanism=MONGODB-AWS&authMechanismProperties=AWS_SESSION_TOKEN:t-SECRET": "mongodb://h/?authMechanism=MONGODB-AWS&authMechanismProperties=[redacted]",
		"mongodb://h/?authMechanismProperties=AWS%5FSESSION%5FTOKEN:t-SECRET":                       "mongodb://h/?authMechanismProperties=[redacted]",
		"mongodb://h/?tls%43ertificateKeyFilePassword=k-SECRET":                                     "mongodb://h/?tls%43ertificateKeyFilePassword=[redacted]",
		"mongodb://h/?x=%zz-SECRET":                    "mongodb://h/?x=[redacted]",
		"mongodb://u:p@h/?sslPEMKeyPassword=k-SECRET":  "mongodb://[redacted]@h/?sslPEMKeyPassword=[redacted]",
		"mongodb://h/?authSource=admin&replicaSet=rs0": "mongodb://h/?authSource=admin&replicaSet=rs0",
		"not a url @ all":                              "not a url @ all",
	}
	for in, want := range tests {
		if got := redactURL(in); got != want {
			t.Errorf("redactURL(%q) = %q, want %q", in, got, want)
		}
	}
	out, _, _, err := Redact([]byte("[db.m]\nfamily = \"mongodb\"\nurl = \"mongodb://u:url-SECRET@h/\"\n" +
		"[secretStore.v]\nkind = \"vault\"\nurl = \"http://localhost:8200\"\n"))
	if err != nil || strings.Contains(string(out), "url-SECRET") || !strings.Contains(string(out), "http://localhost:8200") {
		t.Errorf("Redact = %s, %v", out, err)
	}
	tables, err := ParseTables([]byte("[db.m]\nfamily = \"mongodb\"\nurl = \"mongodb://u:url-SECRET@h/\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if text, err := tables.Entry("m"); err != nil || strings.Contains(text, "url-SECRET") || !strings.Contains(text, "[redacted]@h/") {
		t.Errorf("entry = %s, %v", text, err)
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

// TestTables checks one decode gives the same views as EntryTOML and
// StoreTOML, for any number of reads, and that the views stay redacted.
func TestTables(t *testing.T) {
	raw := []byte(`
[secretStore.v]
kind = "vault"
mountPath = "secret"

[db.a]
family = "postgres"
hosts = ["h"]
password = "plain-secret"
params = { password = "p2", sslmode = "disable" }

[db.b]
family = "postgres"
hosts = ["h"]
password = "v://x#p"
`)
	tables, err := ParseTables(raw)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ { // a second read sees the same text
		for _, alias := range []string{"a", "b"} {
			got, err := tables.Entry(alias)
			want, _ := EntryTOML(raw, alias)
			if err != nil || got != want || got == "" {
				t.Errorf("Entry(%q) = %q, %v; EntryTOML = %q", alias, got, err, want)
			}
		}
		got, err := tables.Store("v")
		want, _ := StoreTOML(raw, "v")
		if err != nil || got != want || !strings.Contains(got, `kind = "vault"`) {
			t.Errorf("Store = %q, %v; StoreTOML = %q", got, err, want)
		}
	}
	a, _ := tables.Entry("a")
	if strings.Contains(a, "plain-secret") || strings.Contains(a, "p2") || !strings.Contains(a, "[redacted]") {
		t.Errorf("not redacted:\n%s", a)
	}
	if b, _ := tables.Entry("b"); !strings.Contains(b, `password = "v://x#p"`) {
		t.Errorf("reference redacted:\n%s", b)
	}
	if _, err := tables.Entry("v"); err == nil {
		t.Error("Entry found a store")
	}
	if _, err := ParseTables([]byte("x = [")); err == nil {
		t.Error("bad TOML parsed")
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
