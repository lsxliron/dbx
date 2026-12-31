package mongodb

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/internal/secret"
)

func decode(t *testing.T, body string) (*Entry, []problem.Problem) {
	t.Helper()
	var raw struct{ DB map[string]toml.Primitive }
	md, err := toml.Decode("[db.x]\n"+body, &raw)
	if err != nil {
		t.Fatalf("toml: %v", err)
	}
	e, probs := MongoDB{}.Decode("x", raw.DB["x"], md, backend.DecodeContext{})
	if e == nil {
		return nil, probs
	}
	return e.(*Entry), probs
}

func mustDecode(t *testing.T, body string) *Entry {
	t.Helper()
	e, probs := decode(t, body)
	if len(probs) > 0 {
		t.Fatalf("unexpected problems: %+v", probs)
	}
	return e
}

func TestURL(t *testing.T) {
	tests := []struct {
		body, url, database string
		hosts               []string
	}{
		{`url = "mongodb://localhost"`, "mongodb://localhost/", "", []string{"localhost"}},
		{`url = "mongodb://localhost:27017/"`, "mongodb://localhost:27017/", "", []string{"localhost:27017"}},
		{`url = "mongodb://a:1,b:2,[::1]:3/app?replicaSet=rs0&authSource=admin"`,
			"mongodb://a:1,b:2,[::1]:3/app?replicaSet=rs0&authSource=admin", "app", []string{"a:1", "b:2", "[::1]:3"}},
		{`url = "mongodb+srv://cluster0.example.net/?retryWrites=true"`,
			"mongodb+srv://cluster0.example.net/?retryWrites=true", "", []string{"cluster0.example.net"}},
		{`url = "mongodb://h?tls=true"`, "mongodb://h/?tls=true", "", []string{"h"}},
		// database given apart from url.
		{"url = \"mongodb://h/?tls=true\"\ndatabase = \"my db\"", "mongodb://h/my%20db?tls=true", "my db", []string{"h"}},
		{`url = "mongodb://h/my%20db"`, "mongodb://h/my%20db", "my db", []string{"h"}},
	}
	for _, tt := range tests {
		e := mustDecode(t, tt.body)
		if got := e.URL(); got != tt.url {
			t.Errorf("%s: URL = %q, want %q", tt.body, got, tt.url)
		}
		if e.Database() != tt.database {
			t.Errorf("%s: database = %q, want %q", tt.body, e.Database(), tt.database)
		}
		var hosts []string
		for _, h := range e.Hosts() {
			hosts = append(hosts, h.String())
		}
		if !reflect.DeepEqual(hosts, tt.hosts) {
			t.Errorf("%s: hosts = %q, want %q", tt.body, hosts, tt.hosts)
		}
	}
}

func TestDecodeProblems(t *testing.T) {
	bad := map[string]string{
		``:                                                     "is required",
		`url = 5`:                                              "must be a string",
		`url = "localhost:27017"`:                              `must start with "mongodb://"`,
		`url = "postgres://h"`:                                 `must start with "mongodb://"`,
		`url = "mongodb://"`:                                   "has no host",
		`url = "mongodb:///db"`:                                "has no host",
		`url = "mongodb://u:p@h/"`:                             "must not contain a username or password",
		`url = "mongodb://u@h/"`:                               "must not contain a username or password",
		`url = "mongodb://u:pa/ss@h/"`:                         "must not contain a username or password",
		`url = "mongodb://u:pa?ss@h/"`:                         "must not contain a username or password",
		`url = "mongodb://h/?appName=a@b"`:                     "must not contain a username or password",
		`url = "mongodb://h:99999"`:                            "port must be",
		`url = "mongodb://h,,i"`:                               "empty host",
		`url = "mongodb://::1"`:                                "needs brackets",
		`url = "mongodb+srv://a,b"`:                            "one host name and no port",
		`url = "mongodb+srv://a:27017"`:                        "one host name and no port",
		`url = "mongodb://h/a/b"`:                              "must be one name",
		`url = "mongodb://h/?a=%zz"`:                           "invalid options",
		`url = "mongodb://h/?=x"`:                              "no name",
		`url = "mongodb://h/?tlsCertificateKeyFilePassword=x"`: "holds a secret",
		`url = "mongodb://h/?sslPEMKeyPassword=x"`:             "holds a secret",
		`url = "mongodb://h/?proxyHost=p&proxyPassword=x"`:     "holds a secret",
		`url = "mongodb+srv://127.0.0.1"`:                      "needs a DNS host name",
		`url = "mongodb+srv://[::1]"`:                          "needs a DNS host name",
		`url = "mongodb+srv://[fe80::1%25en0]"`:                "needs a DNS host name",
		`url = "mongodb://h/?authMechanism=MONGODB-AWS&authMechanismProperties=AWS_SESSION_TOKEN:x"`: "holds a secret",
		"url = \"mongodb://h/app\"\ndatabase = \"other\"":                                            "is also in url",
		"url = \"mongodb://h\"\ndatabase = \"\"":                                                     "must not be empty",
		"url = \"mongodb://h\"\ndatabase = 1":                                                        "must be a string",
		"url = \"mongodb://h\"\nusername = \"u\"":                                                    "both username and password",
		"url = \"mongodb://h\"\npassword = \"v://p#f\"":                                              "both username and password",
	}
	for body, want := range bad {
		_, probs := decode(t, body)
		if len(probs) != 1 || !strings.Contains(probs[0].Msg, want) {
			t.Errorf("%q: problems = %+v, want one containing %q", body, probs, want)
		}
	}
	// Options that only look like secrets are fine.
	mustDecode(t, `url = "mongodb://h/?authMechanism=MONGODB-AWS&authMechanismProperties=AWS_CREDENTIAL_PROVIDER:x"`)
	mustDecode(t, "url = \"mongodb://h\"\nusername = \"u\"\npassword = \"v://p#f\"")
	// IP addresses are fine with mongodb://, and a numeric-looking name with SRV.
	mustDecode(t, `url = "mongodb://127.0.0.1,[::1]:27018"`)
	mustDecode(t, `url = "mongodb+srv://1.example.net"`)
}

