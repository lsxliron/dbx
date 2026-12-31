# dbx: connect to databases by alias, with credentials from secret stores

*   **Author:** lsxliron
*   **Status:** Proposed
*   **Date:** 2026-12-23
*   **Predecessor:** [RFC: dbx](dbx.md), approved, with Amendment 1
*   **Labels:** P2, P5, P8, P11, P13 and similar refer to the RFC's [second-review proposals](dbx.md#second-review-proposals-and-their-status). Each is glossed where it's first used.

--------------------------------------------------------------------------------

## Overview

dbx is a command-line tool, written in Go, for one developer on their own machine. The developer lists the databases they use in a TOML file. Each entry has a short alias, the database family, the hosts, and references that say where the username and password are kept in a secret store. The file holds no secrets.

`dbx connect <alias>` reads the credentials from the secret store. It then replaces its own process with the database's native client, `psql`, `clickhouse-client` or `mongosh`, and passes the password in that client's environment. From there the developer works in the client as they normally would.

dbx supports PostgreSQL, ClickHouse and MongoDB (added after the first version), and two secret stores: HashiCorp Vault (KV) and `pass`. When dbx runs inside the Rex terminal and the config allows it, dbx opens the client in a new Rex block instead of the current terminal.

### Terms

*   **Rex:** a terminal multiplexer by Superlogical. It arranges terminal sessions as blocks in windows, and it can restore them after Rex restarts. The `rex` CLI talks to a local Rex server. Inside a Rex terminal, `REX_SERVER` names that server and `REX_BLOCK` names the current block.
*   **Block:** a pane in a Rex window, such as a terminal. A **split** places a new block beside an existing one.
*   **Restore state (program-resume records):** what Rex saves so it can bring blocks back after it restarts: each block's command and starting environment, and a **restart command** that a program can report with the OSC 7577 escape sequence.
*   **The Rex restore-state test:** the check of whether Rex's saved state captures `PGPASSWORD` or `CLICKHOUSE_PASSWORD` from a client's environment.
*   **pinentry:** the GnuPG program that asks for a key's passphrase when `pass` decrypts an entry. It needs a usable terminal.
*   **Reference:** a string such as `myVault://db/mydb1#password` that says where a secret lives, not what it is.
*   **Launch plan:** dbx's description of what to run: the client binary, its arguments, and the environment, with references in place of secrets until they're resolved.

## The Problem

A developer who works with many databases has to remember two things for each one: how to reach it (host, port, database name, TLS settings) and where its credentials are kept (which Vault path and field, or which `pass` entry). Today they either:

*   **look the credentials up by hand and paste them into the client.** Each connection takes several manual steps, and the password ends up on the clipboard and sometimes in shell history;
*   **keep a shell alias or function per database**, such as `PGPASSWORD=$(vault kv get -field=password secret/x) psql -h ...`. That works for one database. With many, each alias is written by hand, nothing checks it, there's no list of what's configured, and each one repeats the same Vault or `pass` plumbing;
*   **use each client's own alias files**, such as `pg_service.conf` plus `.pgpass`. These cover one database family each, and they store the password on disk in plain text.

dbx replaces all three with one config file that holds no secrets, can be listed and browsed, and is checked when it's loaded. Credentials are fetched at the moment of connecting and handed only to the client process.

dbx is not justified for someone with one or two databases. A shell alias is cheaper there. Its value grows with the number of databases, families, and secret stores the developer uses.

## Goals

### Commands

*   `dbx connect <alias>` opens an interactive session in the native client (`psql`, `clickhouse-client` or `mongosh`) for a configured PostgreSQL, ClickHouse or MongoDB database.
    *   `dbx connect --dry-run <alias>` prints what `connect` would run, with references in place of secrets. It never contacts a secret store.
*   `dbx` with no arguments opens a picker (bubbletea). Choosing an entry runs the same connect path.
    *   The picker appears only when stdin and stdout are both terminals.
    *   Esc or Ctrl-C cancels it, and so does `q` when the user isn't typing a filter.
*   `dbx list` shows the configured connections as a table (lipgloss), with `--tag` filtering. When output isn't a terminal, it prints plain text. `--json` prints the same entries as JSON. This output is marked **unstable**: its shape may change without notice until the schema is finalized (P8, the `list --json` schema, deferred).
*   `dbx info <alias>` shows an entry: its family, hosts, database, references, the kind of each referenced store, and which config file it came from. It never contacts a secret store.
*   `dbx config show` prints the active config file and its path. It works even when the config fails validation, so the user can see what dbx is reading. Every `password` key whose value isn't a reference is shown as `[redacted]`, in case a real password was pasted there. A file that doesn't parse as TOML isn't printed; dbx shows only its path and the syntax error's position.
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
*   The client's environment is built explicitly. Every variable for that database family (`PG*`, `CLICKHOUSE_*` or `DBX_MONGO_*`) and every `VAULT_*` variable is removed before dbx adds its own. A stale password exported in the shell can't reach the wrong server, and the Vault token never reaches the client. (A password file such as `~/.pgpass` or a ClickHouse `config.xml` still can; see Open Questions and Risks.)
*   Other non-root users on the machine can't read the password. On Linux, `/proc/<pid>/environ` is readable only by the process's owner and root. On macOS, the kernel returns another process's environment only to the same user or root.

### Config and diagnostics

*   **One TOML config file, which can import others.** It's found through `--config`, then `$DBX_CONFIG_HOME`, `$XDG_CONFIG_HOME/dbx`, and `~/.config/dbx`. Its `[imports]` table lists more files to read, so entries can be split by environment or team (`dev.toml`, `prod.toml`). All the files are loaded and validated together.
*   **Strict validation at load.** Any error rejects the whole file for every command except `dbx config show` (author decision). Errors name the entry and key and suggest the nearest valid key. A typo is reported, not ignored.
*   **Logging.** Everything dbx prints to stdout or stderr is also written to a log file (`$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`). The level is set in the config, `info` by default, and applies to both. `--verbose` switches to `debug`. At `info`, dbx prints a "connecting" line before it reads secrets, so a slow Vault or a pinentry prompt doesn't look like a hang.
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
*   **A token per Vault server.** Vault stores may use different servers, but dbx has one Vault token and sends it to whichever store an entry uses; getting a token for the right server is up to the user.
*   **Old ClickHouse clients** that don't read `CLICKHOUSE_PASSWORD`. dbx doesn't check the client version.
*   **Layered config files.** Imports only add files: an alias or store defined twice is an error, and nothing overrides anything.
*   **Translating `params`** into a common vocabulary. Each family's `params` use that client's own option names.
*   **dbx trying hosts itself** for a client that accepts only one host.
*   **A built-in SQL client, SSH tunnels, Windows support, and runtime plugins.**
*   **Recording how a session ended.** dbx is gone once the client starts, so the log file records only that the connection was started.
*   **A stable `dbx list --json` schema.** The first version ships `--json` as unstable. The schema is finalized once it's known how Rex will render the data.
*   **A native Rex picker block.** Rex has no such block type yet.

## Open Questions

Decisions settled while drafting are listed in the Technical Plan's decisions table. These remain to verify before or during implementation:

*   **ClickHouse password file (release gate for the ClickHouse backend):** answered. Current `clickhouse-client` reads `CLICKHOUSE_USER` only when its config has no `user`, and `CLICKHOUSE_PASSWORD` only when it has no `password` or `ssh_key_file`; a `connections_credentials` entry named after the host (or the `--connection` name) replaces both (`programs/client/Client.cpp` at 8c46c6f, lines 395–403). So dbx warns before exec when the client's config would win (see the ClickHouse row "Client config check"), and the README says so.
*   **ClickHouse variables (release gate for the ClickHouse backend):** do `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` both work in current `clickhouse-client`, and in which version were they added? If `CLICKHOUSE_USER` isn't read, dbx passes `--user <name>` instead; the username then shows in `ps`, which P13 (usernames out of `ps`) accepts for ClickHouse. If `CLICKHOUSE_PASSWORD` isn't read, the ClickHouse backend doesn't ship.
*   **The Rex restore-state test:** does Rex's restore state capture `PGPASSWORD` or `CLICKHOUSE_PASSWORD`? This is required work, but it doesn't block the release.
*   **Rex timeouts:** `rex run --timeout` limits each connection and each request (per `rex run --help`). Can a block-creation request that times out still create a block? See Risks.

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
    *   The log file gets the same "connecting" line, with no secret in it.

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
    *   dbx asks Rex to open a new block next to the current one that runs `dbx connect --here mydb1`.
    *   That inner dbx reads the secret and replaces itself with `psql` in the new block.
    *   No secret is sent to Rex.
    *   The original terminal returns to its prompt.

### CUJ 4: Rex can't be reached

*   **Given**: as CUJ 3, but the Rex server isn't responding.
*   **When**: the user runs `dbx connect mydb1`.
*   **Then**: after the 2-second timeout, dbx prints one warning saying why Rex wasn't used, and connects in the current terminal as in CUJ 1.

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

### CUJ 7: The inner dbx fails in a new Rex block

*   **Given**: as CUJ 3, but the new block's shell has no Vault token.
*   **When**: the user runs `dbx connect mydb1`.
*   **Then**:
    *   The outer dbx hands off to Rex and exits 0.
    *   In the new block, the inner dbx prints the error with the `vault login` hint, which also goes to the log file, and waits for Enter.
    *   After Enter, it exits 77 and Rex closes the block.

## Technical Plan (Architecture)

### Decisions made while drafting

This table is the single list of decisions made while drafting. In the Source column, **Author** means the author chose among options presented during drafting. **Follows from earlier decisions** means the choice had one defensible answer, given the RFC and the rows above. Rejected options are in Alternatives Considered.

