package vault

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/hashicorp/vault/api/tokenhelper"

	"github.com/lsxliron/dbx/backend"
	"github.com/lsxliron/dbx/internal/problem"
	"github.com/lsxliron/dbx/store"
)

const secretValue = "s3cr3t-VALUE-MARKER"

// fakeVault imitates the Vault endpoints dbx uses.
type fakeVault struct {
	mu         sync.Mutex
	version    string // options.version reported by the mount lookup; "" omits it
	denyMount  bool
	lookupOK   bool
	routes     map[string]func(w http.ResponseWriter) // path → handler, for reads
	requests   map[string]int
	lastTokens []string
}

func newFake() *fakeVault {
	return &fakeVault{version: "2", lookupOK: true, routes: map[string]func(http.ResponseWriter){}, requests: map[string]int{}}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (f *fakeVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests[r.URL.Path]++
	f.lastTokens = append(f.lastTokens, r.Header.Get("X-Vault-Token"))
	f.mu.Unlock()
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/sys/internal/ui/mounts/"):
		if f.denyMount {
			writeJSON(w, 403, map[string]any{"errors": []string{"permission denied"}})
			return
		}
		opts := map[string]any{}
		if f.version != "" {
			opts["version"] = f.version
		}
		writeJSON(w, 200, map[string]any{"data": map[string]any{"type": "kv", "options": opts}})
	case r.URL.Path == "/v1/auth/token/lookup-self":
		if f.lookupOK {
			writeJSON(w, 200, map[string]any{"data": map[string]any{"id": "x"}})
		} else {
			writeJSON(w, 403, map[string]any{"errors": []string{"permission denied"}})
		}
	default:
		if h, ok := f.routes[r.URL.Path]; ok {
			h(w)
			return
		}
		writeJSON(w, 404, map[string]any{"errors": []string{}})
	}
}

func (f *fakeVault) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[path]
}

func v2Secret(data map[string]any) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		writeJSON(w, 200, map[string]any{"data": map[string]any{"data": data, "metadata": map[string]any{"version": 1}}})
	}
}

func v1Secret(data map[string]any) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) { writeJSON(w, 200, map[string]any{"data": data}) }
}

type fakeHelper struct {
	token string
	err   error
}

func (h fakeHelper) Path() string         { return "fake" }
func (h fakeHelper) Erase() error         { return nil }
func (h fakeHelper) Get() (string, error) { return h.token, h.err }
func (h fakeHelper) Store(string) error   { return nil }

func envOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func decode(t *testing.T, body string, env map[string]string) (*Instance, []problem.Problem) {
	t.Helper()
	var raw struct {
		SecretStore map[string]toml.Primitive `toml:"secretStore"`
	}
	md, err := toml.Decode("[secretStore.v]\n"+body, &raw)
	if err != nil {
		t.Fatalf("toml: %v", err)
	}
	in, probs := Vault{}.Decode("v", raw.SecretStore["v"], md, backend.DecodeContext{Env: envOf(env), Home: "/home/u"})
	return in.(*Instance), probs
}

// instance builds an Instance pointed at srv with VAULT_TOKEN set.
func instance(t *testing.T, srv *httptest.Server, extra string) *Instance {
	t.Helper()
	in, probs := decode(t, `url = "`+srv.URL+`"`+"\nmountPath = \"secret\"\n"+extra, map[string]string{"VAULT_TOKEN": "tok"})
	if len(probs) > 0 {
		t.Fatalf("problems: %+v", probs)
	}
	in.helper = func() (tokenhelper.TokenHelper, error) { return nil, errors.New("helper must not be used") }
	return in
}

func refs(t *testing.T, in *Instance, texts ...string) []store.Ref {
	t.Helper()
	var out []store.Ref
	for _, s := range texts {
		r, err := in.ParseRef(s)
		if err != nil {
			t.Fatalf("ParseRef(%q): %v", s, err)
		}
		out = append(out, r)
	}
	return out
}

func resolve(t *testing.T, in *Instance, texts ...string) (map[store.RefKey]string, error) {
	t.Helper()
	got, err := in.Resolve(context.Background(), refs(t, in, texts...))
	if err != nil {
		if strings.Contains(err.Error(), secretValue) {
			t.Errorf("error contains the secret: %v", err)
		}
		return nil, err
	}
	out := map[store.RefKey]string{}
	for k, v := range got {
		out[k] = v.Reveal()
	}
	return out, nil
}

