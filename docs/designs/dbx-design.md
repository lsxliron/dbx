# dbx: connect to databases by alias, with credentials from secret stores

*   **Author:** lsxliron
*   **Status:** Proposed
*   **Date:** 2026-12-23
*   **Predecessor:** [RFC: dbx](dbx.md), approved, with Amendment 1

--------------------------------------------------------------------------------

## Overview

dbx is a command-line tool, written in Go, for one developer on their own machine. The developer lists the databases they use in a TOML file. Each entry has a short alias, the database family, the hosts, and references that say where the username and password are kept in a secret store. The file holds no secrets.

`dbx connect <alias>` reads the credentials from the secret store. It then replaces its own process with the database's native client, `psql` or `clickhouse-client`, and passes the password in that client's environment. From there the developer works in the client as they normally would.

The first version supports PostgreSQL and ClickHouse, and two secret stores: HashiCorp Vault (KV) and `pass`. When dbx runs inside the Rex terminal and the config allows it, dbx opens the client in a new Rex block instead of the current terminal.

## The Problem

A developer who works with many databases has to remember two things for each one: how to reach it (host, port, database name, TLS settings) and where its credentials are kept (which Vault path and field, or which `pass` entry). Today they either:

*   **look the credentials up by hand and paste them into the client.** This is slow, and the password ends up on the clipboard and sometimes in shell history;
*   **keep a shell alias or function per database**, such as `PGPASSWORD=$(vault kv get -field=password secret/x) psql -h ...`. That works for one database. It scales badly: each alias is written by hand, nothing checks it, there's no list of what's configured, and each one repeats the same Vault or `pass` plumbing;
*   **use each client's own alias files**, such as `pg_service.conf` plus `.pgpass`. These cover one database family each, and they store the password on disk in plain text.

dbx replaces all three with one config file that holds no secrets, can be listed and browsed, and is checked when it's loaded. Credentials are fetched at the moment of connecting and handed only to the client process.

dbx is not justified for someone with one or two databases. A shell alias is cheaper there. Its value grows with the number of databases, families, and secret stores the developer uses.

## Goals

### Commands

*   `dbx connect <alias>` opens an interactive session in the native client (`psql` or `clickhouse-client`) for a configured PostgreSQL or ClickHouse database.
*   `dbx` with no arguments opens a picker (bubbletea). Choosing an entry runs the same connect path.
    *   The picker appears only when stdin and stdout are both terminals.
    *   Esc, `q`, or Ctrl-C cancels it.
*   `dbx list` shows the configured connections as a table (lipgloss), with `--tag` filtering. When output isn't a terminal, it prints plain text. `--json` prints the same entries as JSON. This output is marked **unstable**: its shape may change without notice until the schema is finalized (P8).
*   `dbx info <alias>` shows an entry: its family, hosts, database, references, the kind of each referenced store, and which config file it came from. It never contacts a secret store.
*   `--dry-run` prints what `connect` would run, with references in place of secrets. It never contacts a secret store.
*   `dbx config show` prints the active config file and its path. It works even when the config is invalid, so you can see what dbx is reading. A `password` value that isn't a valid reference is shown as `[redacted]`, in case a real password was pasted there.
*   `dbx config check` validates the config and reports every error it finds (entry, key, problem), not just the first. It exits non-zero if there are any, so it works in a pre-commit hook or CI.

### Secret stores

*   **Vault:**
    *   KV version 1 and 2, through the Go SDK.
    *   The token comes from `VAULT_TOKEN`, or from the Vault CLI's token helper or `~/.vault-token`.
    *   When no usable token exists, dbx says to run `vault login`.
*   **`pass`:** read with `pass show`. dbx uses the first line of the entry.

### Security

*   The password never appears in:
    *   the config file;
    *   the client's command line;
    *   shell history;
    *   any dbx output: terminal, log file, `info`, `list`, `--dry-run`, or error messages.
*   The client's environment is built explicitly. Variables the shell already exports for that database family, and every `VAULT_*` variable, are removed before dbx adds its own. A stale password can't reach the wrong server, and the Vault token never reaches the client.
*   Other non-root users on the machine can't read the password.

### Config and diagnostics

*   **One TOML config file.** It's found through `--config`, then `$DBX_CONFIG_HOME`, `$XDG_CONFIG_HOME/dbx`, and `~/.config/dbx`.
*   **Strict validation at load.** Any error rejects the whole file for every command except `dbx config show` (author decision). Errors name the entry and key and suggest the nearest valid key. A typo is reported, not ignored.
*   **Logging.** Output goes to stderr and to an audit log file (`~/.local/state/dbx.log`), at a level set in the config, `info` by default. `--verbose` switches to `debug`. At `info`, dbx prints a "connecting" line before it reads secrets, so a slow Vault or a pinentry prompt doesn't look like a hang.
*   **Documented exit codes for failures before the client starts.** Once the client is running, the exit status is the client's own.

### Extensibility

*   Adding a database family or a secret store means adding one Go package and rebuilding. The core doesn't change.

### Rex

*   When `REX_SERVER` is set and `[rex] openInNewBlock` is on (off by default), `dbx connect` opens the client in a new Rex block.
*   If Rex can't be reached, dbx prints one warning and connects in the current terminal.
*   When `REX_SERVER` isn't set, dbx never calls Rex.

## Non-Goals

