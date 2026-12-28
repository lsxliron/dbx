//go:build integration

// Package integration runs the dbx binary against the local Vault dev server
// (`mise run start_vault`) with fake psql and clickhouse-client scripts.
//
// Run it with `mise run test:integration`. VAULT_ADDR comes from mise.toml
// and VAULT_TOKEN from mise.local.toml.
package integration

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	username = "integration-user"
	password = "integration-PASS-6f1e2d"
)

func seed(t *testing.T, addr, token, path string, data map[string]string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"data": data})
	req, _ := http.NewRequest(http.MethodPost, addr+"/v1/secret/data/"+path, bytes.NewReader(body))
	req.Header.Set("X-Vault-Token", token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("seed %s: %v", path, err)
	}
	resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("seed %s: HTTP %d", path, resp.StatusCode)
	}
}

// fakeClient writes a script that records its argv and environment.
func fakeClient(t *testing.T, dir, name, outDir string) {
	t.Helper()
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$0\" \"$@\" > '%s/%s.argv'\nenv > '%s/%s.env'\nexit 0\n", outDir, name, outDir, name)
	if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestConnect(t *testing.T) {
	addr, token := os.Getenv("VAULT_ADDR"), os.Getenv("VAULT_TOKEN")
	if addr == "" || token == "" {
		t.Skip("VAULT_ADDR and VAULT_TOKEN must be set (run through mise)")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Get(addr + "/v1/sys/health"); err != nil {
		t.Skipf("Vault isn't reachable at %s (run `mise run start_vault`): %v", addr, err)
	} else {
		resp.Body.Close()
	}

	seed(t, addr, token, "dbx-it/pg", map[string]string{"username": username, "password": password})
	seed(t, addr, token, "dbx-it/ch", map[string]string{"password": password})

	tmp := t.TempDir()
	bin := filepath.Join(tmp, "dbx")
	build := exec.Command("go", "build", "-o", bin, "./cmd/dbx")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	binDir, outDir, state := filepath.Join(tmp, "bin"), filepath.Join(tmp, "out"), filepath.Join(tmp, "state")
	for _, d := range []string{binDir, outDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fakeClient(t, binDir, "psql", outDir)
	fakeClient(t, binDir, "clickhouse-client", outDir)

	config := fmt.Sprintf(`
[secretStore.vault]
kind = "vault"
url = %q
mountPath = "secret"

[db.pg]
family = "postgres"
hosts = ["db1:5432", "db2"]
database = "app"
username = "vault://dbx-it/pg#username"
password = "vault://dbx-it/pg#password"
params = { sslmode = "require" }

[db.ch]
family = "clickhouse"
hosts = ["ch.internal:9000"]
username = "readonly"
password = "vault://dbx-it/ch#password"
`, addr)
	cfgPath := filepath.Join(tmp, "config.toml")
	if err := os.WriteFile(cfgPath, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}

	env := []string{
		"PATH=" + binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + tmp,
		"XDG_STATE_HOME=" + state,
		"VAULT_ADDR=" + addr,
		"VAULT_TOKEN=" + token,
		"PGPASSWORD=stale-password",
		"PGSSLMODE=disable",
		"CLICKHOUSE_SECURE=1",
	}

	tests := []struct {
		alias, client string
		wantArgv      []string
		wantEnv       []string
	}{
		{"pg", "psql",
			[]string{"-d", "host='db1,db2' port='5432,5432' dbname='app' sslmode='require'", "-c", "select 1"},
			[]string{"PGUSER=" + username, "PGPASSWORD=" + password}},
		{"ch", "clickhouse-client",
			[]string{"--host", "ch.internal", "--port", "9000", "-c", "select 1"},
			[]string{"CLICKHOUSE_USER=readonly", "CLICKHOUSE_PASSWORD=" + password}},
	}
	for _, tt := range tests {
		t.Run(tt.alias, func(t *testing.T) {
			cmd := exec.Command(bin, "--config", cfgPath, "connect", tt.alias, "--", "-c", "select 1")
			cmd.Env = env
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("dbx connect %s: %v\n%s", tt.alias, err, out)
			}
			if strings.Contains(string(out), password) {
				t.Errorf("dbx printed the password:\n%s", out)
			}

			argvBytes, err := os.ReadFile(filepath.Join(outDir, tt.client+".argv"))
			if err != nil {
				t.Fatalf("client didn't run: %v", err)
			}
			argv := strings.Split(strings.TrimRight(string(argvBytes), "\n"), "\n")[1:] // drop $0
			if strings.Join(argv, "\x00") != strings.Join(tt.wantArgv, "\x00") {
				t.Errorf("argv =\n%q\nwant\n%q", argv, tt.wantArgv)
			}
			if strings.Contains(string(argvBytes), password) {
				t.Error("password in argv")
			}

			envBytes, _ := os.ReadFile(filepath.Join(outDir, tt.client+".env"))
			envLines := strings.Split(string(envBytes), "\n")
			has := func(kv string) bool {
				for _, l := range envLines {
					if l == kv {
						return true
					}
				}
				return false
			}
			for _, kv := range tt.wantEnv {
				if !has(kv) {
					t.Errorf("client env lacks %s", strings.SplitN(kv, "=", 2)[0])
				}
			}
			for _, l := range envLines {
				switch {
				case strings.HasPrefix(l, "VAULT_"):
					t.Errorf("client env has %s", strings.SplitN(l, "=", 2)[0])
				case tt.client == "psql" && (l == "PGPASSWORD=stale-password" || l == "PGSSLMODE=disable"):
					t.Errorf("stale variable reached the client: %s", strings.SplitN(l, "=", 2)[0])
				case tt.client == "clickhouse-client" && l == "CLICKHOUSE_SECURE=1":
					t.Error("CLICKHOUSE_SECURE reached the client")
				}
			}

			logBytes, err := os.ReadFile(filepath.Join(state, "dbx.log"))
			if err != nil {
				t.Fatalf("log file: %v", err)
			}
			if strings.Contains(string(logBytes), password) {
				t.Error("password in the log file")
			}
			if !strings.Contains(string(logBytes), "stderr dbx: connecting to "+tt.alias) {
				t.Errorf("log file =\n%s", logBytes)
			}
		})
	}
}