func TestReadV2OneRequestPerPath(t *testing.T) {
	f := newFake()
	f.routes["/v1/secret/data/db/mydb1"] = v2Secret(map[string]any{"username": "alice", "password": secretValue})
	srv := httptest.NewServer(f)
	defer srv.Close()
	in := instance(t, srv, "")

	got, err := resolve(t, in, "db/mydb1#username", "db/mydb1#password")
	if err != nil {
		t.Fatal(err)
	}
	if got[store.RefKey{Store: "v", Path: "db/mydb1", Field: "username"}] != "alice" ||
		got[store.RefKey{Store: "v", Path: "db/mydb1", Field: "password"}] != secretValue {
		t.Errorf("resolved = %v", got)
	}
	if n := f.count("/v1/secret/data/db/mydb1"); n != 1 {
		t.Errorf("read the path %d times, want 1", n)
	}
	if n := f.count("/v1/sys/internal/ui/mounts/secret"); n != 1 {
		t.Errorf("mount lookups = %d, want 1", n)
	}
	for _, tok := range f.lastTokens {
		if tok != "tok" {
			t.Errorf("request sent token %q", tok)
		}
	}
}

func TestReadV1(t *testing.T) {
	for _, version := range []string{"1", ""} {
		f := newFake()
		f.version = version
		f.routes["/v1/secret/db/x"] = v1Secret(map[string]any{"password": secretValue})
		srv := httptest.NewServer(f)
		got, err := resolve(t, instance(t, srv, ""), "db/x#password")
		srv.Close()
		if err != nil || got[store.RefKey{Store: "v", Path: "db/x", Field: "password"}] != secretValue {
			t.Errorf("version %q: got %v, %v", version, got, err)
		}
	}
}

func TestKVVersionSetSkipsLookup(t *testing.T) {
	f := newFake()
	f.denyMount = true // would fail if called
	f.routes["/v1/secret/data/db/x"] = v2Secret(map[string]any{"password": secretValue})
	srv := httptest.NewServer(f)
	defer srv.Close()
	if _, err := resolve(t, instance(t, srv, "kvVersion = 2"), "db/x#password"); err != nil {
		t.Fatal(err)
	}
	if n := f.count("/v1/sys/internal/ui/mounts/secret"); n != 0 {
		t.Errorf("mount lookups = %d, want 0", n)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *fakeVault)
		ref   string
		want  error
		msg   string
	}{
		{"unknown version", func(f *fakeVault) { f.version = "3" }, "db/x#p", store.ErrUnavailable, "unexpected KV version"},
		{"detection denied", func(f *fakeVault) { f.denyMount = true }, "db/x#p", store.ErrAuth, "can't detect KV version of secret; set kvVersion"},
		{"not found", func(f *fakeVault) {}, "db/missing#p", store.ErrNotFound, "db/missing"},
		{"deleted v2 secret", func(f *fakeVault) {
			f.routes["/v1/secret/data/db/x"] = func(w http.ResponseWriter) {
				writeJSON(w, 200, map[string]any{"data": map[string]any{"data": nil, "metadata": map[string]any{"version": 2, "deletion_time": "2026-01-01T00:00:00Z"}}})
			}
		}, "db/x#p", store.ErrNotFound, "db/x"},
		{"missing field", func(f *fakeVault) {
			f.routes["/v1/secret/data/db/x"] = v2Secret(map[string]any{"password": secretValue})
		},
			"db/x#username", store.ErrNotFound, `no field "username"`},
		{"non-string field", func(f *fakeVault) { f.routes["/v1/secret/data/db/x"] = v2Secret(map[string]any{"port": 5432}) },
			"db/x#port", store.ErrNotFound, "isn't a string"},
		{"403 expired token", func(f *fakeVault) {
			f.lookupOK = false
			f.routes["/v1/secret/data/db/x"] = func(w http.ResponseWriter) {
				writeJSON(w, 403, map[string]any{"errors": []string{"permission denied"}})
			}
		}, "db/x#p", store.ErrAuth, "token invalid or lacks lookup-self; run `vault login`"},
		{"403 no policy", func(f *fakeVault) {
			f.routes["/v1/secret/data/db/x"] = func(w http.ResponseWriter) {
				writeJSON(w, 403, map[string]any{"errors": []string{"permission denied"}})
			}
		}, "db/x#p", store.ErrAuth, "token has no access to db/x"},
		{"500", func(f *fakeVault) {
			f.routes["/v1/secret/data/db/x"] = func(w http.ResponseWriter) { writeJSON(w, 500, map[string]any{"errors": []string{"boom"}}) }
		}, "db/x#p", store.ErrUnavailable, "HTTP 500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFake()
			tt.setup(f)
			srv := httptest.NewServer(f)
			defer srv.Close()
			_, err := resolve(t, instance(t, srv, ""), tt.ref)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if !strings.Contains(err.Error(), tt.msg) {
				t.Errorf("err = %q, want it to contain %q", err, tt.msg)
			}
		})
	}
}