*   **MySQL and MariaDB.** The `mysql` client has no non-deprecated password environment variable, and the alternative is a temporary file.
*   **A login flow inside dbx.** Users run `vault login` themselves (LDAP, OIDC, or any method). dbx reuses the token.
*   **Dynamic or expiring Vault credentials** (Vault's database secrets engine). The store interface leaves room for them later.
*   **More than one Vault server.** All Vault stores share one token and one address.
*   **Old ClickHouse clients** that don't read `CLICKHOUSE_PASSWORD`. dbx doesn't check the client version.
*   **Team-shared or layered config files.**
*   **Translating `params`** into a common vocabulary. Each family's `params` use that client's own option names.
*   **dbx trying hosts itself** for a client that accepts only one host.
*   **A built-in SQL client, SSH tunnels, Windows support, and runtime plugins.**
*   **Recording how a session ended.** dbx is gone once the client starts, so the audit log records only that the session was launched.
*   **A stable `dbx list --json` schema.** The first version ships `--json` as unstable. The schema is finalized once it's known how Rex will render the data.
*   **A native Rex picker block.** Rex has no such block type yet.

## Open Questions

Decided while drafting the Technical Plan: backend registration, validation scope, exit codes, ClickHouse with several hosts, OSC 7577 (deferred), `PSQLRC` (deferred), the entry-point path, `[rex]` key names, and the CLI framework. See the Technical Plan.

The Go module path is `github.com/lsxliron/dbx` (author).

To verify before or during implementation:

*   Does a password in `~/.clickhouse-client/config.xml` override `CLICKHOUSE_PASSWORD`?
*   Does Rex's restore state capture `PGPASSWORD` or `CLICKHOUSE_PASSWORD`? This is required work, but it doesn't block the release.
*   Do `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` both work in current `clickhouse-client`, and in which version were they added?
*   Does `rex run --timeout` bound the whole call, including block creation, or only the connection to the server?

## Critical User Journeys (CUJs)

### CUJ 1: Connect to a PostgreSQL database stored in Vault

*   **Given**:
    *   `config.toml` has `[db.mydb1]` with `password = "myVault://db/mydb1#password"`.
    *   The user has run `vault login`.
    *   `psql` is on PATH.
*   **When**: the user runs `dbx connect mydb1` in Ghostty, where `REX_SERVER` isn't set.
*   **Then**:
    *   dbx prints `dbx: connecting to mydb1 (postgres, localhost:5432)...` and reads the secret from Vault.
    *   It then replaces itself with `psql`, with `PGPASSWORD` set only in `psql`'s environment.
    *   The `psql` prompt appears in the same terminal.
    *   The audit log gains one "launched" entry, with no secret in it.

### CUJ 2: Pick a ClickHouse database whose password is in `pass`

*   **Given**: `[db.analytics]` has `password = "myPass://work/clickhouse/analytics"`. `pass` and GnuPG are set up.
*   **When**: the user runs `dbx` and chooses `analytics` in the picker.
*   **Then**:
    *   The picker closes and restores the terminal before `pass` runs, so the pinentry prompt is usable.
    *   dbx then replaces itself with `clickhouse-client`, with `CLICKHOUSE_PASSWORD` set.

### CUJ 3: Connect from inside Rex with a new block

*   **Given**: `[rex] openInNewBlock = true`. The user is in a Rex terminal, so `REX_SERVER` and `REX_BLOCK` are set.
*   **When**: the user runs `dbx connect mydb1`.
*   **Then**:
    *   dbx asks Rex to open a new block next to the current one that runs `dbx connect mydb1` with the in-place marker.
    *   That inner dbx reads the secret and replaces itself with `psql` in the new block.
    *   No secret is sent to Rex.
    *   The original terminal returns to its prompt.

### CUJ 4: Rex can't be reached

*   **Given**: as CUJ 3, but the Rex server isn't responding.
*   **When**: the user runs `dbx connect mydb1`.
*   **Then**: after a short timeout, dbx prints one warning saying why Rex wasn't used, and connects in the current terminal as in CUJ 1.

### CUJ 5: A config mistake is reported before any secret is read

*   **Given**: an entry has `password = "myVualt://db/mydb1#password"`, where `myVualt` is a typo.
*   **When**: the user runs `dbx info mydb1` or `dbx connect mydb1`.
*   **Then**:
    *   dbx exits with a config error that names `db.mydb1`, the key `password`, and the defined store names.
    *   It doesn't print the value.
    *   No secret store is contacted.
    *   `dbx list` fails with the same error, because any config error rejects the whole file. `dbx config check` lists every error at once.

### CUJ 6: No Vault token

*   **Given**: `VAULT_TOKEN` isn't set and the token helper has no token.
*   **When**: the user runs `dbx connect mydb1`.
*   **Then**: dbx exits with a store-authentication error that says to run `vault login`, and doesn't start `psql`.

## Technical Plan (Architecture)

### Decisions made while drafting

| Topic | Decision | Source |
| :--- | :--- | :--- |
| Backend registration | Full backend interface. Each family package registers itself in `init()`. `backend/all` imports every family, and `main` imports `backend/all`. Secret stores follow the same pattern (`store/all`). | Author (option A) |
| Validation scope | Any config error rejects the whole file for every command except `config show`. | Author (option A) |
| New commands | `dbx config show` and `dbx config check`. | Author |
| Exit codes | Distinct codes in the sysexits range (table below). | Author (option A) |
| ClickHouse with several hosts | Use the first host and print a warning. `config check` reports it as a warning. | Author (option A) |
| Entry point | `cmd/dbx/main.go`. | Author (option A) |
| OSC 7577 restart command | Not reported for now. Revisit after the Rex restore-state test. | Author (option B) |
| `PSQLRC` technique | Deferred. The README documents that `psql`'s child processes inherit `PGPASSWORD`. | Author (option B) |
| CLI framework | cobra (`spf13/cobra`). | Author (option A) |
| Rex mechanism | The `rex run` CLI, the only documented route, with its own short timeout. | Mechanical |
| Loop marker | A `--here` flag on `connect`. | Mechanical |
| TOML library | `BurntSushi/toml`, for `Primitive` (decoding in two stages) and `MetaData.Keys()`/`Undecoded()`. | Mechanical |

### Components

```text
cmd/dbx/main.go ──► internal/cli (cobra commands)
                        │
        ┌───────────────┼─────────────────────┬──────────────────┐
        ▼               ▼                     ▼                  ▼
 internal/config   internal/picker       internal/rex       internal/ui
 (find, decode,    (bubbletea, /dev/tty)  (rex run,          (lipgloss list,
  validate)                                fallback)           info, dry-run)
        │
        ▼
 internal/launch ───────────────► syscall.Exec(client)
 (plan → resolve → env → exec)
        │            │
        ▼            ▼
   backend/*      store/*                  internal/logging (logrus: stderr + audit file)
   postgres       vault  (Vault Go SDK)    internal/secret  (redacting Value type)
   clickhouse     pass   (pass show)       internal/exitcode
   all            all
```

What each package does:

*   **`cmd/dbx`:** `main`. Imports `internal/cli`, `backend/all`, and `store/all`. Calls `cli.Execute()` and exits with the returned code.
*   **`internal/cli`:** the cobra command tree: `dbx` (picker), `connect`, `list`, `info`, `config show`, `config check`. Global flags: `--config`, `--verbose`. Every command except `config show` loads the config through `internal/config` first.
*   **`internal/config`:**
    *   finds the config file;
    *   decodes it in two passes;
    *   checks exact key spelling and case;
    *   asks each backend and store to decode its own fields;
    *   parses references;
    *   collects every problem.
*   **`internal/launch`:** turns an entry into a launch plan, resolves secrets, builds the environment, finds the binary, writes the audit entry, and calls `syscall.Exec`.
*   **`internal/rex`:** decides whether to open a new Rex block, builds and runs the `rex run` command, and reports success or a reason for the fallback.
*   **`internal/picker`:** the bubbletea picker. Returns the chosen alias, or "cancelled", after restoring the terminal.
*   **`internal/ui`:** lipgloss rendering for `list`, `info`, and `--dry-run`, with plain text when stdout isn't a terminal.
*   **`internal/logging`:** logrus setup for the stderr output and the audit log file.
*   **`internal/secret`:** a `Value` type holding a secret. Its `String`, `GoString`, `Format`, and `MarshalJSON` methods all return `[redacted]`. Only `Reveal()` returns the real text, and only `internal/launch` calls it, when building the environment.
*   **`internal/exitcode`:** exit-code constants, plus an error type that carries a code.
*   **`backend`, `backend/postgres`, `backend/clickhouse`, `backend/all`:** the family interface, its registry, and the two families.
*   **`store`, `store/vault`, `store/pass`, `store/all`:** the store interface, its registry, and the two stores.

### Interfaces (pseudocode)

```go
// package backend
type Backend interface {
    Name() string                                   // "postgres", "clickhouse"
    // Decode reads the family-specific fields of one [db.<alias>] table.
    // Common fields (family, tags, username, password) are decoded by the core.
    Decode(alias string, raw toml.Primitive, md toml.MetaData) (Entry, []Problem)
    Candidates() []Candidate                        // binaries to look for, in order
    OwnedEnv() []string                             // variables removed from the inherited environment
    // Command builds the client's arguments and environment.
    // creds holds resolved values; it is never logged.
    Command(e Entry, creds Creds, passthrough []string) (Command, []Warning)
}
type Entry interface {
    Hosts() []HostPort                              // for list, info, and the "connecting" line
    Database() string                               // "" if omitted
}
type Candidate struct { Bin string; LeadingArgs []string }   // {"clickhouse", ["client"]}
type Creds struct { User *secret.Value; Password *secret.Value } // nil when not configured
type Command struct { Args []string; Env map[string]secret.Value } // Args never hold secrets
func Register(b Backend)            // called from each family's init(); panics on a duplicate name
func Lookup(name string) (Backend, bool)
func Names() []string               // sorted; used in errors and by the registry test

// package store
type Store interface {
    Kind() string                                   // "vault", "pass"
    Decode(name string, raw toml.Primitive, md toml.MetaData) (Instance, []Problem)
}
type Instance interface {
    Name() string                                   // the section name, e.g. "myVault"
    ParseRef(rest string) (Ref, error)              // offline; rest is the text after "<name>://"
    Resolve(ctx context.Context, refs []Ref) (map[RefKey]secret.Value, error) // batched
}
type Ref interface { Key() RefKey; String() string } // String() is the reference text, safe to print
var ErrAuth, ErrNotFound, ErrUnavailable error     // wrapped by stores; mapped to exit codes by the core
func Register(s Store)
func Lookup(kind string) (Store, bool)
```

`backend/all` and `store/all` exist only to import every implementation package. A test in each lists the subdirectories of `backend/` (or `store/`) and checks that `Names()` returns exactly those names. A package missing from `all` then fails the tests instead of silently not existing at runtime.

### Config file

Lookup order (first match wins):

1. **`--config <file>`:** explicit. If the file is missing, exit 66.
2. **`$DBX_CONFIG_HOME/config.toml`:** explicit. If the file is missing, exit 66.
3. **`$XDG_CONFIG_HOME/dbx/config.toml`:** used only when the variable is set, non-empty, and an absolute path. If the file is missing, fall through.
4. **`~/.config/dbx/config.toml`:** if missing, exit 66 with a message suggesting creating it.

Paths are built by hand; dbx never uses `os.UserConfigDir`. Every "not found" error lists each path that was checked.

Schema:

```toml
[log]                         # optional
level = "info"                # "debug" | "info" | "warn" | "error"; default "info"
file = "~/.local/state/dbx.log"   # optional; default $XDG_STATE_HOME/dbx.log, else ~/.local/state/dbx.log

[rex]                         # optional
openInNewBlock = false        # default false
placement = "right"           # "right" | "below" | "window"; default "right"
ratio = 0.5                   # 0 < ratio < 1; default 0.5
focus = true                  # default true
labelWithAlias = true         # default true

[secretStore.<name>]          # <name>: ^[A-Za-z0-9_-]+$
kind = "vault"                # "vault" | "pass"
# vault:
url = "http://localhost:1234" # optional; else VAULT_ADDR at load time; else config error
mountPath = "secret"          # required
kvVersion = 2                 # optional; 1 or 2; otherwise detected
# pass:
storeDir = "~/.password-store"    # optional; leading ~ expanded; else PASSWORD_STORE_DIR; else ~/.password-store

[db.<alias>]                  # <alias>: ^[A-Za-z0-9_-]+$
family = "postgres"           # required; a registered family name
tags = ["dev"]                # optional
username = "readonly"         # optional; plain value or reference
password = "myVault://db/mydb1#password"   # optional; must be a reference
# family-specific fields (decoded by the backend):
hosts = ["localhost:5432"]    # required, at least one; "host", "host:port", "[ipv6]:port"
database = "app"              # optional
params = { sslmode = "require", connect_timeout = 5 }   # optional; values: string or integer (ClickHouse also allows booleans)
```

How a config is validated (all problems are collected; any error rejects the file):

1. **Parse** the TOML. A syntax error is reported with its line and column.
2. **Check key spelling.** Every key in `md.Keys()` is compared, case-sensitively, with the keys defined for its table. `BurntSushi/toml` matches struct fields case-insensitively, so this check is dbx's own. An unknown or wrongly cased key is an error that names the table, the key, and the nearest valid key (edit distance of 2 or less).
3. **Validate the top-level tables:** `log.level` and the `rex` values, for example `ratio` must be strictly between 0 and 1.
4. **Validate stores.** Each `[secretStore.*]` is decoded by its kind's `Decode`. An unknown `kind` is an error that lists the registered kinds. All Vault stores must resolve to the same address (P2).
5. **Validate entries.** For each `[db.*]`:
   *   **Family:** must be registered.
   *   **Family fields:** the backend decodes them.
   *   **References:** `username` and `password` are classified. A value containing `://` is a reference, which must name a defined store, and that store's `ParseRef` must accept the text after `://`. A plain `password` is an error.
   *   **Errors about `username` or `password`** never include any part of the value.
6. **Report warnings**, which don't reject the file. For example, a ClickHouse entry with more than one host, or a ClickHouse port of 8123 or 8443, which are HTTP ports.

Reference grammar (P11):

*   **Splitting:** split on the first `://`. The prefix must match `^[A-Za-z0-9_-]+$` and name a defined store. No whitespace trimming and no percent-decoding.
*   **Path:** must not be empty, start or end with `/`, or contain empty, `.`, or `..` segments. `#` is not allowed in paths.
*   **Vault:** `<path>#<field>`. The field is required, non-empty, and contains no `#`.
*   **pass:** `<path>` with no `#`.

### Connect flow

```text
dbx connect <alias> [--here] [--dry-run] [-- <client args>]
  1. Load and validate config ─────────────────────────────── error ─► exit 78 (66 if not found)
  2. Look up alias ────────────────────────────────────────── missing ─► exit 67
  3. Rex? REX_SERVER set ∧ rex.openInNewBlock ∧ ¬--here ∧ ¬--dry-run
       yes ─► rex run … -- <self> connect --here --config <path> [--verbose] <alias> [-- args]
              ok   ─► audit "handed to Rex block" ─► exit 0
              fail ─► warn "dbx: couldn't open a Rex block (<reason>); connecting here" ─► continue
  4. --dry-run? ─► print plan (references, not secrets) ─► exit 0
  5. log info "dbx: connecting to <alias> (<family>, <first host>)..."
  6. Find the binary: exec.LookPath over the backend's candidates; exec.ErrDot counts as not found ─► exit 72
  7. Resolve secrets: group references by store, one Resolve call per store
       ErrAuth ─► exit 77   ErrNotFound ─► exit 65   ErrUnavailable ─► exit 69
  8. Build the environment:
       os.Environ() − backend.OwnedEnv() − VAULT_*  + Command.Env
       (no duplicate names: checked in tests)
  9. Write the audit entry "launched"; flush and close the log file
 10. syscall.Exec(path, [argv0, leadingArgs…, args…], env) ─► on failure, reopen the log, write "exec failed", exit 71
```

The picker (`dbx` with no arguments) runs before step 2. It returns an alias and restores the terminal, and the flow continues from step 2. Because the picker has fully exited by step 7, `pass`'s pinentry prompt gets a normal terminal.

### Per-family table

| | PostgreSQL | ClickHouse |
| :--- | :--- | :--- |
| **Binary candidates** | `psql` | `clickhouse-client`; then `clickhouse` with leading argument `client` (multi-call binary, `argv[0]` = `clickhouse`) |
| **`argv[0]`** | the name found on PATH | the name found on PATH |
| **Password** | `PGPASSWORD` in the environment | `CLICKHOUSE_PASSWORD` in the environment |
| **Username** | `PGUSER` in the environment (P13) | `CLICKHOUSE_USER` in the environment (P13; support to verify) |
| **Owned variables (removed before exec)** | `PGPASSWORD`, `PGUSER`, `PGHOST`, `PGHOSTADDR`, `PGPORT`, `PGDATABASE`, `PGSERVICE`, `PGSERVICEFILE`, `PGPASSFILE` | `CLICKHOUSE_PASSWORD`, `CLICKHOUSE_USER`, `CLICKHOUSE_HOST`, `CLICKHOUSE_PORT`, `CLICKHOUSE_DATABASE` |
| **Hosts** | all, as matching `host=h1,h2` and `port=p1,p2` lists in one connection string | the first host only, as `--host` and `--port`; warning if more than one |
| **Default port** | 5432 | 9000 |
| **IPv6** | `[::1]:5432` in config becomes `host=::1` | `[::1]:9000` in config becomes `--host ::1` |
| **Database** | `dbname=<database>` in the connection string; omitted means the client default (the username) | `--database <database>`; omitted means the client default (`default`) |
| **`params`** | added to the connection string as `key='value'`; values are strings or integers; `\` and `'` are escaped | `--key=value` for strings and integers; `true` becomes `--key`; `false` is dropped |
| **Reserved `params` keys (config error)** | `password`, `passfile`, `user`, `host`, `hostaddr`, `port`, `dbname`, `service` | `password`, `user`, `host`, `port`, `database`, `config-file`, `config`, `ask-password`, `connection` (`-` and `_` treated as the same) |
| **How the arguments are built** | `psql -d '<connection string>' <passthrough…>` | `clickhouse-client --host H --port P [--database D] <params…> <passthrough…>` |

When `password` is omitted, dbx sets no password variable. For PostgreSQL, `~/.pgpass` can then still supply one, because `PGPASSFILE` is removed, not set. The README documents this.

Worked example, PostgreSQL (`mydb1` in the example config):

```text
argv: psql -d "host=localhost,localhost port=5432,5433 dbname=myPgDatabase sslmode='disable'"
env:  <inherited, minus owned PG* and VAULT_*> + PGUSER=<from Vault> + PGPASSWORD=<from Vault>
```

Worked example, ClickHouse (`analytics`):

```text
argv: clickhouse-client --host ch.internal --port 9000
env:  <inherited, minus owned CLICKHOUSE_* and VAULT_*> + CLICKHOUSE_USER=readonly + CLICKHOUSE_PASSWORD=<from pass>
```

### Secret stores

**Vault (`store/vault`)**

*   **Address:** the store's `url`, else `VAULT_ADDR` read at load time, else a config error. dbx calls `SetAddress` itself, so `VAULT_AGENT_ADDR` and the SDK's built-in default of `https://127.0.0.1:8200` are never used.
*   **Client:** `api.DefaultConfig()`, then `SetAddress`, a 10-second timeout, and `MaxRetries = 0`. The SDK still honours `VAULT_NAMESPACE` and the TLS variables (`VAULT_CACERT`, `VAULT_CAPATH`, `VAULT_CLIENT_CERT`, `VAULT_CLIENT_KEY`, `VAULT_SKIP_VERIFY`, `VAULT_TLS_SERVER_NAME`). The README lists these. They apply to every Vault store.
*   **Token (P5):**
    1. `VAULT_TOKEN`, trimmed, if set. Otherwise `cliconfig.DefaultTokenHelper()` from `github.com/hashicorp/vault/api/cliconfig`, which uses the `token_helper` configured in `VAULT_CONFIG_PATH` or `~/.vault`, or else `~/.vault-token`.
    2. The first source that yields a token wins. A rejected token does not fall back to the next source.
    3. If the token came from the helper or the file, `VAULT_ADDR` is set, and it differs from the store's `url`, dbx refuses (exit 77). That token belongs to another server (P2).
    4. No token means exit 77 with "run `vault login`".
*   **KV version:** `kvVersion` if set. Otherwise `GET sys/internal/ui/mounts/<mountPath>` and its `options.version`. If that call is denied, exit 77 with a hint to set `kvVersion`.
*   **Reading:** `client.KVv2(mount).Get(ctx, path)` or `client.KVv1(mount).Get(ctx, path)`, once per distinct path within a launch.
    *   A missing or deleted secret (`ErrSecretNotFound`, or nil data on KV v1) is `ErrNotFound`. So is a missing field, or a field whose value isn't a string.
*   **HTTP errors:**
    *   A 403 leads to a call to `auth/token/lookup-self`. If that fails, the token is expired or invalid: `ErrAuth`, "token invalid or lacks lookup-self; run `vault login`". If it succeeds, the token lacks access to the path: `ErrAuth`, "token has no access to <path>".
    *   A network error or a 5xx is `ErrUnavailable`.

**pass (`store/pass`)**

*   **Store directory:** `storeDir` (with `~` expanded), else `PASSWORD_STORE_DIR`, else `~/.password-store`.
*   **Reading one entry:**
    1. Check that `<dir>/<path>.gpg` exists and is a regular file. Otherwise `ErrNotFound`. This stops a folder name from printing a tree and succeeding.
    2. Run `pass show -- <path>` with `PASSWORD_STORE_DIR=<dir>`. stdin and stderr are inherited, for pinentry. Only stdout is captured.
    3. The value is everything up to the first `\n`, with one trailing `\r` removed. An empty value is `ErrNotFound`.
*   **Failures:**
    *   `pass` exiting non-zero (a GPG decryption failure, or a cancelled pinentry) is `ErrAuth`.
    *   `pass` not found on PATH is `ErrUnavailable`.

### Rex integration

*   **When dbx calls Rex:** only when all of these hold: `REX_SERVER` is set and non-empty, `rex.openInNewBlock` is true, and the command isn't run with `--here` or `--dry-run`. When `REX_SERVER` is unset, dbx never runs `rex` and never warns.
*   **The command:**

    ```text
    rex run --timeout 2s [--split right|below -b $REX_BLOCK --ratio <ratio×100>] \
            --focus=<focus> [--label <alias>] \
            -- <os.Executable()> connect --here --config <resolved config path> [--verbose] <alias> [-- <client args>]
    ```

    *   `placement = "window"` leaves out `--split`, `-b`, and `--ratio`; `rex run` then opens a new window.
    *   `-b` is passed only when `REX_BLOCK` is set.
    *   No `--env` is passed: Rex saves those values, and its documentation says they're not for secrets.
*   **Success and fallback:**
    *   If `rex run` exits 0, the outer dbx writes an audit entry "handed to Rex block" and exits 0.
    *   Any other result means a fallback: `rex` not found, a non-zero exit, or the timeout passing. dbx prints one warning with the reason, logs the details at `debug`, and continues in place from step 4.
*   **Limit: the inner dbx gets your login shell's environment.** It runs with that environment, not the interactive shell's. `--config` and `--verbose` are passed explicitly for that reason. A `VAULT_TOKEN` exported only in your interactive shell isn't available there, so the inner dbx uses the token helper or `~/.vault-token`. The README documents this.
*   **No restart command:** the inner dbx doesn't report one (OSC 7577 deferred).

### Picker

*   **Where it runs:** only when stdin and stdout are both terminals. Otherwise bare `dbx` prints usage and exits 64.
*   **Rendering:** on `/dev/tty`, through bubbletea's input and output options. It lists the aliases with family, first host, and tags, with type-to-filter.
*   **Keys:** Enter chooses. Esc, `q`, or Ctrl-C cancels: exit 130.
*   **No entries:** with zero entries, it prints `dbx: no connections configured in <path>` to stderr and exits 0.
*   **After a choice:** `Program.Run` returns with the terminal restored, and the connect flow continues from step 2. Rex mode can still apply.

### Output

*   **`list`:**
    *   Columns: ALIAS, FAMILY, HOSTS (first host, plus "+N" if there are more), DATABASE, TAGS.
    *   `--tag <t>` (repeatable) keeps entries that have any of the given tags.
    *   Plain text, separated by tabs, when stdout isn't a terminal.
    *   `--json` (unstable, author decision) prints:

        ```json
        {"schemaVersion": 0, "unstable": true, "configPath": "/Users/me/.config/dbx/config.toml",
         "entries": [{"alias": "mydb1", "family": "postgres",
                      "hosts": ["localhost:5432", "localhost:5433"],
                      "database": "myPgDatabase", "tags": ["dev", "test"]}]}
        ```

        *   **What's left out:** references and usernames, so it holds nothing about where credentials live.
        *   **Filtering:** `--tag` applies.
        *   **Order:** entries sorted by alias.
        *   **Errors:** go to stderr, with nothing on stdout and the usual exit code.
        *   **Stability:** `schemaVersion` 0 and `"unstable": true` mean callers must not rely on the shape. The help text and README say the same. Finalizing P8 moves it to `schemaVersion` 1.
*   **`info <alias>`:** family, hosts, database, tags, params, the `username` and `password` references with each store's name and kind, the store's address or directory, and the config file path. No secret store is contacted.
*   **`--dry-run`:** the binary found, `argv`, and each environment variable dbx would set. Secret variables appear as their reference, for example `PGPASSWORD=<myVault://db/mydb1#password>`. Variables that would be removed are listed by name.
*   **`config show`:** the config file path, then its contents. Any `password` value that isn't a valid reference is replaced with `[redacted]`.
*   **`config check`:** every error and warning, one per line, in the form `dbx: <path>: db.mydb1.password: <problem>`.
    *   No errors: exit 0, with or without warnings.
    *   Any error: exit 78.

### Logging

*   **Library:** logrus, with two outputs.
*   **stderr:** a text format with the prefix `dbx:`, at the level from `[log] level`. `--verbose` sets `debug`.
*   **Audit file:**
    *   **Location:** `[log] file`, else `$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`. dbx creates a missing parent directory with mode 0700 and the file with mode 0600, and appends one JSON object per line.
    *   **Contents:** audit entries (`launched`, `handed to Rex block`, `exec failed`, and each failed step) are always written, whatever the level, so setting `level = "warn"` can't turn the audit trail off. Other entries follow the level.
    *   **Fields:** time, alias, family, hosts, the references (text only), the binary, the outcome, and the exit code on failure. Never a secret value: secrets are `secret.Value`, and their formatting methods return `[redacted]`.
*   **`debug` output:**
    *   the chosen config path and every path checked;
    *   where the Vault address and token came from, never the token itself;
    *   the KV version and how it was chosen;
    *   the binary and `argv[0]`;
    *   the names of variables set or removed;
    *   the Rex command line;
    *   on "binary not found", the PATH that was searched.

### Exit codes

These apply only to failures before `syscall.Exec`. After exec, the exit status is the client's. Every dbx error message on stderr starts with `dbx:`.

| Code | Meaning |
| :--- | :--- |
| 0 | Success (a command finished, or a Rex block was opened) |
| 64 | Bad command line (unknown flag or command, missing alias; bare `dbx` without a terminal) |
| 65 | Secret, entry, or field not found in the store |
| 66 | Config file not found |
| 67 | Unknown alias |
| 69 | Secret store unreachable |
| 71 | `exec` of the client failed |
| 72 | Client binary not found |
| 77 | Secret store authentication failed (no token, token rejected, decryption failed, KV detection denied) |
| 78 | Config invalid (`config check` with errors, or any command loading an invalid config) |
| 130 | Picker cancelled |


## Alternatives Considered

Alternatives rejected during the brainstorm and RFC come from the RFC's "Alternatives Weighed". Those rejected while drafting this design come from the author's choices in the Technical Plan. "Rejected in review" marks an option a review lens raised and dismissed. The author then built on that outcome.

### Overall approach

#### Shell functions or aliases per database

*   **Pros:** no new tool, nothing to install, one line per database.
*   **Cons:** each alias repeats the Vault or `pass` plumbing, nothing validates them, and there's no list or picker.
*   **Reason for Rejection:** Rejected by author: the goal is one config file of aliases, without credentials, that can be listed and browsed.

#### Each client's own alias and password files (`pg_service.conf` plus `.pgpass`, ClickHouse connection credentials)

*   **Pros:** built into the clients; no extra tool.
*   **Cons:** each covers one database family only, and stores the password on disk in plain text.
*   **Reason for Rejection:** Rejected in review: one family each, and secrets on disk.

#### usql (one client for many databases)

*   **Pros:** one tool for every database.
*   **Cons:** replaces the native clients that developers know, and keeps credentials in URLs or plaintext config.
*   **Reason for Rejection:** Rejected in review: dbx wraps the native clients, and usql doesn't solve credential storage.

#### envconsul or 1Password's `op run`

*   **Pros:** both inject secrets into a child process, which is the core mechanism dbx needs.
*   **Cons:** no aliases, no list, no picker, and no per-database connection settings.
*   **Reason for Rejection:** Rejected in review as the main tool. dbx borrows `op run`'s idea of reference strings.

### Process model and password delivery

#### Start the client as a child process and wait

*   **Pros:** dbx stays alive, so it could delete temporary files, record the session's end in the audit log, and later revoke expiring credentials.
*   **Cons:** dbx has to forward signals, hand over the terminal, and pass through the exit code. It also leaves a second process for every session.
*   **Reason for Rejection:** Rejected by author: with the password passed only in the environment, there is nothing to clean up. dbx replaces itself with the client (`syscall.Exec`). The cost, accepted by the author, is that the audit log records only "launched".

#### A deleted temporary file read through an inherited file descriptor (`/dev/fd/3`)

*   **Pros:** works for clients without a password environment variable, such as `mysql`, and leaves nothing on disk.
*   **Cons:** relies on close-on-exec handling. On macOS, `/dev/fd/N` shares the read position, so a re-read can find the file empty. It also adds code for a case the first version doesn't need.
*   **Reason for Rejection:** Not needed in the first version. This follows from the author's decision to pass the password only in the environment, since both supported clients read a password variable. It's the documented route if MySQL returns.

#### The password inside a ClickHouse connection string (`clickhouse://user:pass@h1:p1,h2:p2/db`)

*   **Pros:** one argument covers several hosts, the database, and options.
*   **Cons:** puts the password in the client's command line, which `ps` and Rex's restart records can read.
*   **Reason for Rejection:** Rejected by author: it breaks the threat model. Withdrawn when that conflict was pointed out.

#### Clearing `PGPASSWORD` inside `psql` with a dbx-owned `PSQLRC` file

*   **Pros:** removes the password from `psql`'s environment after login, so a `\!` shell or the pager doesn't inherit it.
*   **Cons:** takes over `PSQLRC`, is skipped by `psql -X`, and depends on unverified behaviour: whether `psql` reuses the password from memory on `\c` and on reconnect.
*   **Reason for Rejection:** Deferred by author. Listed under Future Improvements.

### Config and credentials

#### Flat credential fields on the database entry (`secretPath`, `usernameProperty`, `usernamePath`, and so on)

*   **Pros:** no reference syntax to learn.
*   **Cons:** the core would have to know every store's field names, and a field meant for one store kind would be silently accepted on another.
*   **Reason for Rejection:** Rejected by author in favour of reference strings: the flat fields conflict with compiled-in, pluggable stores.

#### A nested `[db.<alias>.credentials]` table decoded by the store package

*   **Pros:** strict per-store decoding with no string syntax.
*   **Cons:** longer, and a plain-text username needs an extra field.
*   **Reason for Rejection:** Rejected by author in favour of reference strings.

#### The store kind as the reference scheme (`vault://myVault/db/mydb1#password`)

*   **Pros:** each reference shows its store kind.
*   **Cons:** repeats what the store's section already says.
*   **Reason for Rejection:** Rejected by author in favour of the store name as the scheme (`myVault://db/mydb1#password`). `info` shows the kind instead.

#### One `pass` entry with `username:` on a later line

*   **Pros:** one `pass` entry per database.
*   **Cons:** needs a field syntax for `pass` references.
*   **Reason for Rejection:** Rejected by author in favour of separate entries. A future `myPass://db#username` form could add it.

#### Translating `params` into a shared vocabulary

*   **Pros:** one key, such as `tls = true`, would work for every family.
*   **Cons:** mapping code for every client, which has to keep up with each client's options.
*   **Reason for Rejection:** Rejected by author: the mapping isn't worth maintaining. `params` use each client's own names.

#### Per-entry validation (disable only the broken entry)

*   **Pros:** a mistake costs only the entry you broke. The other entries and the picker keep working.
*   **Cons:** more code, warnings repeated on every command, and blurry rules for top-level errors.
*   **Reason for Rejection:** Rejected by author: any error rejects the whole file. `dbx config check` lists every error at once.

### Secret stores

#### Running the `vault` CLI instead of the Go SDK

*   **Pros:** token helpers, namespaces, TLS, and KV version detection come for free.
*   **Cons:** requires the `vault` binary, adds a process for every lookup, and means parsing stderr to classify errors.
*   **Reason for Rejection:** Rejected by author. The SDK module also covers token helpers, through `api/cliconfig`.

#### dbx logging in to Vault itself

*   **Pros:** one command from a cold start.
*   **Cons:** brings back typing credentials into dbx, and needs code for each auth method.
*   **Reason for Rejection:** Rejected by author: users run `vault login`, and dbx reuses the token.

#### Per-store token sources (`tokenFile` or `tokenEnv` for each Vault store)

*   **Pros:** supports several Vault servers.
*   **Cons:** more config, and more ways to send a token to the wrong server.
*   **Reason for Rejection:** Rejected by author: most users have one Vault server. All Vault stores share one address and one token.

### Database families

#### MySQL in the first version

*   **Pros:** covers a third common database.
*   **Cons:** `MYSQL_PWD` is deprecated as of MySQL 8.0, and its replacement is a temporary option file.
*   **Reason for Rejection:** Rejected by author: it conflicts with "never in a file".

#### Supporting old ClickHouse clients (version check, or a config-file fallback)

*   **Pros:** works with any installed client.
*   **Cons:** version parsing or a temporary file.
*   **Reason for Rejection:** Rejected by author: clients too old to read `CLICKHOUSE_PASSWORD` aren't supported or checked.

#### Rejecting several ClickHouse hosts as a config error

*   **Pros:** never implies failover that dbx doesn't provide.
*   **Cons:** a cluster needs one entry per node.
*   **Reason for Rejection:** Rejected by author: dbx uses the first host and prints a warning.

### Code structure and CLI

#### The same full backend interface, listed in one registry map

*   **Pros:** you can see everything registered in one file, and there's no global state in tests.
*   **Cons:** adding a family edits a shared file.
*   **Reason for Rejection:** Rejected by author in favour of self-registration in `init()`. The risk of a forgotten import is covered by `backend/all` and a registry test.

#### A small backend interface over one shared entry struct

*   **Pros:** the least code, and one decoding pass.
*   **Cons:** a family that needs its own fields forces a change to core code.
*   **Reason for Rejection:** Rejected by author.

#### Runtime plugins (`dbx-<name>` binaries, `hashicorp/go-plugin`, Go's `plugin` package)

*   **Pros:** backends can be added without rebuilding dbx.
*   **Cons:** need a versioned protocol, and would send the password outside dbx's process. Go's `plugin` package also needs identical build versions.
*   **Reason for Rejection:** Rejected by author.

#### Exit codes limited to 0, 1, 2, and 130

*   **Pros:** nothing to keep stable.
*   **Cons:** callers have to parse message text to learn why dbx failed.
*   **Reason for Rejection:** Rejected by author in favour of the sysexits range.

#### `cmd/cli/main.go` as the entry point

*   **Pros:** matches the original `mise.toml`.
*   **Cons:** every build needs `-o dbx`, and `go install` produces a binary called `cli`.
*   **Reason for Rejection:** Rejected by author in favour of `cmd/dbx`.

#### kong, or the standard library's `flag`, instead of cobra

*   **Pros:** kong needs less code. `flag` adds no dependency.
*   **Cons:** kong needs an add-on for completion. With `flag`, help, `--` handling, completion, and flags after positional arguments all have to be written by hand.
*   **Reason for Rejection:** Rejected by author in favour of cobra.

### Rex

#### Handing a resolved launch plan, with the password, to Rex

*   **Pros:** Rex could start the client directly, without a second dbx process.
*   **Cons:** Rex saves the environments it's given and documents them as "not for secrets". The password would end up in Rex's process and saved state.
*   **Reason for Rejection:** Rejected in review, and confirmed by the author's Rex-boundary decision. Only the command `dbx connect --here <alias>` crosses into Rex.

#### Reporting `dbx connect <alias>` as the block's restart command (OSC 7577) now

*   **Pros:** database blocks could come back after a Rex restart with fresh credentials. Rex asks first unless the user trusts `dbx`.
*   **Cons:** how it interacts with Rex's own detection after exec is untested.
*   **Reason for Rejection:** Deferred by author until the Rex restore-state test has run.

#### Opening a Rex block by default (`openInNewBlock = true`)

*   **Pros:** Rex users get the new-block behaviour with no setup.
*   **Cons:** surprises Rex users who expect the client in their current block.
*   **Reason for Rejection:** Rejected by author: off by default.

#### Warning on every fallback, including outside Rex

*   **Pros:** you always know when Rex wasn't used.
*   **Cons:** with one config shared by Rex and other terminals, every connect from Ghostty or iTerm would warn.
*   **Reason for Rejection:** Rejected by author: no `REX_SERVER` means a silent in-place connect. A warning appears only when talking to Rex fails.

--------------------------------------------------------------------------------

## Non-Functional Requirements

*   **Security:** the threat model from the RFC applies.
    *   The password is only in the client's starting environment.
    *   Owned and `VAULT_*` variables are removed before exec.
    *   Secrets are held in `secret.Value`, which can't be printed by accident.
    *   Nothing secret crosses into Rex.
    *   Known, documented exceptions:
        *   `psql`'s child processes inherit `PGPASSWORD` (the `PSQLRC` technique is deferred);
        *   same-user processes and root can read the client's environment;
        *   Rex's restore state is untested;
        *   a `VAULT_TOKEN` exported only in an interactive shell doesn't reach a Rex block.
*   **Latency:** `list`, `info`, `config show`, and `config check` make no network calls.
    *   `connect` makes at most one Vault mount lookup (skipped when `kvVersion` is set) and one read per distinct secret path.
    *   A 403 adds one `lookup-self` call.
    *   The Vault client times out after 10 seconds, with no retries. `rex run` times out after 2 seconds.
*   **Rollout:** a new tool, so there's nothing to migrate. Rex integration is off by default.

### Additional Resources

*   [RFC: dbx](dbx.md), including Amendment 1.
*   Vault Go SDK: `github.com/hashicorp/vault/api`, plus `api/cliconfig` and `api/tokenhelper` (checked in releases `api/v1.13.0` to `api/v1.23.0`, MPL 2.0).
*   Rex 1.0.1 CLI and API, revision 31: `rex run --help`, `rex api describe session.new_split`, `rex api call block_creator.list`.

### Future Improvements

*   **OSC 7577 restart command:** report `dbx connect <alias>` as a Rex block's restart command once the restore-state test has run.
*   **`PSQLRC` technique:** clear `PGPASSWORD` inside `psql` after login, once `\c` and reconnect reuse of the password is verified.
*   **`dbx list --json`:** finalize a stable, versioned schema (`schemaVersion` 1), once Rex's rendering is known (P8). Until then it ships as unstable (`schemaVersion` 0).
*   **A native Rex picker block:** once Rex supports third-party block types.
*   **Dynamic Vault credentials:** read from `database/creds/<role>`. `Resolve` is already batched, so a username and password come from one lease. Revocation could use a small detached process that waits for the client to exit.
*   **MySQL:** through the deleted-file-plus-descriptor approach.
*   **More stores:** 1Password, the macOS keychain.
*   **ClickHouse failover across several hosts:** once a way to pass several hosts without putting the password on the command line is verified.

--------------------------------------------------------------------------------

## Detailed Implementation Plan

Module: `github.com/lsxliron/dbx`. Go version: the `go` directive matches `mise.toml` (1.27.5). Dependencies are added at their latest release when implementation starts:

*   `github.com/spf13/cobra`
*   `github.com/BurntSushi/toml`
*   `github.com/hashicorp/vault/api`
*   `github.com/sirupsen/logrus`
*   `github.com/charmbracelet/bubbletea`
*   `github.com/charmbracelet/bubbles`
*   `github.com/charmbracelet/lipgloss`
*   `golang.org/x/term`, for terminal detection; bubbletea already depends on it.

No other third-party dependencies.

Tests are table-driven and use only the standard library (`testing`, `net/http/httptest`), with no assertion library.

Every component that touches the outside world takes it through a small seam that tests replace: the environment, `syscall.Exec`, `exec.LookPath`, the clock, the home directory, and the path of the `rex` and `pass` binaries. Each seam is a field on a struct, not a global variable. The exception is the backend and store registries, which are global by design (author decision A).

### Target Files to Create/Modify

#### 1. `go.mod`, `go.sum` (Create)

*   **Type / Scope:** Go module definition.
*   **Proposed Changes:** `module github.com/lsxliron/dbx`, the `go` directive, and the eight dependencies listed above. `go.sum` comes from `go mod tidy`.

#### 2. `cmd/dbx/main.go` (Create)

*   **Type / Scope:** program entry point.
*   **Proposed Changes:** imports `internal/cli` and, only for their registration side effects, `backend/all` and `store/all`. `main` calls `os.Exit(cli.Execute(os.Args[1:]))`. Nothing else.

#### 3. `internal/exitcode/exitcode.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   Constants: `OK = 0`, `Usage = 64`, `NotFound = 65`, `NoConfig = 66`, `UnknownAlias = 67`, `Unavailable = 69`, `ExecFailed = 71`, `NoBinary = 72`, `Auth = 77`, `Config = 78`, `Cancelled = 130`.
    *   Type `Error struct { Code int; Msg string; Err error }`, with `Error()`, `Unwrap()`, and constructor `New(code, msg, err)`.
    *   `CodeOf(err) int` returns the code of the first `*Error` in the chain, or 1 if there is none.

#### 4. `internal/exitcode/exitcode_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:** `CodeOf` on nil, a plain error, a wrapped `*Error`, and nested wrapping.

#### 5. `internal/secret/secret.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   Type `Value`, holding an unexported string.
    *   `String()`, `GoString()`, `Format(fmt.State, rune)`, `MarshalJSON()`, and `MarshalText()` all return `[redacted]`.
    *   `Reveal() string` returns the real text.
    *   Constructor `New(string) Value` and method `Empty() bool`.
    *   A doc comment says only `internal/launch` may call `Reveal`.
    *   A plain (non-secret) username gets its own type, `Plain`, which prints normally.

#### 6. `internal/secret/secret_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   Formatting a `Value` never produces the real text: `%v`, `%s`, `%+v`, `%#v`, `%q`, inside a struct, inside a map, through `json.Marshal`, and through a logrus field written to a buffer.
    *   `Reveal` returns the real text.

#### 7. `internal/ref/ref.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `IsReference(s string) bool` is true when `s` contains `://`.
    *   `Split(s string) (store, rest string, err error)` splits on the first `://`. The store name must match `^[A-Za-z0-9_-]+$`.
    *   `CheckPath(p string) error` enforces the P11 path rules: not empty, no leading or trailing `/`, no empty, `.`, or `..` segments, no `#`.
    *   `SplitField(rest string) (path, field string, hasField bool)` splits on the first `#`.
    *   No trimming and no percent-decoding.
    *   Error messages never include the input. They describe the rule that failed.

#### 8. `internal/ref/ref_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   **Valid cases:** `myVault://db/mydb1#password`, `my_store-2://a/b`.
    *   **Invalid cases:**
        *   an empty store name;
        *   a store name with `.` or a space;
        *   a missing path;
        *   `a//b`, `/a`, `a/`, `a/../b`, `a/./b`;
        *   `#` in the path;
        *   an empty field;
        *   a field containing `#`;
        *   leading or trailing whitespace kept as part of the name or path.
    *   No error message contains the input string.

#### 9. `backend/backend.go` (Create)

*   **Type / Scope:** library: the backend interface and its registry.
*   **Proposed Changes:**
    *   The `Backend`, `Entry`, `Candidate`, `Creds`, `Command`, `Problem`, and `Warning` types from the Technical Plan.
    *   `Register` panics on a duplicate or empty name. `Lookup`, and `Names()`, which returns sorted names.
    *   The registry is a package-level map guarded by a mutex.

#### 10. `backend/hostport.go` and `backend/hostport_test.go` (Create)

*   **Type / Scope:** shared helper and its test.
*   **Proposed Changes:**
    *   `ParseHostPort(s string, defaultPort int) (HostPort, error)` accepts `host`, `host:port`, `[ipv6]`, and `[ipv6]:port`.
    *   It rejects an empty host, a port outside 1–65535, and an IPv6 address without brackets when a port is given.
    *   `HostPort{Host string; Port int}`, with `String()`, which puts IPv6 back in brackets.
    *   Tests cover each accepted and rejected form.

#### 11. `backend/postgres/postgres.go` (Create)

*   **Type / Scope:** database family.
*   **Proposed Changes:**
    *   `init()` registers it under the name `postgres`.
    *   **`Decode`:** reads `hosts` (required, at least one, parsed with default port 5432), `database` (optional), and `params` (optional map; values string or integer, any other type is a problem). Reserved keys are a problem: `password`, `passfile`, `user`, `host`, `hostaddr`, `port`, `dbname`, `service`.
    *   **`Candidates()`:** `[{psql}]`.
    *   **`OwnedEnv()`:** `PGPASSWORD PGUSER PGHOST PGHOSTADDR PGPORT PGDATABASE PGSERVICE PGSERVICEFILE PGPASSFILE`.
    *   **`Command`:**
        *   `Args = ["-d", conninfo, passthrough...]`.
        *   `Env` gets `PGUSER` and `PGPASSWORD` when those credentials exist.
        *   The connection string has `host=` and `port=` lists in config order, then `dbname`, then `params` sorted by key.
        *   Each value is written with single quotes, escaping `\` and `'`.
        *   The connection string never contains a user or password.

#### 12. `backend/postgres/postgres_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   The worked example from the Technical Plan, exactly.
    *   One host, with the default port filled in.
    *   IPv6.
    *   An omitted database: no `dbname`.
    *   Quoting of values containing spaces, `'`, and `\`.
    *   Each reserved key rejected.
    *   A boolean value rejected.
    *   `Args` never contains the password or the username, given distinctive marker values.

#### 13. `backend/clickhouse/clickhouse.go` (Create)

*   **Type / Scope:** database family.
*   **Proposed Changes:**
    *   `init()` registers it under the name `clickhouse`.
    *   **`Decode`:**
        *   reads `hosts` (required, at least one, default port 9000), `database`, and `params` (string, integer, or boolean values);
        *   normalises `_` to `-` when checking reserved keys: `password`, `user`, `host`, `port`, `database`, `config-file`, `config`, `ask-password`, `connection`;
        *   warns when there is more than one host, and when a port is 8123 or 8443.
    *   **`Candidates()`:** `[{clickhouse-client}, {clickhouse, [client]}]`.
    *   **`OwnedEnv()`:** `CLICKHOUSE_PASSWORD CLICKHOUSE_USER CLICKHOUSE_HOST CLICKHOUSE_PORT CLICKHOUSE_DATABASE`.
    *   **`Command`:**
        *   `Args = ["--host", h, "--port", p, ("--database", d)?, params..., passthrough...]`, using the first host only.
        *   `params` are sorted by key. A string or integer becomes `--key=value`, `true` becomes `--key`, and `false` is dropped.
        *   `Env` gets `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` when those credentials exist.
        *   When there are several hosts, `Command` also returns the warning `clickhouse uses only the first host (<h:p>); <n> others ignored`.

#### 14. `backend/clickhouse/clickhouse_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   The worked example from the Technical Plan.
    *   Several hosts: only the first is used, and the warning is returned.
    *   A port-8123 warning.
    *   Boolean, string, and integer params.
    *   `ask_password` is rejected as a reserved key, the same as `ask-password`.
    *   No password or username in `Args`.

#### 15. `backend/all/all.go` and `backend/all/all_test.go` (Create)

*   **Type / Scope:** registration bundle and its test.
*   **Proposed Changes:**
    *   `all.go` imports `backend/postgres` and `backend/clickhouse` only for their side effects.
    *   The test reads the subdirectories of `backend/` (excluding `all`) and checks that `backend.Names()` equals that set, so a family missing from `all.go` fails the test.

#### 16. `store/store.go` (Create)

*   **Type / Scope:** library: the store interface and its registry.
*   **Proposed Changes:**
    *   The `Store`, `Instance`, `Ref`, and `RefKey` types from the Technical Plan.
    *   Sentinel errors `ErrAuth`, `ErrNotFound`, `ErrUnavailable`.
    *   `Register` (panics on a duplicate), `Lookup`, `Kinds()`.
    *   `ResolveAll(ctx, map[Instance][]Ref) (map[RefKey]secret.Value, error)` calls each instance's `Resolve` once, so the core doesn't loop over stores itself.

#### 17. `store/vault/vault.go` (Create)

*   **Type / Scope:** secret store.
*   **Proposed Changes:**
    *   `init()` registers the kind `vault`.
    *   **`Decode`:** reads `url` (optional), `mountPath` (required, non-empty, no leading or trailing `/`), and `kvVersion` (optional, 1 or 2). It works out the address: `url`, else `VAULT_ADDR`, else a problem.
    *   **`ParseRef`:** uses `ref.SplitField` and `ref.CheckPath`. The field is required.
    *   **`Resolve`:**
        1. Get the token (`token.go`).
        2. Build the client: `api.DefaultConfig()`, `SetAddress`, a 10-second timeout, `MaxRetries = 0`, and `SetToken`.
        3. Work out the KV version once (`kv.go`).
        4. Read each distinct path once, and pick out the fields.
        5. Map errors as in the Technical Plan.
    *   Every error is wrapped with one of the store sentinels and carries a message naming the store, path, and field, never a value.

#### 18. `store/vault/token.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `getToken(env func(string) (string, bool), helper func() (tokenhelper.TokenHelper, error), storeURL string) (token string, source string, err error)`.
    *   The order is `VAULT_TOKEN`, trimmed, then `helper()`, which in production is `cliconfig.DefaultTokenHelper`, then `.Get()`, trimmed.
    *   The first non-empty result wins.
    *   If the source is the helper or the file, `VAULT_ADDR` is set, and it differs from `storeURL`, return `ErrAuth` with "token from <source> belongs to VAULT_ADDR=<addr>, not <url>".
    *   An empty result is `ErrAuth` with "no Vault token; run `vault login`".

#### 19. `store/vault/kv.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `detectVersion(client, mount)` calls `sys/internal/ui/mounts/<mount>` and reads `options.version`. A denied call is `ErrAuth` with "can't detect KV version of <mount>; set kvVersion".
    *   `read(client, version, mount, path)` uses `client.KVv2(mount).Get` or `client.KVv1(mount).Get`.
    *   `classify(err)` handles three cases:
        *   a 403 leads to a `lookup-self` call, then `ErrAuth` with one of the two messages;
        *   a not-found result is `ErrNotFound`;
        *   a network error or a 5xx is `ErrUnavailable`.

#### 20. `store/vault/vault_test.go` (Create)

*   **Type / Scope:** unit test, with an `httptest` server that imitates Vault.
*   **Proposed Changes:**
    *   **Reads:** KV v2 read; KV v1 read; `kvVersion` set, so no mount lookup is made.
    *   **Detection and access errors:** detection denied; 404 is `ErrNotFound`; a deleted v2 secret; a missing field; a non-string field.
    *   **403 handling:** a 403 with `lookup-self` failing (expired); a 403 with `lookup-self` succeeding (no policy).
    *   **Unavailable:** a 500, and a closed port, are `ErrUnavailable`.
    *   **One read per path:** username and password on the same path cause one request, checked with a request counter.
    *   **Token handling, with a fake environment and a fake helper:**
        *   `VAULT_TOKEN` wins;
        *   the helper is used when `VAULT_TOKEN` is unset;
        *   an empty token from both sources;
        *   the address-mismatch refusal;
        *   whitespace trimming.
    *   **`VAULT_AGENT_ADDR` is ignored.**
    *   **No error string contains the secret value.**

#### 21. `store/pass/pass.go` (Create)

*   **Type / Scope:** secret store.
*   **Proposed Changes:**
    *   `init()` registers the kind `pass`.
    *   **`Decode`:** reads `storeDir` (optional, leading `~` expanded using the home directory seam).
    *   **`ParseRef`:** uses `ref.CheckPath`. A `#` is an error.
    *   **`Resolve`, for each distinct path:**
        1. Check that `<dir>/<path>.gpg` is a regular file; otherwise `ErrNotFound`.
        2. Run `<passBin> show -- <path>` with `PASSWORD_STORE_DIR=<dir>` added to the inherited environment. stdin and stderr are connected to dbx's own; stdout is captured.
        3. Take the text up to the first `\n` and remove one trailing `\r`. An empty value is `ErrNotFound`. A non-zero exit is `ErrAuth`. A missing binary is `ErrUnavailable`.
    *   The `passBin` seam defaults to `exec.LookPath("pass")`.

#### 22. `store/pass/pass_test.go` (Create)

*   **Type / Scope:** unit test, with a fake `pass` shell script written to `t.TempDir()`.
*   **Proposed Changes:**
    *   First-line extraction; CRLF; an empty first line.
    *   A folder path, with no `.gpg` file, is `ErrNotFound` without running `pass`.
    *   A non-zero exit; `pass` missing.
    *   `~` expansion; `PASSWORD_STORE_DIR` passed through.
    *   A path with `..` rejected by `ParseRef`.

#### 23. `store/all/all.go` and `store/all/all_test.go` (Create)

*   **Type / Scope:** registration bundle and its test.
*   **Proposed Changes:** the same pattern as `backend/all`, for `store/vault` and `store/pass`.

#### 24. `internal/config/locate.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Locate(flagPath string, env func(string) (string, bool), home string, exists func(string) bool) (path string, checked []string, err error)`.
    *   It implements the four-step lookup from the Technical Plan.
    *   An `exitcode.NoConfig` error lists `checked`.

#### 25. `internal/config/schema.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   Types:
        *   `Config{Path string; Log LogConfig; Rex RexConfig; Stores map[string]store.Instance; DBs map[string]DB; Warnings []Problem}`;
        *   `LogConfig{Level string; File string}`;
        *   `RexConfig{OpenInNewBlock bool; Placement string; Ratio float64; Focus bool; LabelWithAlias bool}`;
        *   `DB{Alias, Family string; Tags []string; Username Credential; Password Credential; Entry backend.Entry; Backend backend.Backend}`;
        *   `Credential{Set bool; Plain string; Ref store.Ref; Store store.Instance}`.
    *   Defaults:
        *   log: `level=info`;
        *   rex: `openInNewBlock=false`, `placement=right`, `ratio=0.5`, `focus=true`, `labelWithAlias=true`.
    *   The known key names for each table are used by `keys.go`.

#### 26. `internal/config/load.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Load(path string, env func(string) (string, bool), home string) (*Config, error)`.
    *   **First pass:** `toml.DecodeFile` into a raw struct holding `log`, `rex`, `secretStore` as `map[string]toml.Primitive`, and `db` as `map[string]toml.Primitive`.
    *   **Then:**
        1. Check key spelling (`keys.go`).
        2. Decode the top-level tables.
        3. Decode each store through its kind.
        4. Check that all Vault stores share one address.
        5. Decode each entry: the common fields, then the family's `Decode`.
        6. Classify `username` and `password` through `ref`, then `ParseRef`.
    *   It collects every `Problem`.
    *   If there are any errors, it returns an `exitcode.Config` error holding the full list. Otherwise it returns `Config`, with warnings attached.

#### 27. `internal/config/keys.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `checkKeys(md toml.MetaData, known map[string][]string) []Problem` walks `md.Keys()`.
    *   Each key is matched case-sensitively against the known keys for its parent table. For `db.<alias>` tables, the known keys are the common keys plus the family's keys, which each backend exposes through an optional `Keys() []string` method on its `Entry` decoder.
    *   An unknown key gets a suggestion when a known key is within edit distance 2. The comparison ignores case, so `mountpath` suggests `mountPath`.
    *   Levenshtein distance is implemented locally, in about 20 lines.

#### 28. `internal/config/problem.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Problem{Severity (Error|Warning); Where string; Msg string}`. `Where` is a dotted path such as `db.mydb1.password`.
    *   `String()` gives `<file>: <where>: <msg>`.
    *   A helper builds credential problems that never include values.

#### 29. `internal/config/show.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Redacted(raw []byte) []byte` goes line by line. A line matching `^\s*password\s*=\s*(.*)$` whose value, without its quotes, doesn't pass `ref.Split` gets its value replaced with `"[redacted]"`.
    *   It works on files that don't parse.
    *   Known limit, documented: a password inside an inline table or a multi-line string isn't caught.

#### 30. `internal/config/*_test.go` and `internal/config/testdata/*.toml` (Create)

*   **Type / Scope:** unit tests and fixture configs.
*   **Proposed Changes:**
    *   **Lookup:** the full `Locate` matrix with `t.Setenv`-style fake environments:
        *   the flag wins;
        *   `DBX_CONFIG_HOME` is missing;
        *   XDG is relative, empty, or set but missing (falls through);
        *   the default is missing.
    *   **Load:**
        *   the example config loads;
        *   unknown key with a suggestion;
        *   wrong case (`mountpath`);
        *   unknown family;
        *   unknown store kind;
        *   unknown store in a reference, listing the defined stores;
        *   plain password rejected without echoing the value;
        *   two Vault stores with different addresses;
        *   several errors reported together;
        *   the ClickHouse multi-host warning doesn't fail the load;
        *   a TOML syntax error with its line number.
    *   **`Redacted`:** a plain password is replaced; a reference is kept; a broken file is still redacted.

#### 31. `internal/launch/plan.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Plan(db config.DB) LaunchPlan` holds the backend, candidates, references, and the non-secret parts. Used by `--dry-run` and `info`.
    *   `Resolve(ctx, plan) (backend.Creds, error)` groups the references by store and calls `store.ResolveAll`.
    *   Store sentinels are mapped to exit codes: `ErrAuth`→77, `ErrNotFound`→65, `ErrUnavailable`→69.

#### 32. `internal/launch/env.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `BuildEnv(inherited []string, owned []string, set map[string]secret.Value) []string`.
    *   It drops every inherited entry whose name is in `owned` or starts with `VAULT_`, then appends `set`, sorted by name. `Reveal` is called here and nowhere else.
    *   The result has no duplicate names.

#### 33. `internal/launch/exec.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Launcher{LookPath func(string) (string, error); Exec func(string, []string, []string) error; Environ func() []string; Log *logging.Logger}`. Production uses `exec.LookPath`, `syscall.Exec`, and `os.Environ`.
    *   `Launch(ctx, db, passthrough) error` runs steps 5–10 of the connect flow.
    *   On `LookPath`, `exec.ErrDot` counts as not found, and the error lists the PATH that was searched (exit 72).
    *   `argv[0]` is the candidate name that was found.
    *   Before exec, it writes the audit entry and closes the log. If exec fails, it reopens the log, writes "exec failed", and returns exit 71.

#### 34. `internal/launch/*_test.go` (Create)

*   **Type / Scope:** unit tests.
*   **Proposed Changes:**
    *   **`BuildEnv`:**
        *   a stale `PGPASSWORD` is replaced, not duplicated;
        *   `PGUSER` and `PGHOST` are removed;
        *   every `VAULT_*` variable is removed;
        *   an entry with no password sets no `PGPASSWORD` and keeps no inherited one;
        *   no duplicates in any case.
    *   **`Launch`, with a fake `Exec` that records its arguments:**
        *   path, argv, and env for both families;
        *   the `clickhouse client` fallback;
        *   binary not found;
        *   `ErrDot`;
        *   exec failure (exit 71);
        *   the audit entry written before `Exec` is called;
        *   the password never appears in argv or in the audit file.

#### 35. `internal/rex/rex.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Opener{Env func(string) (string, bool); RexBin func() (string, error); Run func(ctx, bin string, args []string) error; Self func() (string, error)}`.
    *   `ShouldOpen(cfg config.RexConfig, here, dryRun bool) bool`.
    *   `Open(ctx, cfg, alias, configPath string, verbose bool, passthrough []string) error` builds the `rex run` arguments described in the Technical Plan, with `--timeout 2s` and the ratio converted to a percentage between 1 and 99. It runs them with a 3-second context deadline as a backstop. It returns nil, or an error whose message is the warning reason.
    *   No environment variables are passed to `rex`.

#### 36. `internal/rex/rex_test.go` (Create)

*   **Type / Scope:** unit test, with a fake `Run` and a fake `rex` script.
*   **Proposed Changes:**
    *   **`ShouldOpen` truth table:** `REX_SERVER` unset or empty; `openInNewBlock` false; `--here`; `--dry-run`.
    *   **Arguments for each placement:** `right`, `below`, `window` (no `--split` or `-b`). Without `REX_BLOCK`: no `-b`.
    *   **Label on and off.**
    *   **The inner command:** includes `--here`, `--config <path>`, `--verbose` when set, and the passthrough arguments after `--`.
    *   **Failures:**
        *   `rex` not found;
        *   a non-zero exit;
        *   a timeout, simulated by a fake that blocks, which returns within the deadline.

#### 37. `internal/picker/picker.go` (Create)

*   **Type / Scope:** library (bubbletea model).
*   **Proposed Changes:**
    *   `Pick(entries []Item, tty *os.File) (alias string, err error)`.
    *   A `bubbles/list` model with filtering. Items show the alias, family, first host, and tags.
    *   Enter returns the alias. Esc, `q` (when not filtering), and Ctrl-C return `ErrCancelled`.
    *   The program uses `tea.WithInput(tty)` and `tea.WithOutput(tty)`.
    *   `Pick` returns only after `Program.Run` has returned, so the terminal is restored.

#### 38. `internal/picker/picker_test.go` (Create)

*   **Type / Scope:** unit test of the model's `Update` function.
*   **Proposed Changes:** Enter on the second item returns its alias; Esc, `q`, and Ctrl-C cancel; filtering narrows the items; an empty list isn't constructed (the caller handles it).

#### 39. `internal/ui/list.go`, `internal/ui/info.go`, `internal/ui/dryrun.go` (Create)

*   **Type / Scope:** library (lipgloss rendering).
*   **Proposed Changes:**
    *   Each renderer takes an `io.Writer` and an `isTTY bool`. With a terminal, it uses lipgloss tables and styles; without one, plain text separated by tabs.
    *   **`list`:** columns and `--tag` filtering as in the Technical Plan. `RenderListJSON(w, path, entries)` writes the unstable JSON shape from the Technical Plan with `encoding/json`, from a dedicated struct with no credential fields.
    *   **`info`:** fields as in the Technical Plan.
    *   **`dryrun`:** prints the binary, argv, the variables set (secret ones shown as `<reference>`), and the names of the variables removed.

#### 40. `internal/ui/*_test.go` and `internal/ui/testdata/*.golden` (Create)

*   **Type / Scope:** golden-file tests.
*   **Proposed Changes:**
    *   Plain-text output for `list` (with and without `--tag`), `info`, and `dryrun`, compared with golden files. `-update` regenerates them.
    *   `list --json` golden output, which checks `schemaVersion: 0`, `unstable: true`, and that no reference or username appears.
    *   With a terminal, only a smoke test that no secret marker appears.

#### 41. `internal/logging/logging.go` and `internal/logging/audit.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `New(cfg config.LogConfig, verbose bool, stderr io.Writer, statePath string) (*Logger, error)`.
    *   **stderr:** a logrus logger with a text formatter that prefixes `dbx:`, at the configured level, or `debug` with `verbose`.
    *   **Audit file:**
        *   The file is `cfg.File` (with `~` expanded), else `$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`.
        *   dbx creates a missing parent directory with mode 0700, opens the file `O_APPEND|O_CREATE|O_WRONLY` with mode 0600, and uses a JSON formatter.
        *   A failure to open it prints one warning and continues without an audit file. It isn't fatal, so a read-only home directory doesn't block connecting.
    *   **`Audit(event string, fields AuditFields)`** writes to the audit file whatever the level.
        *   `AuditFields{Alias, Family string; Hosts []string; Refs []string; Binary string; Outcome string; ExitCode int}`.
    *   `Close()` flushes and closes the audit file.

#### 42. `internal/logging/*_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   **The audit file:**
        *   is created with mode 0600 and its directory with 0700;
        *   gets audit entries even at `level=error`;
        *   holds one JSON object per line;
        *   never contains a `secret.Value`'s real text.
    *   **`--verbose`:** switches to `debug`.
    *   **An unwritable path:** produces a warning, not an error.

#### 43. `internal/cli/root.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   `Execute(args []string) int` builds the cobra tree with `SilenceErrors` and `SilenceUsage`. It prints any error once, as `dbx: <message>` (each config problem on its own line), and returns `exitcode.CodeOf(err)`.
    *   Persistent flags: `--config <file>` and `--verbose`.
    *   With no subcommand, the root command runs the picker flow:
        *   no terminal: print usage, exit 64;
        *   zero entries: a message, exit 0;
        *   cancelled: exit 130;
        *   otherwise: the shared connect flow (`connect.go`) with the chosen alias.
    *   Cobra's flag-parsing errors map to exit 64.

#### 44. `internal/cli/connect.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   `dbx connect <alias> [--here] [--dry-run] [-- <client args>]`. Uses `cobra.ExactArgs(1)` before `--`, and `ArgsLenAtDash` to split off the passthrough arguments.
    *   `runConnect` steps:
        1. Load the config.
        2. Look up the alias (exit 67, with the nearest alias suggested).
        3. If `rex.ShouldOpen`, try `rex.Open`. On success, write the audit entry and return. On failure, warn and continue.
        4. With `--dry-run`, render the dry run and return.
        5. Otherwise, call `launch.Launch`.
    *   `ValidArgsFunction` completes aliases from the config. If the config can't be loaded, it returns no completions without an error.

#### 45. `internal/cli/list.go`, `internal/cli/info.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:** `list [--tag t]... [--json]` and `info <alias>`, with alias completion. The `--json` help text says "unstable: the output shape may change". Both load the config and call the `internal/ui` renderers, passing `term.IsTerminal(stdout)`, using `golang.org/x/term`, which bubbletea already brings in.

#### 46. `internal/cli/config.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   **`config show`:** locates the file (exit 66 if not found), reads it, and prints its path and then `config.Redacted(contents)`. It doesn't validate.
    *   **`config check`:** locates and loads the file, and prints every problem, errors then warnings. Exit 78 with any errors, 0 otherwise. With no problems, it prints `dbx: <path>: OK`.

#### 47. `internal/cli/*_test.go` (Create)

*   **Type / Scope:** command-level tests, running `Execute` with fake seams for the environment, launcher, and Rex opener.
*   **Proposed Changes:** the exit code and output for each command:
    *   a bad flag: 64;
    *   unknown alias: 67;
    *   config error: 78, with every problem printed;
    *   `config show` on an invalid file;
    *   `config check` with warnings only: 0;
    *   a passthrough after `--` reaches the launcher;
    *   a Rex failure gives one warning, then the launcher is called;
    *   `REX_SERVER` unset means the opener is never called;
    *   bare `dbx` without a terminal: 64.

#### 48. `test/integration/connect_test.go` (Create)

*   **Type / Scope:** end-to-end test, build tag `integration`.
*   **Proposed Changes:**
    *   It builds `./cmd/dbx` into `t.TempDir()`, writes a config pointing at the local Vault (`VAULT_ADDR` and `VAULT_TOKEN` from `mise.local.toml`), and seeds a secret over HTTP.
    *   It puts fake `psql` and `clickhouse-client` scripts first on PATH. Each writes its argv and environment to a file and exits 0.
    *   It runs `dbx connect` for each family.
    *   It checks that the password is in the environment file but not in argv or the audit log, and that an exported stale `PGPASSWORD` and `VAULT_TOKEN` didn't reach the client.
    *   It's skipped with a message when `VAULT_ADDR` isn't reachable.

#### 49. `docs/config.example.toml` (Create)

*   **Type / Scope:** documentation.
*   **Proposed Changes:** the example config from the RFC, with a comment on every key giving its type, default, and allowed values.
    *   The `[log]` and `[rex]` tables are included, with defaults.
    *   It loads cleanly: the config tests load it as a fixture.

#### 50. `README.md` (Modify)

*   **Type / Scope:** documentation.
*   **Proposed Changes:** add these user sections:
    *   install: `go install github.com/lsxliron/dbx/cmd/dbx@latest`;
    *   quick start;
    *   config file location and lookup order;
    *   the reference grammar;
    *   each command;
    *   Rex integration and its `VAULT_TOKEN` limit;
    *   logging and the audit file;
    *   exit codes.

    Add a "Security notes" section:

    *   what the threat model covers;
    *   `psql` child processes inherit `PGPASSWORD`;
    *   `~/.pgpass` is still honoured when `password` is omitted;
    *   the honoured `VAULT_*` variables;
    *   old ClickHouse clients aren't supported;
    *   the untested Rex restore-state exception.

    Update the development section with the new `mise` tasks (build, test, integration test, lint).

#### 51. `mise.toml` (Modify)

*   **Type / Scope:** build configuration.
*   **Proposed Changes:** add tasks:
    *   `build` (`go build -o dbx ./cmd/dbx`);
    *   `test` (`go test ./...`);
    *   `test:integration` (`go test -tags integration ./test/integration/...`, depending on `start_vault` having run);
    *   `lint` (`gofmt -l .` must print nothing, plus `go vet ./...`).

    The existing `[env]` and `start_vault` stay as they are.

#### 52. `.gitignore` (Modify)

*   **Type / Scope:** repository configuration.
*   **Proposed Changes:** add `/dbx` (the built binary).

#### 53. `docs/designs/dbx-design.md` (Create, at finalization)

*   **Type / Scope:** design document.
*   **Proposed Changes:** the finalized copy of this draft. It gets its own file name so the approved RFC at `docs/designs/dbx.md` isn't overwritten. The filename is confirmed at the finalization step.

### Verification Plan

*   **Compilation/Build:** `mise run build` produces `./dbx`.
*   **Unit Tests:** `mise run test` (`go test ./...`), with `-race` in CI.
*   **Static Analysis & Linting:** `mise run lint` (`gofmt -l` prints nothing; `go vet ./...` passes).
*   **Test Coverage Requirement:** 80% or more statement coverage for `internal/config`, `internal/launch`, `internal/ref`, `internal/secret`, `backend/*`, and `store/*`. No target for `internal/picker` and `internal/ui` beyond the listed tests.
*   **E2E/Integration:** `mise run start_vault`, then `mise run test:integration` (file 48).
*   **Manual checks before release:**
    *   `dbx connect` to a real PostgreSQL. `ps eww <psql pid>` from a second user shows nothing; from the same user it shows `PGPASSWORD`, as documented.
    *   `dbx connect` to a real ClickHouse with a current client. Verify `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD`, and whether `~/.clickhouse-client/config.xml` overrides them.
    *   Inside Rex with `openInNewBlock = true`: a block opens and connects. With the Rex server stopped: one warning, then an in-place connect.
    *   In Ghostty or iTerm: no Rex call, no warning.
    *   The Rex restore-state test: restart Rex with a dbx-launched `psql` block open, then inspect `program_resume_records` for `PGPASSWORD`. Required, but it doesn't block the release; the result goes in the README.

--------------------------------------------------------------------------------

*Drafted with EGM*