| Topic | Decision | Source |
| :--- | :--- | :--- |
| Go module path | `github.com/lsxliron/dbx`. | Author |
| Backend registration | Full backend interface. Each family package registers itself in `init()`. `backend/all` imports every family, and `main` imports `backend/all`. Secret stores follow the same pattern (`store/all`). | Author |
| Validation scope | Any config error rejects the whole file for every command except `config show`. | Author |
| New commands | `dbx config show` and `dbx config check`. | Author |
| Exit codes | Distinct codes in the sysexits range (table below). | Author |
| ClickHouse with several hosts | Use the first host and print a warning. `config check` reports it as a warning. | Author |
| Entry point | `cmd/dbx/main.go`. | Author |
| `[rex]` keys | `openInNewBlock` (off by default), `placement`, `ratio`, `focus`, `labelWithAlias`. | Author |
| OSC 7577 restart command | Not reported for now. Revisit after the Rex restore-state test. | Author |
| `PSQLRC` technique | Deferred. The README documents that `psql`'s child processes inherit `PGPASSWORD`. | Author |
| CLI framework | cobra (`spf13/cobra`). | Author |
| Rex mechanism | The `rex run` CLI, the only documented route, with a 2-second timeout. | Follows from earlier decisions |
| Loop marker (`--here`) | A `--here` flag on `connect` tells the inner dbx to connect in place. | Follows from earlier decisions |
| TOML library | `BurntSushi/toml`, for `Primitive` (decoding in two stages) and `MetaData.Keys()`/`Undecoded()`. | Follows from earlier decisions |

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
   backend/*      store/*                  internal/logging (logrus; stdout/stderr copied to the log file)
   postgres       vault  (Vault Go SDK)    internal/secret  (redacting Value type)
   clickhouse     pass   (pass show)       internal/exitcode
   all            all                      internal/ref     (reference grammar)
                                           internal/problem (config problems)
```

What each package does:

*   **`cmd/dbx`:** `main`. Imports `internal/cli`, `backend/all`, and `store/all`. Calls `cli.Execute(os.Args[1:])` and exits with the returned code.
*   **`internal/cli`:** the cobra command tree: `dbx` (picker), `connect`, `list`, `info`, `config show`, `config check`, `config generate`. Global flags: `--config`, `--verbose`. Every command except `config show`, `config generate`, `help`, and `completion` loads the config through `internal/config` first. `config show` loads it only for its `[log]` settings, and shows the files whether or not it loads. Alias completion offers nothing when the config is invalid.
*   **`internal/config`:**
    *   finds the config file;
    *   reads the files it imports (`imports.go`), recursively, each once, rejecting cycles;
    *   decodes each file in two passes;
    *   checks exact key spelling and case;
    *   asks each backend and store to decode its own fields;
    *   parses references;
    *   collects every problem.
*   **`internal/launch`:** turns an entry into a launch plan, resolves secrets, builds the environment, finds the binary, closes the log file, and calls `syscall.Exec`.
*   **`internal/rex`:** decides whether to open a new Rex block, builds and runs the `rex run` command, and reports success or a reason for the fallback.
*   **`internal/picker`:** the bubbletea picker. Returns the chosen alias, or "cancelled", after restoring the terminal.
*   **`internal/ui`:** lipgloss rendering for `list`, `info`, and `--dry-run`, with plain text when stdout isn't a terminal.
*   **`internal/logging`:** logrus setup for stderr, and the writer that copies everything dbx prints on stdout and stderr to the log file.
*   **`internal/ref`:** the reference grammar: splitting `<store>://<rest>` and checking paths and fields.
*   **`internal/version`:** dbx's version, read from the build information the Go toolchain embeds (`runtime/debug.ReadBuildInfo`): the module version for a build of a tagged commit, such as `v0.1.0`; otherwise `dev` and the short commit, with `-dirty` when the build had uncommitted changes (Go counts untracked files too), such as `dev 942bcd2-dirty`; or `dev` without version-control information. No build flags are needed.
*   **`internal/problem`:** the `Problem` type (severity, location, message) shared by `backend`, `store`, and `internal/config`. It imports nothing from dbx, so there's no import cycle.
*   **`internal/secret`:** a `Value` type holding a secret. Its `String`, `GoString`, `Format`, and `MarshalJSON` methods all return `[redacted]`. Only `Reveal()` returns the real text, and only `internal/launch` calls it, when building the environment.
*   **`internal/exitcode`:** exit-code constants, plus an error type that carries a code.
*   **`backend`, `backend/postgres`, `backend/clickhouse`, `backend/mongodb`, `backend/all`:** the family interface, its registry, and the three families.
*   **`store`, `store/vault`, `store/pass`, `store/all`:** the store interface, its registry, and the two stores.

### Interfaces (pseudocode)

```go
// package backend
type Backend interface {
    Name() string                                   // "postgres", "clickhouse", "mongodb"
    // Decode reads the family-specific fields of one [db.<alias>] table.
    // Common fields (family, tags, username, password) are decoded by the core.
    Decode(alias string, raw toml.Primitive, md toml.MetaData, dc DecodeContext) (Entry, []problem.Problem)
    Keys() []string                                 // family-specific keys, exact spelling; used by the key-spelling check
    Candidates() []Candidate                        // binaries to look for, in order
    OwnedPrefixes() []string                        // e.g. ["PG"]: inherited variables with these prefixes are removed
    // Command builds the client's arguments and environment.
    // creds holds resolved values; it is never logged.
    Command(e Entry, creds Creds, passthrough []string) Command
}
type Entry interface {
    Hosts() []HostPort                              // for list, info, and the "connecting" line
    Database() string                               // "" if omitted
}
type HostPort struct { Host string; Port int }      // Port 0: not written in the config
type DecodeContext struct { Env func(string) (string, bool); Home string } // no globals in decoders
type Candidate struct { Bin string; LeadingArgs []string }   // {"clickhouse", ["client"]}
type Creds struct { User *secret.Value; Password *secret.Value } // nil when not configured
type Command struct { Args []string; Env map[string]secret.Value } // Args never hold secrets
func Register(b Backend)            // called from each family's init(); panics on a duplicate name
func Lookup(name string) (Backend, bool)
func Names() []string               // sorted; used in errors and by the registry test

// package store
type Store interface {
    Kind() string                                   // "vault", "pass"
    Decode(name string, raw toml.Primitive, md toml.MetaData, dc backend.DecodeContext) (Instance, []problem.Problem)
    Keys() []string                                 // keys for this kind besides "kind", exact spelling
}
type Instance interface {
    Name() string                                   // the section name, e.g. "myVault"
    Kind() string                                   // "vault", "pass"
    Location() string                               // Vault address or pass directory, for info
    ParseRef(rest string) (Ref, error)              // offline; rest is the text after "<name>://"
    Resolve(ctx context.Context, refs []Ref) (map[RefKey]secret.Value, error) // batched
}
type Ref interface { Key() RefKey; String() string } // String() is the reference text, safe to print
type RefKey struct { Store, Path, Field string }    // unique across stores
// Vault instances also implement store.ServerAddresser (ServerAddress() string), used to warn when stores use different servers.
var ErrAuth, ErrNotFound, ErrUnavailable error     // wrapped by stores; mapped to exit codes by the core
func Register(s Store)              // called from each store's init(); panics on a duplicate kind
func Lookup(kind string) (Store, bool)
func Names() []string               // registered kinds, sorted
```

For `--dry-run`, `internal/launch` calls `Command` with placeholder `Creds`: each reference becomes its own text, such as `<myVault://db/mydb1#password>`, and a plain username stays as written. These placeholders hold no secret, so `launch` can reveal them to `internal/ui` for printing.

`backend/all` and `store/all` exist only to import every implementation package. A test in each lists the subdirectories of `backend/` (or `store/`) and checks that `Names()` returns exactly those names. A package missing from `all` then fails the tests, instead of being absent from the registry at runtime with no error.

### Config file

Lookup order (first match wins):

1. **`--config <file>`:** explicit. If the file is missing, exit 66.
2. **`$DBX_CONFIG_HOME/config.toml`:** used when the variable is set and non-empty. It must be an absolute path; a relative one is a config error (exit 78) that names the variable. If the file is missing, exit 66.
3. **`$XDG_CONFIG_HOME/dbx/config.toml`:** used only when the variable is set, non-empty, and an absolute path. If the file is missing, fall through.
4. **`~/.config/dbx/config.toml`:** if missing, exit 66 with a message suggesting creating it.

Paths are built by hand; dbx never uses `os.UserConfigDir`. Every "not found" error lists each path that was checked.

Schema:

```toml
[imports]                     # optional; any file
paths = ["dev.toml", "conf.d/*.toml", "~/team/prod.toml"]   # relative to this file's directory; globs allowed

[log]                         # optional; main file only
level = "info"                # "debug" | "info" | "warn" | "error"; default "info"
file = "~/.local/state/dbx.log"   # optional; leading ~ expanded; relative path is an error; default $XDG_STATE_HOME/dbx.log, else ~/.local/state/dbx.log

[rex]                         # optional; main file only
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
storeDir = "~/.password-store"    # optional; leading ~ expanded; relative path is an error; else PASSWORD_STORE_DIR; else ~/.password-store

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

Imports. `[imports] paths` lists more config files to read, so the entries can be split across files, for example `dev.toml` and `prod.toml`:

*   A relative path is relative to the directory of the file that imports it; `~/` is the home directory; a path with `*`, `?` or `[` is a glob, whose matches are read in name order. Only the characters written in the import count: the directory it is relative to, and the home directory for `~/`, are taken literally (escaped in the pattern), so `prod.toml` imported from `/configs/[team]/config.toml` is `/configs/[team]/prod.toml`, not a pattern. A glob skips directories and the file it is written in, so `*.toml` beside `config.toml` doesn't import `config.toml`; a glob that reaches back to a file further up the import chain is still a cycle.
*   Imported files may import others. Files are read depth first, each once, however many times it is imported; a file that imports itself, directly or through others, is an error (`import cycle: a.toml -> b.toml -> a.toml`).
*   An imported file holds `[db.<alias>]`, `[secretStore.<name>]` and `[imports]` tables. `[log]` and `[rex]` are read only from the main file; in an imported file they are an error.
*   Aliases and store names are shared by all the files: an entry can refer to a store defined in another file. Defining the same alias or store name in two files is an error that names both files; there is no overriding.
*   A path that can't be read is an error. A glob that matches nothing is a warning, so an empty `conf.d/` is allowed.
*   Every command reads all the files, and validation covers them together: an error in any file rejects the whole config. Each problem names the file it is in.

Example config, used by the CUJs and worked examples in this document (the same as the RFC's):

```toml
[secretStore.myVault]
kind = "vault"
mountPath = "secret"
url = "http://localhost:1234"

[secretStore.myPass]
kind = "pass"

[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
tags = ["dev", "test"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { sslmode = "disable" }
database = "myPgDatabase"

[db.analytics]
family = "clickhouse"
hosts = ["ch.internal:9000"]
username = "readonly"                  # a plain value
password = "myPass://work/clickhouse/analytics"

[db.localdev]
family = "postgres"
hosts = ["localhost:5432"]
username = "postgres"                  # no password: PostgreSQL "trust" auth

[db.orders]
family = "mongodb"
url = "mongodb://db1:27017,db2:27017/orders?replicaSet=rs0&authSource=admin"   # or mongodb+srv://
username = "myVault://db/orders#username"
password = "myVault://db/orders#password"
```

A MongoDB entry takes `url` instead of `hosts` and `params`: a `mongodb://` or `mongodb+srv://` connection string with the hosts, an optional database and the options. dbx tells the two forms apart by the scheme. The URL may not hold a username or password, or an option whose value is a secret (`tlsCertificateKeyFilePassword`, `sslPEMKeyPassword`, `proxyPassword`, or `AWS_SESSION_TOKEN` in `authMechanismProperties`); each is a config error. `database` may name the database when the URL doesn't; naming it in both is an error. `username` and `password` are both set or both left out, because mongosh can't ask for a password when dbx starts it.

How a config is validated (all problems are collected; any error rejects the file):

1. **Parse** the TOML. A syntax error is reported as its line and column and a generic description, such as "invalid value". The library's own message isn't printed, because it can quote the offending text, which may be a pasted password.
2. **Check key spelling.** Every key in `md.Keys()` is compared, case-sensitively, with the keys defined for its table: the core's keys, plus the family's or store kind's `Keys()`. `params.*` subkeys aren't checked, because they use the client's own names. `BurntSushi/toml` matches struct fields case-insensitively, so this check is dbx's own. An unknown or wrongly cased key is an error that names the table, the key, and the nearest valid key (edit distance of 2 or less).
3. **Validate the top-level tables:** `log.level` and the `rex` values, for example `ratio` must be strictly between 0 and 1.
4. **Validate stores.** Each `[secretStore.*]` is decoded by its kind's `Decode`. An unknown `kind` is an error that lists the registered kinds. When Vault stores resolve to more than one address, `config check` warns, once, listing each Vault store and its address, that dbx sends the same token (`VAULT_TOKEN`, or the one `vault login` saved) to each, and that having a token valid on the right server is the user's responsibility. The warning is check-only (`Problem.CheckOnly`): other commands don't repeat it. Addresses are compared after parsing: scheme and host lowercased, a trailing `/` dropped, and the default port filled in. Hostnames aren't resolved.
5. **Validate entries.** For each `[db.*]`:
   *   **Family:** must be registered.
   *   **Family fields:** the backend decodes them.
   *   **References:** `username` and `password` are classified. A value containing `://` is a reference, which must name a defined store, and that store's `ParseRef` must accept the text after `://`. A plain `password` is an error.
   *   **Errors about `username` or `password`** never include any part of the value.
6. **Report warnings**, which don't reject the file. For example, a ClickHouse entry with more than one host, or a ClickHouse port of 8123 or 8443, which are HTTP ports.

Reference grammar (P11, reference parse rules):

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
       yes ─► rex run … -- <self> connect --here --pause-on-error --config <path> [--verbose] <alias> [-- args]
              ok   ─► info "dbx: opened <alias> in a new Rex block" ─► exit 0
              fail ─► warn "dbx: couldn't open a Rex block (<reason>); connecting here" ─► continue
  4. --dry-run? ─► print plan (references, not secrets) ─► exit 0
  5. log info "dbx: connecting to <alias> (<family>, <first host>)..."
  6. Find the binary: exec.LookPath over the backend's candidates; exec.ErrDot counts as not found ─► exit 72
  7. Resolve secrets: group references by store, one Resolve call per store
       ErrAuth ─► exit 77   ErrNotFound ─► exit 65   ErrUnavailable ─► exit 69
  8. Build the environment:
       os.Environ() − names with backend.OwnedPrefixes() − VAULT_*  + Command.Env
       (no duplicate names: checked in tests)
  9. Flush and close the log file
 10. syscall.Exec(path, [argv0, leadingArgs…, args…], env) ─► on failure, reopen the log file, print the error, exit 71
```

The picker (`dbx` with no arguments) runs before step 2. It returns an alias and restores the terminal, and the flow continues from step 2. Because the picker has exited and restored the terminal before step 7, `pass`'s pinentry prompt gets a normal terminal.

### Per-family table

| | PostgreSQL | ClickHouse | MongoDB |
| :--- | :--- | :--- | :--- |
| **Binary candidates** | `psql` | `clickhouse-client`; then `clickhouse` with leading argument `client` (multi-call binary, `argv[0]` = `clickhouse`) | `mongosh` |
| **`argv[0]`** | the name found on PATH | the name found on PATH | the name found on PATH |
| **Password** | `PGPASSWORD` in the environment | `CLICKHOUSE_PASSWORD` in the environment | `DBX_MONGO_PASSWORD` in the environment, read by dbx's startup script: mongosh reads no password variable of its own |
| **Username** | `PGUSER` in the environment (P13) | `CLICKHOUSE_USER` in the environment (P13; support to verify) | `DBX_MONGO_USER` in the environment, read by the same script |
| **Owned variables (removed before exec)** | every variable whose name starts with `PG` | every variable whose name starts with `CLICKHOUSE_` | every variable whose name starts with `DBX_MONGO_`; mongosh's own `MONGODB_*` variables (proxy settings) are kept |
| **Hosts** | all, as matching `host='h1,h2'` and `port='p1,p2'` lists in one connection string | the first host only, as `--host`, plus `--port` when the config gives one; warning if more than one host | all, from `url`: `mongodb://h1:p1,h2:p2`, or one DNS name (not an IP address) and no port for `mongodb+srv://`; `hosts` isn't accepted |
| **Default port** | 5432, written into the connection string | none passed: the client picks 9000, or 9440 with `secure` | none written: mongosh uses 27017 |
| **IPv6** | `[::1]:5432` in config becomes `host='::1'` | `[::1]:9000` in config becomes `--host ::1` | `[::1]:27017` in `url`, kept as written; an IPv6 address without brackets is a config error |
| **Database** | `dbname='<database>'` in the connection string; omitted means the client default (the username) | `--database <database>`; omitted means the client default (`default`) | the URL's path, or `database` when the URL names none; omitted means the client default (`test`) |
| **`params`** | added to the connection string as `key='value'`; values are strings or integers | `--key=value` for strings and integers; `true` becomes `--key`; `false` is dropped | not accepted: options go in the URL after `?` |
| **`params` names (both families, config error)** | not empty, and no whitespace, `=` or NUL: a key such as `"host=evil sslmode"` would otherwise add a field to the connection string, and the problem names the key | same rule | no `params` |
| **Quoting** | every connection-string field, including `host`, `port`, and `dbname`, is written as `key='value'`, with `\` and `'` escaped, so a value can't add another field | not needed: each value is its own argv element | not needed: the URL is one environment value, and the password goes to `connect()` as its own argument, never into the URL |
| **Reserved `params` keys (config error)** | `password`, `passfile`, `user`, `host`, `hostaddr`, `port`, `dbname`, `service` | `password`, `user`, `host`, `port`, `database`, `config-file`, `config`, `ask-password`, `connection` (`-` and `_` treated as the same) | no `params`; instead, a username, password or secret-holding option in `url` is a config error |
| **Client config check** | none | before exec, dbx finds the config file `clickhouse-client` will load: `--config-file`/`-C` from the passthrough arguments, else the first of `./clickhouse-client`, `$XDG_CONFIG_HOME/clickhouse/config` (default `~/.config/clickhouse/config`), `~/.clickhouse-client/config` and `/etc/clickhouse-client/config`, each as `.xml`, `.yaml` or `.yml`; then the `.xml`, `.conf`, `.yaml` and `.yml` files merged from `<name>.d/` and `conf.d/` beside it (not dotfiles). For each file that sets a top-level `user` (when dbx passes a username), `password` or `ssh_key_file` (when dbx passes a password), or one of those in the `connections_credentials` entry named after the host or the `--connection` name, it warns: "<file> sets <key>; clickhouse-client uses it instead of the <username or password> dbx provides". dbx still runs the client. A file that doesn't parse is skipped. dbx can't override the file: the only other way to pass the password is argv. Implemented as the optional `backend.Preflighter` interface, which `Launch` calls with the client's environment and working directory. | none. mongosh skips `~/.mongoshrc.js` when given `--eval`, so the script loads it after connecting; an error in it is printed and the shell still starts |
| **How the arguments are built** | `psql -d '<connection string>' <passthrough…>` | `clickhouse-client --host H [--port P] [--database D] <params…> <passthrough…>` | `mongosh --nodb --norc --shell --eval '<startup script>' <passthrough…>`, with `DBX_MONGO_URL=<url>` in the environment |

Removing every `PG*` or `CLICKHOUSE_*` variable means connection settings come only from the config. A setting the user used to export, such as `PGSSLROOTCERT`, goes in `params` instead (`sslrootcert`). `PSQLRC`, `PSQL_HISTORY`, and `PAGER` don't start with `PG`, so they're kept.

When `password` is omitted, dbx sets no password variable. For PostgreSQL, `~/.pgpass` can then still supply one, because `PGPASSFILE` is removed, not set. The README documents this.

Worked example, PostgreSQL (`mydb1` in the example config):

```text
argv: psql -d "host='localhost,localhost' port='5432,5433' dbname='myPgDatabase' sslmode='disable'"
env:  <inherited, minus PG* and VAULT_*> + PGUSER=<from Vault> + PGPASSWORD=<from Vault>
```

The outer double quotes only show where the single `-d` argument begins and ends. dbx passes argv directly, without a shell.

Worked example, ClickHouse (`analytics`):

```text
argv: clickhouse-client --host ch.internal --port 9000
env:  <inherited, minus CLICKHOUSE_* and VAULT_*> + CLICKHOUSE_USER=readonly + CLICKHOUSE_PASSWORD=<from pass>
```

Worked example, MongoDB (`orders`):

```text
argv: mongosh --nodb --norc --shell --eval '<startup script>'
env:  <inherited, minus DBX_MONGO_* and VAULT_*> + DBX_MONGO_URL=mongodb://db1:27017,db2:27017/orders?replicaSet=rs0&authSource=admin
      + DBX_MONGO_USER=<from Vault> + DBX_MONGO_PASSWORD=<from Vault>
```

mongosh reads no password, username or connection string from its environment, and each of its ways to take a password (`--password`, a password in the connection string) puts it in argv. So dbx starts mongosh with no connection (`--nodb`) and a fixed startup script (`--eval`), and keeps the interactive prompt (`--shell`). The script is the same for every entry and holds no values. It runs `db = connect(DBX_MONGO_URL, DBX_MONGO_USER, DBX_MONGO_PASSWORD)`, or `connect(DBX_MONGO_URL)` without credentials, so the password is an argument of its own and never part of a URL. It then deletes the three variables from `process.env`, so programs started from the shell don't inherit them, and loads `~/.mongoshrc.js` if it exists. As with `PGPASSWORD`, the password stays in the process's initial environment, which only the same user and root can read. mongosh also sets its process title to `mongosh`, so `ps` shows no arguments at all. A failed login ends mongosh with exit code 1. Checked with mongosh 2.14 against MongoDB 8.

### Secret stores

**Vault (`store/vault`)**

*   **Address:** the store's `url`, else `VAULT_ADDR` read at load time, else a config error. dbx calls `SetAddress` itself, so `VAULT_AGENT_ADDR` and the SDK's built-in default of `https://127.0.0.1:8200` are never used.
*   **Client:** `api.DefaultConfig()`, then `SetAddress`, a 10-second timeout, and `MaxRetries = 0`. The SDK still honours `VAULT_NAMESPACE` and the TLS variables (`VAULT_CACERT`, `VAULT_CAPATH`, `VAULT_CLIENT_CERT`, `VAULT_CLIENT_KEY`, `VAULT_SKIP_VERIFY`, `VAULT_TLS_SERVER_NAME`). The README lists these. They apply to every Vault store.
*   **Token (P5, token lookup without loops):**
    1. `VAULT_TOKEN`, trimmed, if set. Otherwise `cliconfig.DefaultTokenHelper()` from `github.com/hashicorp/vault/api/cliconfig`, which uses the `token_helper` configured in `VAULT_CONFIG_PATH` or `~/.vault`, or else `~/.vault-token`.
    2. The first source that yields a token wins. A rejected token does not fall back to the next source.
    3. If the token came from the helper or the file, `VAULT_ADDR` is set, and it differs from the store's `url`, dbx refuses (exit 77). That token belongs to another server (P2). If `VAULT_ADDR` is set but isn't an `http://` or `https://` URL with a host, dbx can't tell which server the token is for, and refuses too.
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
    1. Check that `<dir>/<path>.gpg` exists and is a regular file. Otherwise `ErrNotFound`. Without this check, `pass show` on a directory prints the directory tree and exits 0.
    2. Run `pass show -- <path>` with `PASSWORD_STORE_DIR=<dir>`. stdin and stderr are inherited, for pinentry. Only stdout is captured.
    3. The value is everything up to the first `\n`, with one trailing `\r` removed. An empty value is `ErrNotFound`.
*   **Failures:**
    *   `pass` exiting non-zero is `ErrAuth` (exit 77). The usual causes are a GPG decryption failure or a cancelled pinentry, but any `pass` error lands here. `pass`'s own stderr is shown, so the real cause is visible.
    *   `pass` not found on PATH is `ErrUnavailable`.

### Rex integration

*   **When dbx calls Rex:** only when all of these hold: `REX_SERVER` is set and non-empty, `rex.openInNewBlock` is true, and the command isn't run with `--here` or `--dry-run`. When `REX_SERVER` is unset, dbx never runs `rex` and never warns.
*   **The command:**

    ```text
    rex run --timeout 2s --interactive --cwd <current directory> \
            [--split right|below -b $REX_BLOCK --ratio <ratio×100>] \
            --focus=<focus> [--label <alias>] \
            -- <os.Executable()> connect --here --pause-on-error --config <resolved config path> [--verbose] <alias> [-- <client args>]
    ```

    *   `placement = "window"` leaves out `--split`, `-b`, and `--ratio`; `rex run` then opens a new window.
    *   `-b` is passed only when `REX_BLOCK` is set.
    *   No `--env` is passed: Rex saves those values, and its documentation says they're not for secrets.
    *   `--pause-on-error` is a hidden flag. Only the outer dbx passes it.
*   **Success and fallback:**
    *   If `rex run` exits 0, the outer dbx prints `dbx: opened <alias> in a new Rex block` at `info` and exits 0.
    *   Any other result means a fallback: `rex` not found, a non-zero exit, or the timeout passing. dbx prints one warning with the reason, logs the details at `debug`, and continues in place from step 4.
    *   After a timeout, the warning adds "a Rex block may still open", because a block-creation request that timed out may still have succeeded (see Risks).
*   **When the inner dbx fails:** Rex closes a block when its command exits, so a failure before exec would vanish. With `--pause-on-error`, the inner dbx prints the error (which also goes to the log file) and waits for Enter before exiting (CUJ 7). Once the client is running, its exit closes the block as usual.
*   **The new block's environment:** `rex run` starts the command through the user's login shell. `--interactive` also reads the shell's interactive startup files, such as `~/.zshrc`, so variables and PATH entries set there are available, including those from `mise activate`. `--cwd` keeps the current directory, so directory-scoped environments such as mise's apply. `--config` and `--verbose` are still passed explicitly. A variable exported by hand in the current shell session only, including a one-off `VAULT_TOKEN`, doesn't reach the new block. The inner dbx then uses the token helper or `~/.vault-token`. The README documents this.
*   **No restart command:** the inner dbx doesn't report one (OSC 7577 deferred).

### Picker

*   **Where it runs:** only when stdin and stdout are both terminals. Otherwise bare `dbx` prints usage and exits 64.
*   **Rendering:** on `/dev/tty`, through bubbletea's input and output options. The picker uses the whole terminal. From top to bottom: a banner, "DBX" in 6-line block letters with a box-drawing shadow (the figlet "ANSI Shadow" style), with dbx's version beside its last line, set in from the screen's edge by a blank line above and two columns on the left; the layout reads the banner's height from the text, so it can change without layout edits (left out on screens shorter than 20 lines, so they keep room for rows; the version then moves to the box's top border, as ` dbx <version> `), a search box, a bordered box holding the table with the columns NAME, FAMILY, DATABASE and TAGS under a header and a rule, and the keyboard shortcuts on the last line. The box grows to fill every line between the search box and the shortcuts, padded with empty rows, and its bottom border shows the selected row's position, such as `2/3`. The table fills the terminal width and is laid out again on every resize: when the screen is wider than the table, the spare width is shared equally across the four columns, so they spread over the whole screen; when it is narrower, narrow columns keep their width and wide ones share the rest and are cut with "…". The selected row is highlighted from border to border, tags included. When there are more rows than fit, the list scrolls to keep the selected row visible.
*   **Colours:** a 24-bit palette in `internal/picker/theme.go` (pink, violet, cyan, green, yellow, orange, and a muted blue for hints and punctuation); bubbletea converts it to the nearest colours on terminals with fewer. Only text is coloured, so the terminal's background shows through; the one exception is the selected row, highlighted in violet. The banner runs from pink to cyan, one colour per line. In the table, names are bold in the terminal's own text colour, families cyan, databases orange and tags green; headers are pink, borders violet. In the config popup, table headers are pink, keys cyan, strings yellow, secret-store references green, and numbers and booleans violet.
*   **Tags:** free-form strings for the user's own labels, shown in the table and matched by the search. They never affect the connection.
*   **Keys:** `j` down, `k` up, `/` search, Enter chooses, `q` quits (exit 130). Ctrl-C also quits, though it isn't listed.
*   **Pages:** two lists, each in the same box. The databases page (above) is shown first; the secret stores page lists each `[secretStore.<name>]` with the columns NAME and KIND (`vault`, `pass`), sorted by name. Tab (or Shift-Tab) switches between the two pages; the box's top border names both pages, ` Databases ─ Secret Stores `, with the shown one highlighted. Each page keeps its own filter and selection while the other is shown. On the stores page the search matches the name and kind, `y` and Enter both open the store's config (a store isn't something to connect to), and an empty list reads "no secret stores configured". Tab does nothing while the search box has focus or the config popup is open. The shortcut line shows where Tab goes (`tab stores` or `tab databases`). Before anything is typed, the search box reads "Press / to search …" (the searched fields of the shown page), without a "Search:" label; while typing, and with a filter applied, it shows "Search: " and the query. Under the search box, on both pages, a line reads "Use tab to toggle between secret stores and databases"; the `/` and `tab` in these lines are in the shortcut key colour. The page hint is blank while the search box has focus, and keeps its line so the layout doesn't move.
*   **Config view:** `y` on a row opens a read-only popup over the centre of the screen, 50% of the screen wide and 75% high (at least 40×10, never larger than the screen), laid out again on resize, with that entry's `[db.<alias>]` table (or, on the stores page, the store's `[secretStore.<name>]` table, from `config.Tables.Store`) and TOML syntax highlighting (table headers, keys, strings, references, numbers and booleans, punctuation and comments each styled). The table comes from `config.Tables.Entry`: each config file is decoded once (`config.ParseTables`) for all its entries and stores, so the picker's start-up cost grows with the number of files, not entries squared; each table is written out again, with the usual keys first and nested tables inline, so comments aren't kept. Passwords are redacted as in `config show`, though a valid config only holds references. Lines too long for the popup wrap, with continuation rows indented, so no text is hidden. When the table is taller than the popup it scrolls vertically: `j`/`k` or the arrows move a row, PgDn/Space/Ctrl-D and PgUp/Ctrl-U a page, `g`/Home and `G`/End jump to the top and end; a scrollbar on the right and a "first–last of total" count in the title show the position. Esc, `q` or `y` close the popup; Ctrl-C quits. Nothing in the popup changes the config.
*   **Search:** `/` focuses the search box on the main screen (not a popup). The table filters live as the user types. It matches the name, family, database, tags, hosts and the names of the secret stores the entry's credentials come from, ignoring case in both the query and the fields; every word must match. While the box has focus, keys are typed into it, Ctrl-W (or Alt-Backspace) deletes a word, the arrow keys move, Enter keeps the filter and returns to the table, and Esc clears the search. In the table, Esc clears an applied filter.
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
        *   **Stability:** `schemaVersion` 0 and `"unstable": true` mean callers must not rely on the shape. The help text and README say the same. Finalizing the schema (P8) moves it to `schemaVersion` 1.
*   **`info <alias>`:** family, hosts, database, tags, params, the `username` and `password` references with each store's name and kind, the store's address or directory, and the path of the config file the entry is defined in (an imported file, when it comes from one). No secret store is contacted.
*   **`--dry-run`:** the candidate binaries (dry-run doesn't search PATH), `argv`, and each environment variable dbx would set. Secret variables appear as their reference, for example `PGPASSWORD=<myVault://db/mydb1#password>`. Variables that would be removed are listed by name.
*   **`config show`:**
    *   **Imports:** the main file first, then each imported file in the order read, each under a `# <path>` line and redacted the same way. An import that can't be followed is reported after the files, as `dbx: <path>: imports.paths: <problem>`; the files aren't otherwise validated.
    *   **File parses as TOML:** the path, then the contents. Every key named `password`, at any depth and in any form (dotted keys, quoted keys, inline tables, `params.password`), is shown as `[redacted]` unless its value has the shape of a reference, `<store>://...`. This check is only on shape; `config check` validates references fully. The contents are re-encoded from the parsed file, so comments and key order aren't kept.
    *   **File doesn't parse:** the path and the syntax error's line and column only, without the contents, because a file that doesn't parse can't be redacted reliably.
*   **`config generate`:** prints a sample config to stdout and reads no config file. The sample, `internal/config/sample.toml`, is embedded in the binary (`config.Sample()`). Its only settings that are on are one PostgreSQL entry, `[db.local]` on `localhost:5432` with `database` and `username` set to `postgres`, so it loads as it is. Every other table and key is commented out (`# key = value`), with an example value and, on the line above, a comment saying what it does and its default. Tests check that it loads; that with every commented-out line turned on it still loads, so each option is spelled right and valid; that it shows every key dbx reads, including each store kind's and each family's own keys, so a new key can't be left out; and that every setting has a comment above it.
*   **`config check`:** every error and warning across the main file and its imports, one per line, in the form `dbx: <path>: db.mydb1.password: <problem>`, where `<path>` is the file the problem is in.
    *   No errors: exit 0, with or without warnings.
    *   Any error: exit 78.

### Logging

*   **Library:** logrus, writing to stderr with the prefix `dbx:`, at the level from `[log] level`. `--verbose` sets `debug`.
*   **Log file:** everything dbx itself prints is copied to the log file: the logrus lines on stderr, and command output on stdout (`list`, `info`, `--dry-run`, `config show`, `config check`, `config generate`). Commands use the config's `[log]` settings once it loads without errors; `config show` and `config check`, which also run on configs with errors, use the default log file for those. What isn't copied: the picker, which draws on `/dev/tty`, and the client's own output after exec, when dbx is no longer running.
    *   **Location:** `[log] file`, else `$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`. dbx creates a missing parent directory with mode 0700 and the file with mode 0600, and appends.
    *   **Line format:** `<RFC 3339 time> <stdout|stderr> <text>`, with ANSI styling removed.
    *   **Level:** the same as stderr, because the file holds what was printed. At `level = "warn"`, a successful connect prints nothing, so it leaves nothing in the file.
    *   **No secrets:** dbx never prints a secret (secrets are `secret.Value`, whose formatting methods return `[redacted]`, and `config show` redacts passwords), so the file holds none either.
    *   **When the file can't be opened or written:** dbx prints one warning and continues. A broken log file never blocks a connection.
    *   **Before the config loads:** output is copied to the default location, because the configured one isn't known yet. After loading, a configured `[log] file` takes over.
    *   **Around exec:** the file is flushed and closed just before `syscall.Exec`. If exec fails, dbx reopens it and prints the error.
    *   **Growth:** the file isn't rotated. It grows by a few lines per command at `info`, more at `debug` (see Risks).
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
| 1 | Internal error (a failure with no specific code; a bug) |
| 64 | Bad command line (unknown flag or command, missing alias; bare `dbx` without a terminal) |
| 65 | Secret path, `pass` entry, or Vault field not found in the store |
| 66 | Config file not found |
| 67 | Unknown alias |
| 69 | Secret store unreachable |
| 71 | `exec` of the client failed |
| 72 | Client binary not found |
| 77 | Secret store authentication failed (no token, token rejected, decryption failed, KV detection denied) |
| 78 | Config invalid (`config check` with errors, or any command loading an invalid config) |
| 130 | Picker cancelled |

Exit 130 follows the shell convention for Ctrl-C. A script can't tell a cancelled picker from a client that was itself stopped with Ctrl-C. This is accepted: the picker only runs in a terminal, where a person is watching.

--------------------------------------------------------------------------------

## Risks & Mitigations

| Risk | Type | Impact | Mitigation | Revisit when |
| :--- | :--- | :--- | :--- | :--- |
| Rex's restore state saves a client's starting environment, including `PGPASSWORD`, to disk | Security | Password on disk, readable by the user | Rex mode is off by default. The README warns about it. The restore-state test is required work. | The restore-state test has run |
| `psql`'s child processes (`\!` shell, pager, `\o \|cmd`) inherit `PGPASSWORD` | Security | Password visible to programs the user starts from `psql` | Documented in the README. The `PSQLRC` technique is a Future Improvement. | `\c` and reconnect behaviour is verified |
| Same-user processes and root can read the client's environment | Security | Password readable by them | Accepted in the RFC's [threat model](dbx.md#threat-model): such processes could read `pass` or the Vault token anyway. | Never, unless the threat model changes |
| A password file overrides the environment (`~/.pgpass`, ClickHouse `config.xml`) | Correctness | Connects with other credentials | `PGPASSFILE` is removed, not set, and the README explains `.pgpass`. dbx warns before exec when the ClickHouse client's config sets a user, password or SSH key that takes precedence (verified against the upstream client source). | The ClickHouse open questions are answered |
| `clickhouse-client` ignores `CLICKHOUSE_USER` or `CLICKHOUSE_PASSWORD` | Correctness | ClickHouse connections fail or prompt | Release gate for the ClickHouse backend, with the fallbacks in Open Questions. | Verified against current `clickhouse-client` |
| A Rex block-creation request times out but still creates a block | UX | A second session opens: one in the current terminal and one in the late Rex block. No secret is exposed. | Rex mode is off by default. The fallback warning says a block may still open. | The open question on Rex timeouts is answered |
| The inner dbx fails in a new Rex block | UX | The error is unseen if the block closes | `--pause-on-error` waits for Enter (CUJ 7). The error also goes to the log file. | Never |
| The log file can't be written, or grows without bound | Operations | Missing log lines; disk use | A warning, not a failure. A few lines per command at `info`, more at `debug`. | The file passes 10 MB |
| logrus is in maintenance mode | Maintenance | No new features; fixes may be slow | Logging stays behind `internal/logging`, so swapping to `log/slog` touches one package. | A logrus bug or security fix goes unfixed |
| Scale limits: one Vault token for every Vault server, only the first ClickHouse host, no cap on the number of entries | Scalability | Users with several Vault servers switch tokens themselves (`config check` warns); ClickHouse failover isn't served | Non-Goals and Future Improvements. A config of a few hundred entries needs nothing special. | A real user needs more than one Vault server |

--------------------------------------------------------------------------------

## Alternatives Considered

Alternatives rejected during the brainstorm and RFC come from the RFC's "Alternatives Weighed". Those rejected while drafting this design come from the author's choices in the Technical Plan. "Rejected in review" marks an option raised and dismissed during the RFC's reviews ([Review history](dbx.md#review-history)). "Deferred by author" marks an option postponed, not dropped.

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
*   **Reason for Rejection:** Rejected in review: as the main tool they lack aliases and connection settings, which are the point of dbx. dbx borrows `op run`'s idea of reference strings.

### Process model and password delivery

#### Start the client as a child process and wait

*   **Pros:** dbx stays alive, so it could delete temporary files, record the session's end in the log file, and later revoke expiring credentials.
*   **Cons:** dbx has to forward signals, hand over the terminal, and pass through the exit code. It also leaves a second process for every session.
*   **Reason for Rejection:** Rejected by author: with the password passed only in the environment, there is nothing to clean up. dbx replaces itself with the client (`syscall.Exec`). The cost, accepted by the author, is that the log file records only that the connection was started.

#### A deleted temporary file read through an inherited file descriptor (`/dev/fd/3`)

*   **Pros:** works for clients without a password environment variable, such as `mysql`, and leaves nothing on disk.
*   **Cons:** relies on close-on-exec handling. On macOS, `/dev/fd/N` shares the read position, so a re-read can find the file empty. It also adds code for a case the first version doesn't need.
*   **Reason for Rejection:** Deferred by author: not needed in the first version, and the macOS read-position issue needs care. This follows from the author's decision to pass the password only in the environment, since both supported clients read a password variable. It's the documented route if MySQL returns.

#### The password inside a ClickHouse connection string (`clickhouse://user:pass@h1:p1,h2:p2/db`)

*   **Pros:** one argument covers several hosts, the database, and options.
*   **Cons:** puts the password in the client's command line, which `ps` and Rex's restart records can read.
*   **Reason for Rejection:** Rejected by author: it breaks the [threat model](dbx.md#threat-model), which keeps the password out of command lines.

#### Passing the MongoDB password on mongosh's command line (`--password`, or `mongodb://user:pass@host`)

*   **Pros:** mongosh's documented way to log in; no startup script.
*   **Cons:** puts the password in the client's command line, which `ps` and Rex's restart records can read.
*   **Reason for Rejection:** Rejected by author: it breaks the threat model, which keeps the password out of command lines. The `--eval` startup script reads it from the environment instead.

#### Clearing `PGPASSWORD` inside `psql` with a dbx-owned `PSQLRC` file

*   **Pros:** removes the password from `psql`'s environment after login, so a `\!` shell or the pager doesn't inherit it.
*   **Cons:** takes over `PSQLRC`, is skipped by `psql -X`, and depends on unverified behaviour: whether `psql` reuses the password from memory on `\c` and on reconnect.
*   **Reason for Rejection:** Deferred by author: the gain is limited to `psql`'s child processes, and it depends on unverified reconnect behaviour. Listed under Future Improvements.

### Config and credentials

#### Flat credential fields on the database entry (`secretPath`, `usernameProperty`, `usernamePath`, and so on)

*   **Pros:** no reference syntax to learn.
*   **Cons:** the core would have to know every store's field names, and a field meant for one store kind would be silently accepted on another.
*   **Reason for Rejection:** Rejected by author in favour of reference strings: the flat fields conflict with compiled-in, pluggable stores.

#### A nested `[db.<alias>.credentials]` table decoded by the store package

*   **Pros:** strict per-store decoding with no string syntax.
*   **Cons:** longer, and a plain-text username needs an extra field.
*   **Reason for Rejection:** Rejected by author in favour of reference strings: one line per credential is shorter, and a reference handles a plain or stored username in the same field.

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

*   **Pros:** a mistake costs only the broken entry. The other entries and the picker keep working.
*   **Cons:** more code, warnings repeated on every command, and blurry rules for top-level errors.
*   **Reason for Rejection:** Rejected by author: any error rejects the whole file. `dbx config check` lists every error at once.

### Secret stores

#### Running the `vault` CLI instead of the Go SDK

*   **Pros:** token helpers, namespaces, TLS, and KV version detection are handled by the CLI.
*   **Cons:** requires the `vault` binary, adds a process for every lookup, and means parsing stderr to classify errors.
*   **Reason for Rejection:** Rejected by author: a required binary and stderr parsing cost more than using the SDK, which also covers token helpers, through `api/cliconfig`.

#### dbx logging in to Vault itself

*   **Pros:** one command from a cold start.
*   **Cons:** brings back typing credentials into dbx, and needs code for each auth method.
*   **Reason for Rejection:** Rejected by author: users run `vault login`, and dbx reuses the token.

#### Per-store token sources (`tokenFile` or `tokenEnv` for each Vault store)

*   **Pros:** supports several Vault servers.
*   **Cons:** more config, and more ways to send a token to the wrong server.
*   **Reason for Rejection:** Rejected by author: the target user has one Vault server. All Vault stores share one address and one token. Revised by author: stores may now use different servers, with one token for all of them and a `config check` warning, since logging in to the right server is the user's responsibility; a token per store remains rejected.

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

*   **Pros:** everything registered is visible in one file, and there's no global state in tests.
*   **Cons:** adding a family edits a shared file.
*   **Reason for Rejection:** Rejected by author in favour of self-registration in `init()`. The risk of a forgotten import is covered by `backend/all` and a registry test.

#### A small backend interface over one shared entry struct

*   **Pros:** the least code, and one decoding pass.
*   **Cons:** a family that needs its own fields forces a change to core code.
*   **Reason for Rejection:** Rejected by author: the families already differ (ClickHouse booleans, different reserved keys), so the shared struct would need core changes for each new family.

#### Runtime plugins (`dbx-<name>` binaries, `hashicorp/go-plugin`, Go's `plugin` package)

*   **Pros:** backends can be added without rebuilding dbx.
*   **Cons:** need a versioned protocol, and would send the password outside dbx's process. Go's `plugin` package also needs identical build versions.
*   **Reason for Rejection:** Rejected by author: a versioned protocol, and a password crossing a process boundary, aren't worth avoiding a rebuild for a single-user tool.

#### Exit codes limited to 0, 1, 2, and 130

*   **Pros:** nothing to keep stable.
*   **Cons:** callers have to parse message text to learn why dbx failed.
*   **Reason for Rejection:** Rejected by author in favour of the sysexits range: a few stable numbers are cheaper than making callers parse messages.

#### `cmd/cli/main.go` as the entry point

*   **Pros:** matches the original `mise.toml`.
*   **Cons:** every build needs `-o dbx`, and `go install` produces a binary called `cli`.
*   **Reason for Rejection:** Rejected by author in favour of `cmd/dbx`: the binary name then matches the tool with no extra build flags.

#### kong, or the standard library's `flag`, instead of cobra

*   **Pros:** kong needs less code. `flag` adds no dependency.
*   **Cons:** kong needs an add-on for completion. With `flag`, help, `--` handling, completion, and flags after positional arguments all have to be written by hand.
*   **Reason for Rejection:** Rejected by author in favour of cobra: built-in completion and subcommands outweigh one more dependency.

#### pelletier/go-toml v2 instead of BurntSushi/toml

*   **Pros:** actively developed, with a strict mode that rejects unknown fields.
*   **Cons:** no stable equivalent of `toml.Primitive`, so each backend couldn't decode its own fields in a second pass. Its field matching isn't case-sensitive either, so dbx would still need its own spelling check.
*   **Reason for Rejection:** Rejected by author: two-stage decoding is what lets backends and stores own their fields.

#### `log/slog` instead of logrus

*   **Pros:** in the standard library, so no dependency, and actively maintained.
*   **Cons:** none that block dbx.
*   **Reason for Rejection:** Rejected by author: preference for logrus. Its maintenance-mode status is listed in Risks, and logging is confined to `internal/logging`.

### Rex

#### Handing a resolved launch plan, with the password, to Rex

*   **Pros:** Rex could start the client directly, without a second dbx process.
*   **Cons:** Rex saves the environments it's given and documents them as "not for secrets". The password would end up in Rex's process and saved state.
*   **Reason for Rejection:** Rejected in review, and confirmed by the author's decision that nothing secret crosses into Rex. Only the command `dbx connect --here <alias>` crosses into Rex.

#### Rex's `session.new_split` API instead of the `rex run` CLI

*   **Pros:** structured results, including the new block's id.
*   **Cons:** dbx would speak Rex's API protocol directly and track its revisions. `rex run` is the documented route for starting a command in a new block.
*   **Reason for Rejection:** Rejected by author: the CLI keeps dbx independent of API revisions.

#### An environment variable instead of the `--here` flag as the loop marker

*   **Pros:** no visible flag on the command line.
*   **Cons:** it would be inherited by anything `psql` starts, and passing it with `rex run --env` saves it with the terminal. A flag is explicit and dies with the process.
*   **Reason for Rejection:** Rejected by author: a flag is visible and doesn't leak to child processes.

#### Reporting `dbx connect <alias>` as the block's restart command (OSC 7577) now

*   **Pros:** database blocks could come back after a Rex restart with fresh credentials. Rex asks first unless the user trusts `dbx`.
*   **Cons:** how it interacts with Rex's own detection after exec is untested.
*   **Reason for Rejection:** Deferred by author until the Rex restore-state test has run.

#### Opening a Rex block by default (`openInNewBlock = true`)

*   **Pros:** Rex users get the new-block behaviour with no setup.
*   **Cons:** surprises Rex users who expect the client in their current block.
*   **Reason for Rejection:** Rejected by author: off by default.

#### Warning on every fallback, including outside Rex

*   **Pros:** the user always knows when Rex wasn't used.
*   **Cons:** with one config shared by Rex and other terminals, every connect from Ghostty or iTerm would warn.
*   **Reason for Rejection:** Rejected by author: no `REX_SERVER` means a silent in-place connect. A warning appears only when talking to Rex fails.

--------------------------------------------------------------------------------

## Non-Functional Requirements

*   **Security:** the RFC's [threat model](dbx.md#threat-model) applies. In short: the password never appears in the config file, command lines, shell history, dbx output, or error messages. Other non-root users can't read it. Processes running as the same user, and root, are trusted, because they could read `pass` or the Vault token directly anyway.
    *   The password is only in the client's starting environment.
    *   Every `PG*`/`CLICKHOUSE_*` and `VAULT_*` variable is removed before exec.
    *   Secrets are held in `secret.Value`, whose formatting and JSON methods return `[redacted]`. Only `internal/launch` calls `Reveal()`.
    *   Nothing secret crosses into Rex.
    *   Known exceptions, with mitigations, are in Risks & Mitigations.
*   **Latency:** `list`, `info`, `config show`, and `config check` make no network calls.
    *   `connect` makes at most one Vault mount lookup (skipped when `kvVersion` is set) and one read per distinct secret path.
    *   A 403 adds one `lookup-self` call.
    *   The Vault client times out after 10 seconds, with no retries. `rex run` times out after 2 seconds.
*   **Rollout:** a new tool, so there's nothing to migrate. Rex integration is off by default.

## Additional Resources

*   [RFC: dbx](dbx.md), including Amendment 1.
*   [Vault Go SDK](https://pkg.go.dev/github.com/hashicorp/vault/api): `github.com/hashicorp/vault/api`, plus `api/cliconfig` and `api/tokenhelper` (checked in releases `api/v1.13.0` to `api/v1.23.0`, MPL 2.0).
*   Rex 1.0.1 CLI and API, revision 31: `rex run --help`, `rex api describe session.new_split`, `rex api call block_creator.list`.

## Future Improvements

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

Module: `github.com/lsxliron/dbx`. Go version: the `go` directive matches `mise.toml` (1.27.5). Dependencies, pinned in `go.mod`:

*   `github.com/spf13/cobra`
*   `github.com/BurntSushi/toml`
*   `github.com/hashicorp/vault/api` v1.23.0. Its packages `api/cliconfig` and `api/tokenhelper` are part of the same module (checked with `go list`), so they're not separate dependencies.
*   `github.com/sirupsen/logrus`
*   `charm.land/bubbletea/v2` v2.4.1
*   `charm.land/lipgloss/v2` v2.1.1
*   `golang.org/x/term`, for terminal detection.

No other third-party dependencies.

Tests use only the standard library (`testing`, `net/http/httptest`), with no assertion library. They're table-driven where cases share a shape.

**Seams.** Anything that reaches outside the process is passed in as a struct field or a function parameter, never through a package-level variable. The only package-level state is the backend and store registries (decisions table: Backend registration). The seams are:

*   the environment (`func(string) (string, bool)`) and `os.Environ`;
*   the home directory;
*   file existence;
*   `exec.LookPath`, `syscall.Exec`, `os.Executable`, `os.Getwd`;
*   stdin, stdout, stderr, and the tty;
*   the `rex` and `pass` binaries, and the function that runs `rex`.

Where this plan repeats a rule from the Technical Plan, the Technical Plan is authoritative.

### Phases

Each phase ends with `go build ./... && go test ./...` passing.

1. Module and leaf packages: files 1, 3–8, 9a (`go.mod`, `exitcode`, `secret`, `ref`, `problem`).
2. Backends: files 9–15.
3. Stores: files 16–23.
4. Config: files 24–30.
5. Logging and launch: files 31–34, 41–42.
6. Rex, picker, and UI: files 35–40.
7. CLI, entry point, integration test, docs, and tooling: files 2, 43–53.

### Target Files to Create/Modify

#### 1. `go.mod`, `go.sum` (Create)

*   **Type / Scope:** Go module definition.
*   **Proposed Changes:** `module github.com/lsxliron/dbx`, the `go` directive, and the dependencies above at the listed versions (the latest release for cobra, BurntSushi/toml, logrus, and `x/term`). `go.sum` comes from `go mod tidy`.

#### 2. `cmd/dbx/main.go` (Create)

*   **Type / Scope:** program entry point.
*   **Proposed Changes:** imports `internal/cli` and, only for their registration side effects, `backend/all` and `store/all`. `main` calls `os.Exit(cli.Execute(os.Args[1:]))`. Nothing else.

#### 3. `internal/exitcode/exitcode.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   Constants: `OK = 0`, `Internal = 1`, `Usage = 64`, `NotFound = 65`, `NoConfig = 66`, `UnknownAlias = 67`, `Unavailable = 69`, `ExecFailed = 71`, `NoBinary = 72`, `Auth = 77`, `Config = 78`, `Cancelled = 130`.
    *   Type `Error struct { Code int; Msg string; Err error }`. `Error()` returns `Msg`, or `Msg + ": " + Err.Error()` when `Err` is set. `Unwrap()` returns `Err`.
    *   `New(code int, msg string, err error) *Error`.
    *   `CodeOf(err error) int`: 0 for nil; otherwise the code of the first `*Error` in the chain (`errors.As`); otherwise `Internal` (1).

#### 4. `internal/exitcode/exitcode_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:** `CodeOf` on nil (0), a plain error (1), a wrapped `*Error`, and nested wrapping. `Error()` with and without `Err`.

#### 5. `internal/secret/secret.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `type Value struct{ p *string }`. The text sits behind a pointer, so `fmt` printing the struct raw (for example through an unexported field) shows an address, never the text.
    *   Value receivers for `String()`, `GoString()`, `Format(fmt.State, rune)`, and `MarshalText()`, which all return `[redacted]`. `MarshalJSON()` returns the JSON string `"[redacted]"`.
    *   `Reveal() string` returns the text. A doc comment says only `internal/launch` may call it.
    *   `New(string) Value` and `Empty() bool`.
    *   Plain usernames are wrapped in a `Value` too. They aren't secret, but one type keeps `Creds` simple.

#### 6. `internal/secret/secret_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   Printing a `Value` never shows the text: `%v`, `%s`, `%+v`, `%#v`, `%q`, a `Value` inside a struct as an exported field and as an unexported field, a `*Value`, a map value, `json.Marshal` (which must produce valid JSON), and a logrus field written to a buffer.
    *   `Reveal` returns the text.

#### 7. `internal/ref/ref.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `IsReference(s string) bool` is true when `s` contains `://`.
    *   `Split(s string) (store, rest string, err error)` splits on the first `://`. The store name must match `^[A-Za-z0-9_-]+$`.
    *   `CheckPath(p string) error` enforces the P11 path rules: not empty, no leading or trailing `/`, no empty, `.`, or `..` segments, no `#`.
    *   `SplitField(rest string) (path, field string, hasField bool)` splits on the first `#`.
    *   `CheckField(f string) error`: not empty, no `#`.
    *   `LooksLikeRef(s string) bool`: matches `^[A-Za-z0-9_-]+://`, for `config show`.
    *   No trimming and no percent-decoding. Error messages describe the rule that failed and never include the input.

#### 8. `internal/ref/ref_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   **Valid:** `myVault://db/mydb1#password`, `my_store-2://a/b`.
    *   **Invalid:**
        *   an empty store name;
        *   a store name with `.` or a space;
        *   a missing path;
        *   `a//b`, `/a`, `a/`, `a/../b`, `a/./b`;
        *   `#` in the path;
        *   an empty field, or a field containing `#` (`CheckField`).
    *   **Whitespace is kept, not trimmed:** `" myVault://a"` fails `Split` (a space in the store name), and `"myVault://a "` passes `Split`, keeping the trailing space in `rest`.
    *   No error message contains the input string.

#### 9a. `internal/problem/problem.go` and `problem_test.go` (Create)

*   **Type / Scope:** leaf library. It imports no dbx package, so `backend`, `store`, and `internal/config` can all use it without an import cycle.
*   **Proposed Changes:**
    *   `type Severity int` with `Error` and `Warning`.
    *   `Problem{Severity; Where string; Msg string}`. `Where` is a dotted path such as `db.mydb1.password`.
    *   `Errorf(where, format, args...)` and `Warnf(...)`.
    *   `(p Problem) String(path string) string` gives `<path>: <where>: <msg>`.
    *   Tests check the formatting.

#### 9. `backend/backend.go` (Create)

*   **Type / Scope:** library: the backend interface and its registry.
*   **Proposed Changes:**
    *   The `Backend`, `Entry`, `HostPort`, `DecodeContext`, `Candidate`, `Creds`, and `Command` types from the Technical Plan. Problems use `problem.Problem`.
    *   `Register` panics on a duplicate or empty name. `Lookup(name)`. `Names()` returns the names sorted.
    *   The registry is a package-level map guarded by a mutex.

#### 10. `backend/hostport.go` and `backend/hostport_test.go` (Create)

*   **Type / Scope:** shared helper and its test.
*   **Proposed Changes:**
    *   `ParseHostPort(s string) (HostPort, error)` accepts `host`, `host:port`, `[ipv6]`, and `[ipv6]:port`. A missing port gives `Port == 0`.
    *   It rejects an empty host, a port outside 1–65535, and a host containing `,` or whitespace. A comma would add an extra host to a PostgreSQL connection string.
    *   `String()` gives `host` or `host:port`, with IPv6 in brackets.
    *   Tests cover each accepted and rejected form.

#### 11. `backend/postgres/postgres.go` (Create)

*   **Type / Scope:** database family.
*   **Proposed Changes:**
    *   `init()` registers it under the name `postgres`.
    *   **`Keys()`:** `hosts`, `database`, `params`.
    *   **`Decode`:**
        *   `hosts` is required and needs at least one entry.
        *   `database` is optional.
        *   `params` is an optional map whose values are strings or integers. Any other type is a problem.
        *   The reserved keys `password`, `passfile`, `user`, `host`, `hostaddr`, `port`, `dbname`, and `service` are problems.
    *   **`Candidates()`:** `[{psql}]`.
    *   **`OwnedPrefixes()`:** `["PG"]`.
    *   **`Command`:**
        *   `Args = ["-d", conninfo, passthrough...]`.
        *   `Env` gets `PGUSER` and `PGPASSWORD` when those credentials are set.
        *   The connection string is `host='h1,h2' port='p1,p2'` (in config order, with a missing port written as 5432), then `dbname='…'` if set, then `params` sorted by key.
        *   Every value is single-quoted, with `\` and `'` escaped. The string never contains a user or password.

#### 12. `backend/postgres/postgres_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   **Command output:**
        *   `mydb1` from the example config, matching the Technical Plan's worked example exactly;
        *   one host with no port (5432 is written);
        *   IPv6;
        *   no database, so no `dbname`;
        *   quoting of values containing spaces, `'`, and `\`;
        *   `database = "x host=evil"` stays inside one quoted value.
    *   **Decode errors:** each reserved key is rejected, and so is a boolean value.
    *   **No credentials in `Args`:** given distinctive marker values, `Args` never contains the password or the username.

#### 13. `backend/clickhouse/clickhouse.go` (Create)

*   **Type / Scope:** database family.
*   **Proposed Changes:**
    *   `init()` registers it under the name `clickhouse`.
    *   **`Keys()`:** `hosts`, `database`, `params`.
    *   **`Decode`:**
        *   reads `hosts` (required, at least one), `database`, and `params` (string, integer, or boolean values);
        *   checks reserved keys with `_` treated as `-`: `password`, `user`, `host`, `port`, `database`, `config-file`, `config`, `ask-password`, `connection`;
        *   returns warnings for more than one host (`clickhouse uses only the first host (<h[:p]>); <n> others ignored`) and for a port of 8123 or 8443.
        *   These are the only multi-host warnings; `Command` doesn't repeat them.
    *   **`Candidates()`:** `[{clickhouse-client}, {clickhouse, [client]}]`.
    *   **`OwnedPrefixes()`:** `["CLICKHOUSE_"]`.
    *   **`Command`:**
        *   `Args = ["--host", h, ("--port", p)?, ("--database", d)?, params..., passthrough...]`, using the first host. `--port` appears only when the config gave a port.
        *   `params` are sorted by key. A string or integer becomes `--key=value`, `true` becomes `--key`, and `false` is dropped.
        *   `Env` gets `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` when those credentials are set.

#### 14. `backend/clickhouse/clickhouse_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   **Command output:**
        *   the `analytics` worked example;
        *   no port in the config gives no `--port`, including with `params = { secure = true }`;
        *   with several hosts, only the first is used;
        *   boolean, string, and integer params.
    *   **Decode:**
        *   several hosts produce one warning;
        *   ports 8123 and 8443 each produce a warning;
        *   `ask_password` is rejected the same as `ask-password`.
    *   **No credentials in `Args`.**

#### 14a. `backend/mongodb/mongodb.go` and `backend/mongodb/mongodb_test.go` (Create, after the first version)

*   **Type / Scope:** the MongoDB family and its unit tests.
*   **Proposed Changes:**
    *   `init()` registers it under the name `mongodb`. `Keys()` is `url`, `database`; `Candidates()` is `[{mongosh}]`; `OwnedPrefixes()` is `["DBX_MONGO_"]`.
    *   **`Decode`:** `url` is required and parsed as `scheme://host[:port][,host[:port]...][/[database]][?options]`, with scheme `mongodb` or `mongodb+srv` (one DNS name, not an IP address, and no port). It rejects user information, an unbracketed IPv6 address, more than one path segment, options that don't parse, and the secret-holding options in the per-family table. `database` is allowed only when the URL names none. `username` without `password`, or the reverse, is a problem.
    *   **`Command`:** `--nodb --norc --shell --eval <Script> <passthrough…>`; `DBX_MONGO_URL` is the URL rebuilt without credentials, plus `DBX_MONGO_USER` and `DBX_MONGO_PASSWORD` when set. `Script` is a one-line constant.
    *   **Tests:** URL parsing and rebuilding (replica sets, `mongodb+srv`, IPv6, a separate `database`), every Decode problem, no URL or credential in `Args`, and the script reading and deleting each variable under the owned prefix.
*   `internal/config/show.go` also replaces the user information in any `url` value with `[redacted]`, cutting at the last `@`, so `config show` and the picker's popup hide a password a user put in a MongoDB URL by mistake.

#### 15. `backend/all/all.go` and `backend/all/all_test.go` (Create)

*   **Type / Scope:** registration bundle and its test.
*   **Proposed Changes:**
    *   `all.go` imports `backend/postgres`, `backend/clickhouse` and `backend/mongodb` only for their side effects.
    *   The test reads the subdirectories of `backend/` (excluding `all`) and checks that `backend.Names()` equals that set.

#### 16. `store/store.go` (Create)

*   **Type / Scope:** library: the store interface and its registry.
*   **Proposed Changes:**
    *   The `Store`, `Instance`, `Ref`, and `RefKey` types from the Technical Plan. `RefKey{Store, Path, Field}` includes the store name, so keys from different stores never collide.
    *   Sentinel errors `ErrAuth`, `ErrNotFound`, `ErrUnavailable`.
    *   `Register` panics on a duplicate or empty kind. `Lookup(kind)`. `Names()` returns the kinds sorted.
    *   There's no cross-store helper: `internal/launch` groups references by store name.

#### 17. `store/vault/vault.go` (Create)

*   **Type / Scope:** secret store.
*   **Proposed Changes:**
    *   `init()` registers the kind `vault`.
    *   **`Keys()`:** `url`, `mountPath`, `kvVersion`.
    *   **`Decode`:**
        *   `mountPath` is required and non-empty, with no leading or trailing `/`.
        *   `kvVersion` is optional, and must be 1 or 2.
        *   It resolves the address: `url`, else `dc.Env("VAULT_ADDR")`, else the problem "no Vault address: set url or VAULT_ADDR".
        *   The instance implements `ServerAddress()`, which returns the normalized address. Normalizing means parsing with `net/url`, lowercasing the scheme and host, adding the default port (80 or 443) if missing, and removing a trailing `/`.
    *   **`Kind()`, `Location()`:** `vault`, and the address.
    *   **`ParseRef`:** `ref.SplitField`, then `ref.CheckPath` and `ref.CheckField`. The field is required.
    *   **`Resolve(ctx, refs)`:**
        1. Get the token (file 18).
        2. Build the client in this order:
            *   `cfg := api.DefaultConfig()`, returning `ErrUnavailable` if `cfg.Error` is set;
            *   `cfg.Timeout = 10s` and `cfg.MaxRetries = 0`;
            *   `c, err := api.NewClient(cfg)`;
            *   `c.SetAddress(addr)`, which overrides any `VAULT_AGENT_ADDR` that `DefaultConfig` read;
            *   `c.SetToken(token)`.
        3. Determine the KV version once (file 19).
        4. Read each distinct path once, and pick out the fields.
        5. Map errors (file 19).
    *   Every error wraps a store sentinel. Its message names the store, path, and field, never a value.

#### 18. `store/vault/token.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `getToken(env func(string) (string, bool), helper func() (tokenhelper.TokenHelper, error), storeAddr string) (token, source string, err error)`.
    *   **Order:**
        1. `VAULT_TOKEN`, trimmed; source `env`.
        2. Otherwise, `helper()`, which in production is `cliconfig.DefaultTokenHelper`, then `.Get()`, trimmed. The source is `file` when the helper is the built-in `~/.vault-token` helper (`*tokenhelper.InternalTokenHelper`), and `helper` otherwise.
    *   The first non-empty token wins. A rejected token doesn't fall back.
    *   **Errors** (all `ErrAuth`):
        *   `helper()` or `.Get()` returns an error: "can't read the Vault token helper".
        *   The source is `file` or `helper`, `VAULT_ADDR` is set, and its normalized form differs from `storeAddr`: "token from <source> belongs to VAULT_ADDR=<addr>, not <url>".
        *   The source is `file` or `helper`, `VAULT_ADDR` is set, and `NormalizeAddr` rejects it: "invalid VAULT_ADDR; can't determine the saved Vault token's server". The value isn't printed.
        *   No token: "no Vault token; run `vault login`".

#### 19. `store/vault/kv.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   **`detectVersion(ctx, c, mount)`** calls `c.Logical().ReadWithContext(ctx, "sys/internal/ui/mounts/"+mount)` and reads `data.options.version`, a JSON string. "2" means v2. A missing value, or "1", means v1. Anything else is `ErrUnavailable`. A 403 is `ErrAuth` with "can't detect KV version of <mount>; set kvVersion".
    *   **`read(ctx, c, version, mount, path)`** calls `c.KVv2(mount).Get(ctx, path)` or `c.KVv1(mount).Get(ctx, path)`.
    *   **`classify(ctx, c, err, path)`:**
        *   `errors.Is(err, api.ErrSecretNotFound)`, or nil data on v1, is `ErrNotFound`.
        *   A `*api.ResponseError` with status 403 leads to `c.Auth().Token().LookupSelfWithContext(ctx)`. If that fails, the error is `ErrAuth` with "token invalid or lacks lookup-self; run `vault login`". If it succeeds, the error is `ErrAuth` with "token has no access to <path>".
        *   A 404 is `ErrNotFound`.
        *   A status of 500 or more, or a non-HTTP (network) error, is `ErrUnavailable`.
    *   A missing field, or a field that isn't a string, is `ErrNotFound`.
    *   `ctx` comes from the cobra command's context.

#### 20. `store/vault/vault_test.go` (Create)

*   **Type / Scope:** unit test, with an `httptest` server that imitates Vault.
*   **Proposed Changes:**
    *   **Reads:** KV v2; KV v1; `kvVersion` set, so no mount lookup is made; a version value other than "1" or "2".
    *   **Detection and access errors:**
        *   detection denied;
        *   404 is `ErrNotFound`;
        *   a deleted v2 secret;
        *   a missing field;
        *   a non-string field.
    *   **403 handling:** `lookup-self` failing (expired); `lookup-self` succeeding (no policy).
    *   **Unavailable:** a 500, and a closed port, are `ErrUnavailable`.
    *   **One read per path:** username and password on the same path cause one request (request counter).
    *   **Tokens, with a fake environment and a fake helper:**
        *   `VAULT_TOKEN` wins;
        *   the helper is used when `VAULT_TOKEN` is unset;
        *   a helper error;
        *   no token;
        *   the address-mismatch refusal, including addresses that differ only in case, a trailing `/`, or a default port, which are not refused;
        *   whitespace trimming.
    *   **`VAULT_AGENT_ADDR` pointing elsewhere is ignored.**
    *   **No error string contains the secret value.**

#### 21. `store/pass/pass.go` (Create)

*   **Type / Scope:** secret store.
*   **Proposed Changes:**
    *   `init()` registers the kind `pass`.
    *   **`Keys()`:** `storeDir`.
    *   **`Decode`:** the store directory is `storeDir` (a leading `~` expanded with `dc.Home`; a relative path is a problem), else `dc.Env("PASSWORD_STORE_DIR")`, else `<dc.Home>/.password-store`.
    *   **`Kind()`, `Location()`:** `pass`, and the directory.
    *   **`ParseRef`:** `ref.CheckPath`. A `#` is a problem.
    *   **`Resolve`, for each distinct path:**
        1. Check that `<dir>/<path>.gpg` is a regular file. Otherwise `ErrNotFound`.
        2. Run `<passBin> show -- <path>` with the inherited environment, with `PASSWORD_STORE_DIR` set to `<dir>` (any existing entry is replaced, not duplicated). stdin and stderr are dbx's own; stdout is captured.
        3. Take the text up to the first `\n`, and remove one trailing `\r`.
            *   An empty value is `ErrNotFound`.
            *   Any non-zero exit is `ErrAuth`. `pass`'s own stderr shows the cause.
            *   A missing binary is `ErrUnavailable`.
    *   The `passBin` seam defaults to `exec.LookPath("pass")`.

#### 22. `store/pass/pass_test.go` (Create)

*   **Type / Scope:** unit test, with a fake `pass` shell script in `t.TempDir()`.
*   **Proposed Changes:**
    *   **Reading:** first-line extraction; CRLF; an empty first line.
    *   **Failures:**
        *   a folder path with no `.gpg` file is `ErrNotFound`, and `pass` isn't run;
        *   a non-zero exit;
        *   `pass` missing.
    *   **Directory resolution:**
        *   `~` expansion;
        *   a relative `storeDir` is rejected;
        *   the fallback chain (`storeDir`, `PASSWORD_STORE_DIR`, default);
        *   an inherited `PASSWORD_STORE_DIR` is replaced, not duplicated.
    *   **`ParseRef`:** a path with `..` is rejected.

#### 23. `store/all/all.go` and `store/all/all_test.go` (Create)

*   **Type / Scope:** registration bundle and its test.
*   **Proposed Changes:** the same pattern as `backend/all`, for `store/vault` and `store/pass`. The test compares the directories with `store.Names()`.

#### 24. `internal/config/locate.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Locate(flagPath string, env func(string) (string, bool), home string, exists func(string) bool) (path string, checked []string, err error)`.
    *   It implements the four-step lookup from the Technical Plan.
        *   An empty `DBX_CONFIG_HOME` counts as unset.
        *   A relative one is `exitcode.Config` with "DBX_CONFIG_HOME must be an absolute path".
        *   `XDG_CONFIG_HOME` is used only when it's set, non-empty, and absolute.
    *   A not-found error is `exitcode.NoConfig` and lists `checked`.

#### 25. `internal/config/schema.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   Types:
        *   `Config{Path string; Log LogConfig; Rex RexConfig; Stores map[string]store.Instance; DBs map[string]DB; Warnings []problem.Problem}`;
        *   `LogConfig{Level string; File string}`;
        *   `RexConfig{OpenInNewBlock bool; Placement string; Ratio float64; Focus bool; LabelWithAlias bool}`;
        *   `DB{Alias, Family string; Tags []string; Username Credential; Password Credential; Entry backend.Entry; Backend backend.Backend}`;
        *   `Credential{Set bool; Plain string; Ref store.Ref; Store store.Instance}`. `Plain` is set for a plain username; `Ref` and `Store` are set for a reference.
    *   Defaults:
        *   log: `level=info`;
        *   rex: `openInNewBlock=false`, `placement=right`, `ratio=0.5`, `focus=true`, `labelWithAlias=true`.
    *   The core key names are `log.{level,file}`, `rex.{openInNewBlock,placement,ratio,focus,labelWithAlias}`, `secretStore.<n>.kind`, and `db.<a>.{family,tags,username,password}`.

#### 26. `internal/config/load.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Load(path string, dc backend.DecodeContext) (*Config, error)`.
    *   **Parse:** `toml.DecodeFile` into a raw struct where `log` and `rex` are each a `toml.Primitive`, and `secretStore` and `db` are each a `map[string]toml.Primitive`.
        *   On failure, `errors.As` extracts a `toml.ParseError`, and the problem is `syntax error at line L, column C`, using `Position.Line` and `Position.Col`.
        *   The library's own message (`Error()`, `Message`, `ErrorWithPosition()`) is never printed, because it can quote a password.
    *   **Then, collecting every problem:**
        1. **Names:** each alias and store name must match `^[A-Za-z0-9_-]+$`.
        2. **Identify plugins:** decode `family` for each `db.<alias>` and `kind` for each `secretStore.<name>`. An unknown value is one problem that lists the registered names.
        3. **Key spelling** (file 27).
        4. **Top-level tables:**
            *   `log.level` must be one of `debug`, `info`, `warn`, `error`;
            *   `log.file`: a leading `~` is expanded, and a relative path is a problem;
            *   `rex.placement` must be one of `right`, `below`, `window`;
            *   `rex.ratio` must satisfy 0 < ratio < 1.
        5. **Stores:** decode each store through its kind's `Decode(name, raw, md, dc)`.
        6. **Vault servers:** when instances that implement `ServerAddress()` return more than one value, one check-only warning at the first store on a second server lists every such store and its address. `loadConfig` skips check-only warnings; `config check` prints them, and exits 0 if there are no errors.
        7. **Entries:** decode each entry's common fields, then the family's `Decode`.
        8. **Credentials:** classify `username` and `password` with `ref.IsReference`.
            *   A reference goes through `ref.Split`, a defined store, and that store's `ParseRef`.
            *   A plain `password` is a problem.
            *   Problems about credentials never include the value.
    *   Any error-severity problem gives `exitcode.Config` holding the list. Otherwise it returns the `Config` with warnings attached.

#### 27. `internal/config/keys.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `checkKeys(md toml.MetaData, known func(table []string) ([]string, bool)) []problem.Problem` walks `md.Keys()`.
    *   **Known keys for each table:**
        *   `log` and `rex`: the core keys;
        *   `secretStore.<name>`: `kind` plus `Store.Keys()` for its kind;
        *   `db.<alias>`: the core keys plus `Backend.Keys()` for its family.
        *   When the family or kind is unknown, only the core keys are checked. Step 2 has already reported the unknown value.
    *   Keys under `db.<alias>.params` are skipped, because they use the client's own names.
    *   Matching is case-sensitive.
    *   An unknown key gets a suggestion when a known key is within edit distance 2. The suggestion ignores case, so `mountpath` suggests `mountPath`.
    *   Levenshtein distance is implemented locally.

#### 28. `internal/config/problems.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:** helpers that build credential problems naming the key and rule, never the value, and `FormatAll(path, []problem.Problem)` for printing.

#### 29. `internal/config/show.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Redact(raw []byte) (out []byte, line, col int, err error)`.
    *   **Parse:** `toml.Decode` into `map[string]any`. On a parse error, return only the error's line and column, and no output.
    *   **Redact:** walk the tree, including nested tables, inline tables, and arrays of tables. Replace every value under a key named exactly `password` with `"[redacted]"`, unless it's a string that passes `ref.LooksLikeRef`.
    *   **Re-encode** with `toml.NewEncoder`. Comments and key order aren't kept; the Technical Plan says so.

#### 30. `internal/config/*_test.go` and `internal/config/testdata/*.toml` (Create)

*   **Type / Scope:** unit tests and fixture configs. The tests blank-import `backend/all` and `store/all` so the real families and stores are registered. Environments are fake `env` functions.
*   **Proposed Changes:**
    *   **`Locate`:**
        *   the flag wins;
        *   `DBX_CONFIG_HOME` set, with the file missing: exit 66;
        *   `DBX_CONFIG_HOME` empty: treated as unset;
        *   `DBX_CONFIG_HOME` relative: exit 78;
        *   `XDG_CONFIG_HOME` relative, empty, or set with the file missing: falls through;
        *   the default is missing: exit 66, listing each path checked.
    *   **`Load`:**
        *   `docs/config.example.toml` loads;
        *   an unknown key with a suggestion;
        *   wrong case (`mountpath`);
        *   `params` subkeys aren't flagged;
        *   an unknown family; an unknown store kind;
        *   a bad alias name;
        *   a bad `log.level`, `placement`, and `ratio`;
        *   a relative `log.file`;
        *   an unknown store in a reference, listing the defined stores;
        *   a plain password rejected without echoing the value;
        *   two Vault stores with addresses that differ, and two that differ only in case, a trailing `/`, or a default port, which are accepted;
        *   several errors reported together;
        *   the ClickHouse multi-host warning doesn't fail the load;
        *   a syntax error next to an unterminated `password = "hunter2` reports the line and column, and the output doesn't contain `hunter2`.
    *   **`Redact`:**
        *   plain, dotted (`db.x.password`), quoted (`"password"`), inline-table, and `params.password` values are redacted;
        *   a reference is kept;
        *   a broken file returns no output, only its position.

#### 31. `internal/launch/plan.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   **`Plan(db config.DB, passthrough []string) LaunchPlan`** returns a `LaunchPlan{DB; Backend; Candidates; Refs; Passthrough; Command}`. `Command` is built by calling `Backend.Command` with placeholder `Creds`: a reference becomes `secret.New("<" + ref.String() + ">")`, and a plain username becomes `secret.New(plain)`. `--dry-run` renders this plan.
    *   **`Resolve(ctx, plan) (backend.Creds, error)`** groups `plan.Refs` by store name, calls each store's `Resolve` once, and fills `Creds`. A plain username is wrapped with `secret.New`.
    *   **Store errors map to exit codes:** `ErrAuth` → `exitcode.Auth`, `ErrNotFound` → `exitcode.NotFound`, `ErrUnavailable` → `exitcode.Unavailable`.

#### 32. `internal/launch/env.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `BuildEnv(inherited []string, ownedPrefixes []string, set map[string]secret.Value) []string`.
    *   It drops every inherited entry whose name starts with an owned prefix or with `VAULT_`, then appends `set`, sorted by name.
    *   `Reveal` is called only within `internal/launch`: here, and in the dry-run rendering of placeholders.
    *   The result has no duplicate names.

#### 33. `internal/launch/exec.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Launcher{LookPath func(string) (string, error); Exec func(string, []string, []string) error; Environ func() []string; Log *logging.Logger}`. Production uses `exec.LookPath`, `syscall.Exec`, and `os.Environ`.
    *   `Launch(ctx, plan LaunchPlan) error` runs connect-flow steps 5–10:
        *   print the "connecting" line;
        *   find the binary;
        *   `Resolve`;
        *   rebuild `Command` with the real creds;
        *   `BuildEnv`;
        *   close the log file;
        *   `Exec`.
    *   **Finding the binary:** `exec.ErrDot` counts as not found. The error is `exitcode.NoBinary` and lists the PATH that was searched. `argv[0]` is the candidate name that was found.
    *   **If exec fails:** `Log.Reopen()`, then return `exitcode.ExecFailed`. The CLI prints it, so it's logged.

#### 34. `internal/launch/*_test.go` (Create)

*   **Type / Scope:** unit tests.
*   **Proposed Changes:**
    *   **`BuildEnv`:**
        *   a stale `PGPASSWORD` is replaced, not duplicated;
        *   `PGUSER`, `PGHOST`, `PGSSLROOTCERT`, and `PGOPTIONS` are removed;
        *   `CLICKHOUSE_SECURE` is removed for ClickHouse;
        *   `PSQLRC`, `PSQL_HISTORY`, and `PAGER` are kept;
        *   every `VAULT_*` is removed;
        *   no password means no `PGPASSWORD` at all;
        *   no duplicates.
    *   **`Plan`:** the dry-run `Command` holds `<myVault://…>` placeholders and the plain username. Its argv equals the argv `Launch` passes to `Exec`.
    *   **`Launch`, with a fake `Exec`:**
        *   path, argv, and env for both families;
        *   the `clickhouse client` fallback;
        *   binary not found;
        *   `ErrDot`;
        *   exec failure gives exit 71, and the log file is reopened;
        *   the log file is closed before `Exec`;
        *   the password never appears in argv or in the log file.

#### 35. `internal/rex/rex.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `Opener{Env func(string) (string, bool); RexBin func() (string, error); Run func(ctx, bin string, args []string) error; Self func() (string, error); Getwd func() (string, error)}`.
    *   `(o *Opener) ShouldOpen(cfg config.RexConfig, here, dryRun bool) bool`: true when `REX_SERVER` is set and non-empty, `OpenInNewBlock` is true, and neither `here` nor `dryRun` is set.
    *   `(o *Opener) Open(ctx, cfg, alias, configPath string, verbose bool, passthrough []string) error` builds this argv, in this order:

        ```text
        run --timeout 2s --interactive --cwd <Getwd()>
            [--split <placement> [-b $REX_BLOCK] --ratio <round(ratio×100), clamped to 1–99>]   (not for "window")
            --focus=<focus> [--label <alias>]
            -- <Self()> connect --here --pause-on-error --config <configPath> [--verbose] <alias> [-- <passthrough>]
        ```

    *   It runs the argv with a 3-second context deadline as a backstop.
    *   It returns nil, `ErrTimeout` (its message adds "a Rex block may still open"), or an error whose message is the reason.
    *   No `--env` flags are passed; `rex` inherits dbx's environment unchanged.

#### 36. `internal/rex/rex_test.go` (Create)

*   **Type / Scope:** unit test, with a fake `Run`.
*   **Proposed Changes:**
    *   **`ShouldOpen` truth table:** `REX_SERVER` unset or empty; `openInNewBlock` false; `--here`; `--dry-run`.
    *   **The argv for each placement:**
        *   `right` and `below`;
        *   `window`, which has no `--split`, `-b`, or `--ratio`;
        *   no `REX_BLOCK` means no `-b`;
        *   `--interactive` and `--cwd` are always present;
        *   `--focus=false`;
        *   the label on and off;
        *   the ratio clamped.
    *   **The inner command:** `--here`, `--pause-on-error`, `--config <path>`, `--verbose` when set, and the passthrough after `--`.
    *   **Failures:** `rex` not found; a non-zero exit; a fake that blocks returns `ErrTimeout` within the deadline.

#### 37. `internal/picker/picker.go` (Create)

*   **Type / Scope:** library (a bubbletea model).
*   **Proposed Changes:**
    *   `type Item struct{ Alias, Family, Database string; Hosts, Stores, Tags []string; Config string }`. `Stores` holds the names of the secret stores the credentials come from; `Config` is the entry's table as TOML, for the config view.
    *   `var ErrCancelled = errors.New("cancelled")`.
    *   `Pick(items []Item, tty *os.File) (alias string, err error)`. The caller guarantees that `items` isn't empty.
    *   A bubbletea model drawn with lipgloss: banner, search box, table and shortcuts, as in the Picker section. `j`/`k` move, `/` focuses the live search, Enter returns the alias, and `q` (outside the search box) or Ctrl-C returns `ErrCancelled`. The table scrolls to keep the selected row visible.
    *   The program reads from and writes to `tty`.
    *   `Pick` returns only after the program has exited and restored the terminal.

#### 38. `internal/picker/picker_test.go` (Create)

*   **Type / Scope:** unit test of the model's update function.
*   **Proposed Changes:**
    *   `j`, `k` and the arrow keys move, stopping at either end; Enter returns the selected alias.
    *   `q` and Ctrl-C cancel; Esc outside the search box doesn't.
    *   Search: each searched field matches (name, family, database, any tag, any host, store name), case-insensitively and on every word; `j`, `k` and `q` are typed into the box; Ctrl-W deletes a word; Enter keeps the filter and returns to the table, showing only the matches; Esc clears it.

#### 39. `internal/ui/list.go`, `internal/ui/info.go`, `internal/ui/dryrun.go` (Create)

*   **Type / Scope:** library (lipgloss rendering).
*   **Proposed Changes:**
    *   Each renderer takes an `io.Writer` and an `isTTY bool`: lipgloss tables and styles with a terminal, plain text separated by tabs without one.
    *   **`list`:** columns and `--tag` filtering as in the Technical Plan. `RenderListJSON(w, path, entries)` writes the unstable JSON shape with `encoding/json`, from a dedicated struct with no credential fields.
    *   **`info`:** the fields from the Technical Plan, including each store's `Kind()` and `Location()`.
    *   **`dryrun`:** renders a `LaunchPlan`:
        *   the candidate binaries;
        *   the argv;
        *   the variables that would be set, with placeholders shown as `<reference>`;
        *   the owned prefixes and `VAULT_*` as removed.

#### 40. `internal/ui/*_test.go` and `internal/ui/testdata/*.golden` (Create)

*   **Type / Scope:** golden-file tests.
*   **Proposed Changes:**
    *   Plain-text output for `list` (with and without `--tag`), `info`, and `dryrun`. `-update` regenerates the golden files.
    *   `list --json` checks `schemaVersion: 0`, `unstable: true`, and that no reference or username appears.
    *   With a terminal, a smoke test that no secret marker appears.

#### 41. `internal/logging/logging.go` (Create)

*   **Type / Scope:** library.
*   **Proposed Changes:**
    *   `NewDefault(stdout, stderr io.Writer, env func(string) (string, bool), home string) *Logger` is used before the config loads. It opens the default log file: `$XDG_STATE_HOME/dbx.log`, else `<home>/.local/state/dbx.log`.
    *   `(l *Logger) Configure(cfg config.LogConfig, verbose bool)` runs after loading. It sets the level (`debug` with `verbose`) and switches to `cfg.File` if one is set.
    *   **Writers:** `l.Stdout()` and `l.Stderr()` are `io.Writer`s. Each writes to the real stream and copies every complete line to the file as `<RFC 3339 time> <stdout|stderr> <text>`, with ANSI escape sequences removed.
        *   The logrus logger writes to `l.Stderr()`, with a custom formatter that produces `dbx: <message>`, plus ` key=value` fields at `debug`.
        *   The CLI and `internal/ui` write command output to `l.Stdout()`.
    *   **The file:** dbx creates a missing directory with mode 0700, and opens the file `O_APPEND|O_CREATE|O_WRONLY` with mode 0600. If opening or writing fails, dbx prints one warning to stderr and keeps running without the file.
    *   **`Close()`** flushes and closes the file before exec. **`Reopen()`** opens it again after a failed exec.

#### 42. `internal/logging/*_test.go` (Create)

*   **Type / Scope:** unit test.
*   **Proposed Changes:**
    *   The file is created with mode 0600, and its directory with 0700.
    *   Lines written to `Stdout()` and `Stderr()` appear in the file with a timestamp and the stream name, and without ANSI codes.
    *   At `level=warn`, an info message appears in neither stderr nor the file.
    *   `--verbose` switches to `debug`.
    *   An unwritable path produces one warning, not an error.
    *   `Close` followed by `Reopen` keeps appending.
    *   A `secret.Value` logged as a field shows `[redacted]`.

#### 43. `internal/cli/root.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   **Entry points:**
        *   `type Deps struct{ Env func(string) (string, bool); Environ func() []string; Stdin io.Reader; Stdout, Stderr io.Writer; Home string; IsTTY func(*os.File) bool; OpenTTY func() (*os.File, error); Launcher launch.Launcher; Rex rex.Opener }`.
        *   `Run(args []string, d Deps) int` does the work.
        *   `Execute(args []string) int` calls `Run` with the production values.
    *   **Startup:** `Run` creates the logger with `logging.NewDefault`, builds the cobra tree with `SilenceErrors` and `SilenceUsage`, runs it, prints any error once as `dbx: <message>` (one line per config problem), closes the logger, and returns `exitcode.CodeOf(err)`.
    *   **Usage errors** are wrapped as `exitcode.Usage`: flag errors (`SetFlagErrorFunc`), argument-validator errors, and unknown subcommands. The root has `Args: cobra.NoArgs`, wrapped the same way.
    *   **Persistent flags:** `--config <file>` and `--verbose`.
    *   **With no subcommand, the root command runs the picker flow:**
        *   If stdin or stdout isn't a terminal, it prints usage and exits 64.
        *   It loads the config. With zero entries, it prints `dbx: no connections configured in <path>` to stderr and exits 0.
        *   It opens `/dev/tty` and calls `picker.Pick`. `picker.ErrCancelled` gives exit 130.
        *   Otherwise it runs the shared connect flow (file 44) with the chosen alias.

#### 44. `internal/cli/connect.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   `dbx connect <alias> [--here] [--dry-run] [-- <client args>]`, plus the hidden flag `--pause-on-error` (`MarkHidden`).
    *   **Arguments:** a shared validator `oneAliasBeforeDash` takes `n := cmd.ArgsLenAtDash()`, using `len(args)` if `n < 0`, and requires `n == 1`; any other count is `exitcode.Usage`. The client arguments are `args[n:]`.
    *   **`runConnect` steps:**
        1. Load the config, and `Configure` the logger. Print load warnings.
        2. Look up the alias. A miss is exit 67, with the nearest alias suggested.
        3. If `Rex.ShouldOpen(...)`, call `Rex.Open`.
            *   On success, print `dbx: opened <alias> in a new Rex block` at info and return.
            *   On failure, print one warning with the reason, log the details at debug, and continue.
        4. Build `launch.Plan`. With `--dry-run`, render it and return.
        5. Otherwise, call `Launcher.Launch`.
    *   **`--pause-on-error`:** if any step before exec returns an error, print it, read one line from `Deps.Stdin`, then return the same error so its exit code is kept.
    *   **Completion:** `ValidArgsFunction` completes aliases from the config. If the config can't be loaded, it returns no completions and no error.

#### 45. `internal/cli/list.go`, `internal/cli/info.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   `list [--tag t]... [--json]`. `--tag` is a `StringArrayVar`, so values aren't split on commas. The `--json` help text says "unstable: the output shape may change".
    *   `info <alias>` uses `oneAliasBeforeDash` and accepts no client arguments.
    *   Both have alias completion, load the config, and call the `internal/ui` renderers. They pass `term.IsTerminal(int(f.Fd()))` for stdout.

#### 46. `internal/cli/config.go` (Create)

*   **Type / Scope:** CLI.
*   **Proposed Changes:**
    *   **`config show`:**
        *   Locates the file (exit 66 if it's not found) and reads it.
        *   Prints the path.
        *   If `config.Redact` succeeds, prints its output. If not, prints `dbx: <path>: syntax error at line L, column C`, with no contents, and exits 0.
        *   It doesn't validate.
    *   **`config check`:** locates and loads the file, then prints every problem, errors first. Exit 78 with any errors, 0 otherwise. With no problems, it prints `dbx: <path>: OK`.

#### 47. `internal/cli/*_test.go` (Create)

*   **Type / Scope:** command-level tests, calling `Run` with fake `Deps`.
*   **Proposed Changes:** the exit code and output for each case:
    *   **Usage errors (64):** a bad flag; a missing alias; an unknown subcommand; bare `dbx` without a terminal.
    *   **Config errors:**
        *   unknown alias: 67;
        *   config error: 78, with every problem printed;
        *   `config show` on a file that doesn't parse: path and position only;
        *   `config show` on a file that fails validation: redacted contents;
        *   `config check` with warnings only: 0.
    *   **Connect:**
        *   `dbx connect mydb1 -- -c 'select 1'` reaches the launcher with `["-c", "select 1"]`;
        *   a Rex failure gives one warning, then the launcher is called;
        *   a Rex timeout warning says a block may still open;
        *   `REX_SERVER` unset means the opener is never called;
        *   `--pause-on-error` with a failing launcher waits for one line on stdin, then exits with the launcher's code (77 in the test);
        *   an empty config makes the picker flow print the empty-list message and exit 0.

#### 48. `test/integration/connect_test.go` (Create)

*   **Type / Scope:** end-to-end test, build tag `integration`.
*   **Proposed Changes:**
    *   **Setup:**
        *   It builds `./cmd/dbx` into `t.TempDir()`.
        *   It writes a config pointing at the local Vault, using `VAULT_ADDR` from `mise.toml` and `VAULT_TOKEN` from `mise.local.toml`.
        *   It seeds a secret over HTTP.
        *   It sets `XDG_STATE_HOME` to a temporary directory, so the log file is in a known place.
        *   It puts fake `psql` and `clickhouse-client` scripts first on PATH. Each writes its argv and environment to a file and exits 0.
    *   **Run:** `dbx connect` for each family.
    *   **Checks:**
        *   the password is in the environment file, but not in argv or the log file;
        *   an exported stale `PGPASSWORD`, `PGSSLMODE`, and `VAULT_TOKEN` didn't reach the client.
    *   It's skipped with a message when `VAULT_ADDR` isn't reachable.

#### 49. `docs/config.example.toml` (Create)

*   **Type / Scope:** documentation.
*   **Proposed Changes:** the example config from the Technical Plan, with a comment on every key giving its type, default, and allowed values. The `[log]` and `[rex]` tables are included with their defaults. It loads cleanly, because the config tests load it as a fixture.

#### 50. `README.md` (Modify)

*   **Type / Scope:** documentation.
*   **Proposed Changes:**
    *   **Status line:** replace "in the design stage".
    *   **User sections to add:**
        *   install: `go install github.com/lsxliron/dbx/cmd/dbx@latest`;
        *   quick start;
        *   config file location and lookup order;
        *   the reference grammar;
        *   each command, including that `list --json` is unstable;
        *   Rex integration and its environment limit;
        *   the log file and what it records;
        *   exit codes, including 1.
    *   **"Security notes" section:**
        *   what the threat model covers;
        *   `psql`'s child processes inherit `PGPASSWORD`;
        *   `~/.pgpass` still applies when `password` is omitted;
        *   all `PG*` and `CLICKHOUSE_*` variables are removed, so settings such as `PGSSLROOTCERT` go in `params`;
        *   the honoured `VAULT_*` variables;
        *   the ClickHouse `config.xml` caveat;
        *   old ClickHouse clients aren't supported;
        *   the Rex restore-state exception and the result of its test.
    *   **Development section:** add the new `mise` tasks.

#### 51. `mise.toml` (Modify)

*   **Type / Scope:** build configuration.
*   **Proposed Changes:**
    *   Add tasks:
        *   `build` (`go build ./cmd/dbx`, which writes `./dbx`);
        *   `test` (`go test ./...`);
        *   `test:race` (`go test -race ./...`);
        *   `cover` (`go test -coverprofile=cover.out ./... && go tool cover -func=cover.out`);
        *   `test:integration` (`go test -tags integration ./test/integration/...`). It has no `depends` on `start_vault`, because that task fails when the container already exists. Its description says to run `start_vault` first.
        *   `lint` (`test -z "$(gofmt -l .)" && go vet ./...`).
    *   The existing `[env]` and `start_vault` stay. Every task needs `VAULT_TOKEN` set (from `mise.local.toml`), as the README says.

#### 52. `.gitignore` (Modify)

*   **Type / Scope:** repository configuration.
*   **Proposed Changes:** add `/dbx` (the built binary) and `cover.out`.

#### 53. `docs/designs/dbx-design.md` (Modify, at approval)

*   **Type / Scope:** design document.
*   **Proposed Changes:** set Status to Approved once the review is accepted.

### Verification Plan

*   **Compilation/Build:** `mise run build` produces `./dbx`.
*   **Unit Tests:** `mise run test`; `mise run test:race` before release.
*   **Static Analysis & Linting:** `mise run lint`.
*   **Test Coverage Requirement:** `mise run cover` shows 80% or more statement coverage for `internal/config`, `internal/launch`, `internal/ref`, `internal/secret`, `internal/problem`, `backend/*`, and `store/*`. There's no target for `internal/picker` and `internal/ui` beyond the listed tests.
*   **E2E/Integration:** `mise run start_vault` (once), then `mise run test:integration` (file 48).
*   **Manual checks before release:**
    *   `dbx connect` to a real PostgreSQL. `ps eww <psql pid>` from a second user shows nothing; from the same user it shows `PGPASSWORD`, as documented.
    *   `dbx connect` to a real ClickHouse with a current client. Verify `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD`, and whether `~/.clickhouse-client/config.xml` overrides them. These are the ClickHouse release gates.
    *   **Inside Rex with `openInNewBlock = true`:**
        *   a block opens and connects;
        *   a variable exported in `~/.zshrc` reaches the block;
        *   a failure in the block waits for Enter;
        *   with the Rex server stopped, there's one warning and then an in-place connect.
    *   In Ghostty or iTerm: no Rex call, no warning.
    *   **The Rex restore-state test:** restart Rex with a dbx-launched `psql` block open, then inspect Rex's program-resume records for `PGPASSWORD`. Required, but it doesn't block the release; the result goes in the README.