func TestClosedPortUnavailable(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	in, _ := decode(t, `url = "http://`+addr+`"`+"\nmountPath = \"secret\"\nkvVersion = 2", map[string]string{"VAULT_TOKEN": "tok"})
	_, err = resolve(t, in, "db/x#p")
	if !errors.Is(err, store.ErrUnavailable) {
		t.Errorf("err = %v, want ErrUnavailable", err)
	}
}

func TestVaultAgentAddrIgnored(t *testing.T) {
	f := newFake()
	f.routes["/v1/secret/data/db/x"] = v2Secret(map[string]any{"p": "v"})
	srv := httptest.NewServer(f)
	defer srv.Close()
	// DefaultConfig reads VAULT_AGENT_ADDR from the process environment.
	t.Setenv("VAULT_AGENT_ADDR", "http://127.0.0.1:1")
	if _, err := resolve(t, instance(t, srv, ""), "db/x#p"); err != nil {
		t.Errorf("VAULT_AGENT_ADDR was used: %v", err)
	}
}

// TestVaultAgentSocketIgnored checks a VAULT_AGENT_ADDR that names a unix
// socket gets no request, and so never sees the token: the Vault library
// routes every connection to such a socket when the client is made, and a
// later SetAddress doesn't undo that.
func TestVaultAgentSocketIgnored(t *testing.T) {
	f := newFake()
	f.routes["/v1/secret/data/db/x"] = v2Secret(map[string]any{"p": "v"})
	srv := httptest.NewServer(f)
	defer srv.Close()

	// A short path: unix socket paths are limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "va")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "agent.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var agentTokens []string
	agent := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		agentTokens = append(agentTokens, r.Header.Get("X-Vault-Token"))
		mu.Unlock()
		http.Error(w, "agent", http.StatusInternalServerError)
	})}
	go func() { _ = agent.Serve(ln) }()
	defer agent.Close()

	t.Setenv("VAULT_AGENT_ADDR", "unix://"+sock)
	got, err := resolve(t, instance(t, srv, ""), "db/x#p")
	mu.Lock()
	defer mu.Unlock()
	if len(agentTokens) != 0 {
		t.Fatalf("the agent socket got %d requests (tokens %q)", len(agentTokens), agentTokens)
	}
	if err != nil || len(got) != 1 {
		t.Errorf("resolve = %v, %v", got, err)
	}
}

func TestGetToken(t *testing.T) {
	const store1 = "http://vault.example:8200"
	norm, _ := NormalizeAddr(store1)
	helperWith := func(tok string, err error) func() (tokenhelper.TokenHelper, error) {
		return func() (tokenhelper.TokenHelper, error) { return fakeHelper{tok, err}, nil }
	}
	tests := []struct {
		name       string
		env        map[string]string
		helper     func() (tokenhelper.TokenHelper, error)
		wantToken  string
		wantSource string
		wantErr    string
	}{
		{"env wins", map[string]string{"VAULT_TOKEN": "envtok"}, helperWith("helpertok", nil), "envtok", SourceEnv, ""},
		{"env trimmed", map[string]string{"VAULT_TOKEN": "  envtok\n"}, helperWith("", nil), "envtok", SourceEnv, ""},
		{"empty env falls to helper", map[string]string{"VAULT_TOKEN": " "}, helperWith("helpertok", nil), "helpertok", SourceHelper, ""},
		{"helper used", nil, helperWith("helpertok\n", nil), "helpertok", SourceHelper, ""},
		{"helper load error", nil, func() (tokenhelper.TokenHelper, error) { return nil, errors.New("bad config") }, "", "", "can't read the Vault token helper"},
		{"helper get error", nil, helperWith("", errors.New("exit 1")), "", "", "can't read the Vault token helper"},
		{"no token", nil, helperWith("", nil), "", "", "no Vault token; run `vault login`"},
		{"address mismatch", map[string]string{"VAULT_ADDR": "http://other:8200"}, helperWith("t", nil), "", "", "token from token helper belongs to VAULT_ADDR=http://other:8200, not " + norm},
		{"same address, different case", map[string]string{"VAULT_ADDR": "HTTP://Vault.Example:8200/"}, helperWith("t", nil), "t", SourceHelper, ""},
		{"env token ignores VAULT_ADDR", map[string]string{"VAULT_TOKEN": "e", "VAULT_ADDR": "http://other:8200"}, helperWith("", nil), "e", SourceEnv, ""},
		// A VAULT_ADDR dbx can't read could name any server: the saved
		// token isn't sent.
		{"invalid VAULT_ADDR, no scheme", map[string]string{"VAULT_ADDR": "vault.example:8200"}, helperWith("t", nil), "", "", "invalid VAULT_ADDR"},
		{"invalid VAULT_ADDR, bad scheme", map[string]string{"VAULT_ADDR": "ftp://vault.example:8200"}, helperWith("t", nil), "", "", "invalid VAULT_ADDR"},
		{"invalid VAULT_ADDR, unparsable", map[string]string{"VAULT_ADDR": "http://[::1"}, helperWith("t", nil), "", "", "invalid VAULT_ADDR"},
		{"env token ignores invalid VAULT_ADDR", map[string]string{"VAULT_TOKEN": "e", "VAULT_ADDR": "nonsense"}, helperWith("", nil), "e", SourceEnv, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tok, src, err := getToken(envOf(tt.env), tt.helper, norm)
			if tt.wantErr != "" {
				if !errors.Is(err, store.ErrAuth) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want ErrAuth containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || tok != tt.wantToken || src != tt.wantSource {
				t.Errorf("got %q, %q, %v; want %q, %q", tok, src, err, tt.wantToken, tt.wantSource)
			}
		})
	}

	// The built-in helper reports the "file" source.
	t.Setenv("HOME", t.TempDir())
	internal, err := tokenhelper.NewInternalTokenHelper()
	if err != nil {
		t.Fatal(err)
	}
	if err := internal.Store("filetok"); err != nil {
		t.Fatal(err)
	}
	_, src, err := getToken(envOf(nil), func() (tokenhelper.TokenHelper, error) { return internal, nil }, norm)
	if err != nil || src != SourceFile {
		t.Errorf("internal helper: source %q, err %v", src, err)
	}
	_, _, err = getToken(envOf(map[string]string{"VAULT_ADDR": "http://other"}), func() (tokenhelper.TokenHelper, error) { return internal, nil }, norm)
	if err == nil || !strings.Contains(err.Error(), "~/.vault-token") {
		t.Errorf("file mismatch error = %v", err)
	}
}

