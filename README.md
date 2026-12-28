# dbx

dbx connects you to databases by alias. You list your databases in a config file that holds no passwords. `dbx connect <alias>` reads the credentials from a secret store (Vault or `pass`) and opens the database's own client (`psql` or `clickhouse-client`).

Status: first implementation, for personal use. It follows the design in [docs/designs/dbx-design.md](docs/designs/dbx-design.md) (RFC: [docs/designs/dbx.md](docs/designs/dbx.md)). The ClickHouse backend's release checks (see [Security notes](#security-notes)) haven't been run against a real server yet.

## Install

```sh
go install github.com/lsxliron/dbx/cmd/dbx@latest
```

dbx runs the clients you already have: `psql` for PostgreSQL, and `clickhouse-client` (or `clickhouse client`) for ClickHouse.

## Quick start

1. Copy [docs/config.example.toml](docs/config.example.toml) to `~/.config/dbx/config.toml` and edit it.
2. Check it: `dbx config check`.
3. Log in to Vault if you use it: `vault login` (or export `VAULT_TOKEN`).
4. Connect: `dbx connect mydb1`, or run `dbx` to pick a connection.

## Config file

dbx uses the first of these that applies:

1. `--config <file>`. A missing file is an error (exit 66).
2. `$DBX_CONFIG_HOME/config.toml`, when `DBX_CONFIG_HOME` is set and not empty. It must be an absolute path (exit 78 otherwise). A missing file is an error (exit 66).
3. `$XDG_CONFIG_HOME/dbx/config.toml`, when `XDG_CONFIG_HOME` is set to an absolute path. A missing file falls through to the next step.
4. `~/.config/dbx/config.toml`. A missing file is an error (exit 66).

The file holds no secrets, so it can be committed or shared. [docs/config.example.toml](docs/config.example.toml) documents every key. In short:

```toml
[secretStore.myVault]
kind = "vault"
url = "http://localhost:1234"     # else VAULT_ADDR
mountPath = "secret"

[secretStore.myPass]
kind = "pass"                     # storeDir, else PASSWORD_STORE_DIR, else ~/.password-store

[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
database = "myPgDatabase"
tags = ["dev"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { sslmode = "disable" }
```

dbx checks key names exactly, including case, and suggests the nearest valid key for a typo. `dbx config check` lists every problem at once.

### Imports

Split the entries across files with `[imports]`. dbx reads every listed file, along with the main one, each time it runs:

```toml
# ~/.config/dbx/config.toml
[imports]
paths = ["dev.toml", "prod.toml", "conf.d/*.toml"]

[secretStore.myVault]
kind = "vault"
mountPath = "secret"
```

```toml
# ~/.config/dbx/prod.toml
[db.orders]
family = "postgres"
hosts = ["orders.prod:5432"]
password = "myVault://db/orders#password"   # a store from another file is fine
```

* Paths are relative to the file that lists them; `~/` and globs work, for example `~/.config/dbx/conf.d/*.toml`. A glob's matches are read in name order, and it never matches the file it is written in. Imported files can import others; an import cycle is an error.
* Imported files hold `[db.*]`, `[secretStore.*]` and `[imports]`; `[log]` and `[rex]` belong in the main file.
* Each alias and store name may be defined once across all files. A duplicate, a missing file or an import cycle is an error, and the message names the file. A glob that matches nothing is only a warning.
* `dbx info <alias>` shows which file an entry is in, and `dbx config show` prints every file.

### References

A `username` or `password` that contains `://` is a reference to a secret store:

* **Vault:** `<store>://<path>#<field>`, for example `myVault://db/mydb1#password`. The field is required. dbx detects whether the mount is KV version 1 or 2, unless `kvVersion` is set.
* **pass:** `<store>://<path>`, for example `myPass://work/clickhouse/analytics`. dbx uses the first line of the entry.

`<store>` is the name of a `[secretStore.<name>]` table. The path can't be empty, start or end with `/`, or contain empty, `.` or `..` segments or `#`. No whitespace is trimmed. A `password` must be a reference; a `username` can also be plain text.

## Commands