// TestCredentialsOnlyInEnv checks the URL and credentials reach mongosh
// only through its environment: argv is the fixed script.
func TestCredentialsOnlyInEnv(t *testing.T) {
	e := mustDecode(t, `url = "mongodb://h:1/app?authSource=admin"`)
	user, pass := secret.New("the-user"), secret.New("the-password")
	cmd := MongoDB{}.Command(e, backend.Creds{User: &user, Password: &pass}, []string{"--quiet"})
	want := []string{"--nodb", "--norc", "--shell", "--eval", Script, "--quiet"}
	if !reflect.DeepEqual(cmd.Args, want) {
		t.Errorf("args = %q\nwant   %q", cmd.Args, want)
	}
	for _, a := range cmd.Args {
		for _, s := range []string{"the-user", "the-password", "mongodb://", "authSource"} {
			if strings.Contains(a, s) {
				t.Errorf("argument %q holds %q", a, s)
			}
		}
	}
	got := map[string]string{}
	for k, v := range cmd.Env {
		got[k] = v.Reveal()
	}
	wantEnv := map[string]string{
		EnvURL:      "mongodb://h:1/app?authSource=admin",
		EnvUser:     "the-user",
		EnvPassword: "the-password",
	}
	if !reflect.DeepEqual(got, wantEnv) {
		t.Errorf("env = %v, want %v", got, wantEnv)
	}

	// No credentials: only the URL is set, and the script connects without them.
	cmd = MongoDB{}.Command(e, backend.Creds{}, nil)
	if len(cmd.Env) != 1 || cmd.Env[EnvURL].Reveal() == "" {
		t.Errorf("env without credentials = %v", cmd.Env)
	}
}

// TestScript checks the script reads the variables Command sets, deletes
// them, and is one line.
func TestScript(t *testing.T) {
	for _, s := range []string{EnvURL, EnvUser, EnvPassword} {
		if !strings.Contains(Script, "e."+s) || !strings.Contains(Script, "delete e."+s) {
			t.Errorf("the script doesn't read and delete %s", s)
		}
	}
	if strings.Contains(Script, "\n") {
		t.Error("the script has more than one line")
	}
	for _, p := range (MongoDB{}).OwnedPrefixes() {
		for _, s := range []string{EnvURL, EnvUser, EnvPassword} {
			if !strings.HasPrefix(s, p) {
				t.Errorf("%s isn't under the owned prefix %s", s, p)
			}
		}
	}
}

// TestProblemsDontQuoteURL checks no problem repeats part of a URL that
// may hold a password, whatever it looks like.
func TestProblemsDontQuoteURL(t *testing.T) {
	for _, u := range []string{
		"mongodb://u:SECRET/x@h/",
		"mongodb://u:SECRET?x@h/",
		"mongodb://u:SECRET@h:1/",
		"mongodb://SECRET:99999/",
		"mongodb://h,SECRET:x/",
		"mongodb://::SECRET/",
		"mongodb://h/?a=%zzSECRET",
		"mongodb://h/?tlsCertificateKeyFilePassword=SECRET",
		"mongodb+srv://SECRET:1/",
		"SECRET://h/",
	} {
		_, probs := decode(t, "url = "+strconv.Quote(u))
		if len(probs) == 0 {
			t.Errorf("%s: no problem", u)
		}
		for _, p := range probs {
			if strings.Contains(p.Msg, "SECRET") || strings.Contains(p.Where, "SECRET") {
				t.Errorf("%s: problem quotes the URL: %s: %s", u, p.Where, p.Msg)
			}
		}
	}
}