func TestNormalizeAddr(t *testing.T) {
	same := [][2]string{
		{"http://localhost:1234", "HTTP://LOCALHOST:1234/"},
		{"https://vault.example", "https://vault.example:443"},
		{"http://vault.example", "http://vault.example:80/"},
		{"http://[::1]:8200", "http://[::1]:8200/"},
	}
	for _, p := range same {
		a, err1 := NormalizeAddr(p[0])
		b, err2 := NormalizeAddr(p[1])
		if err1 != nil || err2 != nil || a != b {
			t.Errorf("%q → %q, %q → %q (%v %v)", p[0], a, p[1], b, err1, err2)
		}
	}
	// "http://:8200" has a port but no host name.
	for _, bad := range []string{"localhost:1234", "ftp://x", "", "http://", "http://:8200", "https://:443/v1"} {
		if _, err := NormalizeAddr(bad); err == nil {
			t.Errorf("NormalizeAddr(%q) succeeded", bad)
		}
	}
}

func TestDecode(t *testing.T) {
	in, probs := decode(t, `mountPath = "secret"`, map[string]string{"VAULT_ADDR": "http://env:8200"})
	if len(probs) != 0 || in.Location() != "http://env:8200" || in.SharedAddress() != "http://env:8200" {
		t.Errorf("VAULT_ADDR fallback: %+v %q", probs, in.Location())
	}
	bad := []struct{ body, msg string }{
		{`mountPath = "secret"`, "no Vault address: set url or VAULT_ADDR"},
		{`url = "http://x"`, "is required"},
		{`url = "http://x"` + "\nmountPath = \"/secret\"", "may not start or end"},
		{`url = "http://x"` + "\nmountPath = \"secret\"\nkvVersion = 3", "must be 1 or 2"},
		{`url = "http://x"` + "\nmountPath = \"secret\"\nkvVersion = \"2\"", "must be 1 or 2"},
		{`url = "x"` + "\nmountPath = \"secret\"", "http:// or https://"},
		{`url = 5` + "\nmountPath = \"secret\"", "must be a string"},
	}
	for _, b := range bad {
		_, probs := decode(t, b.body, nil)
		found := false
		for _, p := range probs {
			found = found || strings.Contains(p.Msg, b.msg)
		}
		if !found {
			t.Errorf("%q: problems %+v, want %q", b.body, probs, b.msg)
		}
	}
}

func TestParseRef(t *testing.T) {
	in, _ := decode(t, `url = "http://x"`+"\nmountPath = \"secret\"", nil)
	r, err := in.ParseRef("db/mydb1#password")
	if err != nil || r.String() != "v://db/mydb1#password" || r.Key() != (store.RefKey{Store: "v", Path: "db/mydb1", Field: "password"}) {
		t.Errorf("ParseRef = %v, %v", r, err)
	}
	for _, bad := range []string{"db/mydb1", "db/mydb1#", "db/../x#p", "/db#p", "db#p#q"} {
		if _, err := in.ParseRef(bad); err == nil {
			t.Errorf("ParseRef(%q) succeeded", bad)
		}
	}
	if in.Kind() != "vault" || in.Name() != "v" {
		t.Error("Kind/Name")
	}
}