* `dbx`: pick a connection interactively. The header shows dbx's version: the tag for a build of a tagged commit, such as `v0.1.0`, otherwise `dev` and the commit, such as `dev 942bcd2`. It fills the terminal, with each entry's name, family, database and tags in a bordered box that takes the full width and height, and the keyboard shortcuts on the bottom line. Keys: `j` down, `k` up, `/` search, `y` view config, Enter connect, Tab secret stores, `q` quit. Tab switches between the databases and a page listing the secret stores (name and kind), with the same filtering and `y` config view. `y` opens a read-only popup (half the screen wide, three quarters high) with the selected entry's `[db.<alias>]` table, with TOML syntax highlighting. Long lines wrap; `j`/`k`, PgUp/PgDn and `g`/`G` scroll it, and Esc, `q` or `y` close it. The table is re-encoded from the parsed file, so comments aren't shown. The search box filters live as you type, on name, family, database, tags, hosts and secret store name, ignoring case; every word must match. While typing, the arrow keys move, Ctrl-W deletes a word, Enter keeps the filter and returns to the list, and Esc clears the search. Esc in the list also clears an applied filter. It needs a terminal.
* `dbx connect <alias> [--here] [--dry-run] [-- <client args>]`: connect. Arguments after `--` go to the client, for example `dbx connect mydb1 -- -c 'select 1'`. `--dry-run` shows the client, its arguments, and the variables dbx would set, with references in place of secrets; it reads no secret and runs nothing.
* `dbx list [--tag <t>]... [--json]`: list the connections. `--tag` keeps entries with any of the given tags. **`--json` is unstable:** its shape (`schemaVersion` 0, `"unstable": true`) may change. It never includes usernames or references.
* `dbx info <alias>`: show an entry, its references and their stores. It doesn't contact a store.
* `dbx config show`: print the config path and contents, with every non-reference `password` value shown as `[redacted]`. The contents are re-encoded, so comments and key order aren't kept. A file that doesn't parse shows only the error's line and column.
* `dbx config check`: validate the config and list every error and warning.

Global flags: `--config <file>`, `--verbose` (debug messages).

## Vault

* **Token:** `VAULT_TOKEN`, else the token from `vault login` (the configured token helper, or `~/.vault-token`). If that saved token was issued for a different `VAULT_ADDR` than the store's address, dbx refuses it rather than send it to the wrong server.
* **One server:** every Vault store must use the same address, because one token is used for all of them.
* **Honoured variables:** `VAULT_ADDR` (when a store has no `url`), `VAULT_TOKEN`, `VAULT_NAMESPACE`, and the TLS settings `VAULT_CACERT`, `VAULT_CAPATH`, `VAULT_CLIENT_CERT`, `VAULT_CLIENT_KEY`, `VAULT_SKIP_VERIFY` and `VAULT_TLS_SERVER_NAME`. They apply to every Vault store. `VAULT_AGENT_ADDR` is ignored.

## Rex

Inside a Rex terminal (`REX_SERVER` is set), with `[rex] openInNewBlock = true`, `dbx connect` opens the connection in a new Rex block by running `rex run`. The new block runs `dbx connect --here`, so the secrets are read there and never pass through Rex. If `rex run` fails or doesn't answer in about 3 seconds, dbx prints one warning and connects in the current terminal; after a timeout, a block may still open. `--here` and `--dry-run` always stay in the current terminal.

The new block starts through your login shell, with your interactive startup files (such as `~/.zshrc`) and the current directory. A variable you exported by hand in the current shell only, such as a one-off `VAULT_TOKEN`, doesn't reach it; the new block then uses the token from `vault login`. If dbx fails in the new block before the client starts, it waits for Enter so you can read the error.

## Log file

Everything dbx prints, on stdout and stderr, is also appended to a log file: `[log] file`, else `$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`. Each line is `<RFC 3339 time> <stdout|stderr> <text>`, without colours. The file gets the same level as the terminal (`[log] level`, or debug with `--verbose`). It isn't rotated. The picker and the client's own output aren't recorded. If the file can't be written, dbx warns once and carries on.

## Exit codes

These apply until dbx starts the client. After that, the exit code is the client's.

| Code | Meaning |
| ---: | --- |
| 0 | Success |
| 1 | Internal error (a bug) |
| 64 | Usage error |
| 65 | Secret not found (path, pass entry, or field) |
| 66 | No config file |
| 67 | Unknown alias |
| 69 | Secret store unreachable |
| 71 | The client couldn't be started |
| 72 | The client isn't on `PATH` |
| 77 | Secret store authentication failed |
| 78 | Config error |
| 130 | Cancelled |

## Security notes

dbx keeps secrets out of the config file, command lines, shell history, files, the log, error messages, and dbx's output. The client gets them only in its environment: `PGUSER`/`PGPASSWORD`, or `CLICKHOUSE_USER`/`CLICKHOUSE_PASSWORD`. dbx replaces itself with the client (`exec`), so no dbx process holds them afterwards.

What that doesn't cover:

* **Child processes:** `psql`'s own child processes (`\!`, a pager) inherit `PGPASSWORD`. A process's environment can also be readable by other processes running as your user, for example through `/proc/<pid>/environ` on Linux.
* **Password files:** with no `password` in an entry, `~/.pgpass` still applies. A password in ClickHouse's `~/.clickhouse-client/config.xml` may take precedence over `CLICKHOUSE_PASSWORD`; this hasn't been verified yet.
* **Removed variables:** before starting the client, dbx removes every inherited `PG*` (PostgreSQL) or `CLICKHOUSE_*` (ClickHouse) variable, and every `VAULT_*` variable. A stale `PGPASSWORD` can't reach the wrong server and the Vault token never reaches the client, but settings such as `PGSSLMODE` or `PGSSLROOTCERT` must go in the entry's `params`, for example `params = { sslmode = "verify-full", sslrootcert = "/path/ca.pem" }`. `PSQLRC`, `PSQL_HISTORY` and `PAGER` are kept.
* **ClickHouse clients:** only current `clickhouse-client` versions, which read `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD`, are supported. Whether they do, and since which version, is still to be verified against a real server.
* **Rex:** Rex can save a block's starting state, possibly including the client's environment, to disk. Rex mode is off by default for this reason. The test of whether Rex's restore state captures `PGPASSWORD` hasn't been run yet.

## Development setup

### Prerequisites

* [mise](https://mise.jdx.dev): installs the Go toolchain and runs the project tasks.
* Docker: runs a local Vault dev server.
* Optional, for testing database connections: `psql` and `clickhouse-client`.
* Optional, for testing the `pass` store: `pass` and GnuPG.

### 1. Install the toolchain

```sh
mise trust
mise install
```

`mise trust` tells mise it may load this repo's config. `mise install` installs the Go version pinned in `mise.toml`.

### 2. Create your local settings

`mise.toml` requires `VAULT_TOKEN`, but the value isn't committed. Create `mise.local.toml` in the repo root (it's listed in `.gitignore`):

```toml
[env]
VAULT_TOKEN = "myroot"
```

Any value works. It becomes the root token of your local Vault dev server. Until this file exists, every `mise run`, `mise exec`, and `mise env` command stops with an error saying `VAULT_TOKEN` is not defined.

mise also sets `VAULT_ADDR=http://localhost:1234`. If mise is activated in your shell, both variables are set whenever you're in the repo. Otherwise, run commands through `mise exec -- <command>`.

### 3. Start Vault

```sh
mise run start_vault
```

This starts the `vault` container in dev mode on port 1234, using your `VAULT_TOKEN` as the root token. Dev mode keeps everything in memory and mounts a KV version 2 secrets engine at `secret/`.

Check that it's up:

```sh
mise exec -- sh -c 'curl -s "$VAULT_ADDR/v1/sys/health"'
```

The command `docker run --name vault` fails if a container named `vault` already exists. To restart from scratch:

```sh
docker rm -f vault
mise run start_vault
```

Removing the container deletes every secret in it.

### 4. Add a test secret

This writes a username and password to `secret/db/mydb1`, so a config can reference them as `myVault://db/mydb1#username` and `myVault://db/mydb1#password`:

```sh
mise exec -- sh -c 'curl -s -X POST \
  -H "X-Vault-Token: $VAULT_TOKEN" \
  -d "{\"data\":{\"username\":\"postgres\",\"password\":\"postgres\"}}" \
  "$VAULT_ADDR/v1/secret/data/db/mydb1"'
```

With the `vault` CLI installed, the same write is `vault kv put -mount=secret db/mydb1 username=postgres password=postgres`.

### 5. Optional: a separate `pass` store

To test the `pass` store without touching your personal one, point `PASSWORD_STORE_DIR` at a test directory. Add it to `mise.local.toml`:

```toml
[env]
VAULT_TOKEN = "myroot"
PASSWORD_STORE_DIR = "{{config_root}}/.dev/password-store"
```

Then initialise it with one of your GPG key IDs and add an entry:

```sh
mise exec -- pass init <your-gpg-key-id>
mise exec -- pass insert work/clickhouse/analytics
```

`.dev/` is listed in `.gitignore`.

### 6. Build and test

```sh
mise run build             # writes ./dbx
mise run test              # unit tests
mise run test:race         # unit tests with the race detector
mise run cover             # coverage by function
mise run lint              # gofmt and go vet
mise run test:integration  # end-to-end test against the local Vault (run start_vault first)
```

Every task needs `VAULT_TOKEN` from `mise.local.toml`. The integration test builds dbx, seeds secrets under `secret/dbx-it/`, and runs `dbx connect` with fake `psql` and `clickhouse-client` scripts; it's skipped when Vault isn't reachable.
