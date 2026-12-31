# dbx

dbx connects you to databases by alias. You list your databases in a config file that holds no passwords. `dbx connect <alias>` reads the credentials from a secret store (Vault or `pass`) and opens the database's own client (`psql`, `clickhouse-client` or `mongosh`).

Running dbx without parameters launches an interactive TUI

## Install

```sh
go install github.com/lsxliron/dbx/cmd/dbx@latest
```

dbx runs the clients you already have: `psql` for PostgreSQL, `clickhouse-client` (or `clickhouse client`) for ClickHouse, and `mongosh` for MongoDB.

## Quick start

1. Generate a sample config file `dbx config generate > ~/.config/dbx/config.toml` and edit it.
2. Check it: `dbx config check`.
3. Log in to Vault if you use it: `vault login` (or export `VAULT_TOKEN`).
4. Connect: `dbx connect local`, or run `dbx` to pick a connection.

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

### MongoDB

A MongoDB entry takes the connection string as `url`, instead of `hosts` and `params`:

```toml
[db.orders]
family = "mongodb"
url = "mongodb://db1:27017,db2:27017/orders?replicaSet=rs0&authSource=admin"
username = "myVault://db/orders#username"
password = "myVault://db/orders#password"

[db.atlas]
family = "mongodb"
url = "mongodb+srv://cluster0.example.net/?retryWrites=true"
database = "app"                  # when url names no database; left out: "test"
username = "app"
password = "myVault://db/atlas#password"
```

- `url` starts with `mongodb://` (one or more `host[:port]`, IPv6 in brackets) or `mongodb+srv://` (one DNS host name, not an IP address, and no port). Options go after `?`, as mongosh documents them.
- `url` never holds a username or password: dbx rejects `mongodb://user:pass@host`, and options whose value is a secret (`tlsCertificateKeyFilePassword`, `sslPEMKeyPassword`, `proxyPassword`, an `AWS_SESSION_TOKEN` in `authMechanismProperties`).
- Set both `username` and `password`, or neither: mongosh can't ask for a password when dbx starts it.
- Arguments after `--`, such as `dbx connect orders -- --quiet`, are mongosh options. dbx connects for you, so don't pass a connection string.

dbx checks key names exactly, including case, and suggests the nearest valid key for a typo. A `params` name can't be empty or contain whitespace, `=` or NUL, so it can't add another setting to the connection. `dbx config check` lists every problem at once.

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

- Paths are relative to the file that lists them; `~/` and globs work, for example `~/.config/dbx/conf.d/*.toml`. Only what you write in the import is glob syntax: a folder name such as `[team]` in the path of the importing file or your home folder is taken literally. A glob's matches are read in name order, and it never matches the file it is written in. Imported files can import others; an import cycle is an error.
- Imported files hold `[db.*]`, `[secretStore.*]` and `[imports]`; `[log]` and `[rex]` belong in the main file.
- Each alias and store name may be defined once across all files. A duplicate, a missing file or an import cycle is an error, and the message names the file. A glob that matches nothing is only a warning.
- `dbx info <alias>` shows which file an entry is in, and `dbx config show` prints every file.

### References

A `username` or `password` that contains `://` is a reference to a secret store:

- **Vault:** `<store>://<path>#<field>`, for example `myVault://db/mydb1#password`. The field is required. dbx detects whether the mount is KV version 1 or 2, unless `kvVersion` is set.
- **pass:** `<store>://<path>`, for example `myPass://work/clickhouse/analytics`. dbx uses the first line of the entry.

`<store>` is the name of a `[secretStore.<name>]` table. The path can't be empty, start or end with `/`, or contain empty, `.` or `..` segments or `#`. No whitespace is trimmed. A `password` must be a reference; a `username` can also be plain text.

## Commands

- `dbx`: pick a connection interactively. The header shows dbx's version: the tag for a build of a tagged commit, such as `v0.1.0`, otherwise `dev` and the commit, such as `dev 942bcd2`. It fills the terminal, with each entry's name, family, database and tags in a bordered box that takes the full width and height, and the keyboard shortcuts on the bottom line. Keys: `j` down, `k` up, `/` search, `y` view config, Enter connect, Tab secret stores, `q` quit. Tab switches between the databases and a page listing the secret stores (name and kind), with the same filtering and `y` config view. `y` opens a read-only popup (half the screen wide, three quarters high) with the selected entry's `[db.<alias>]` table, with TOML syntax highlighting. Long lines wrap; `j`/`k`, PgUp/PgDn and `g`/`G` scroll it, and Esc, `q` or `y` close it. The table is re-encoded from the parsed file, so comments aren't shown. The search box filters live as you type, on name, family, database, tags, hosts and secret store name, ignoring case; every word must match. While typing, the arrow keys move, Ctrl-W deletes a word, Enter keeps the filter and returns to the list, and Esc clears the search. Esc in the list also clears an applied filter. It needs a terminal.
- `dbx connect <alias> [--here] [--dry-run] [-- <client args>]`: connect. Arguments after `--` go to the client, for example `dbx connect mydb1 -- -c 'select 1'`. `--dry-run` shows the client, its arguments, and the variables dbx would set, with references in place of secrets; it reads no secret and runs nothing.
- `dbx list [--tag <t>]... [--json]`: list the connections. `--tag` keeps entries with any of the given tags. **`--json` is unstable:** its shape (`schemaVersion` 0, `"unstable": true`) may change. It never includes usernames or references.
- `dbx info <alias>`: show an entry, its references and their stores. It doesn't contact a store.
- `dbx config show`: print the config path and contents, with every non-reference `password` value shown as `[redacted]`. The contents are re-encoded, so comments and key order aren't kept. A file that doesn't parse shows only the error's line and column.
- `dbx config check`: validate the config and list every error and warning.
- `dbx config generate`: print a sample config to stdout: one PostgreSQL database (`local`, on `localhost:5432`), a MongoDB one commented out (`mongo`), and every other setting commented out with an example value and a comment saying what it does. It reads no config file. Start a config with `dbx config generate > ~/.config/dbx/config.toml`.

Global flags: `--config <file>`, `--verbose` (debug messages).

## Vault

- **Token:** `VAULT_TOKEN`, else the token from `vault login` (the configured token helper, or `~/.vault-token`). If that saved token was issued for a different `VAULT_ADDR` than the store's address, dbx refuses it rather than send it to the wrong server. It also refuses when `VAULT_ADDR` is set but isn't an `http://` or `https://` URL, since it can't tell which server the token is for.
- **Several servers:** Vault stores may use different servers. dbx has one Vault token and sends it to whichever store an entry uses, so make sure the token you're logged in with is for that store's server. `dbx config check` warns when stores use more than one server; a token saved by `vault login` is still refused when `VAULT_ADDR` names a different server than the store's.

Everything dbx prints, on stdout and stderr, is also appended to a log file: `[log] file`, else `$XDG_STATE_HOME/dbx.log`, else `~/.local/state/dbx.log`. Each line is `<RFC 3339 time> <stdout|stderr> <text>`, without colours. The file gets the same level as the terminal (`[log] level`, or debug with `--verbose`). It isn't rotated. The picker and the client's own output aren't recorded. If the file can't be written, dbx warns once and carries on.

## Security notes

- **ClickHouse client config:** `clickhouse-client` uses the `CLICKHOUSE_USER` and `CLICKHOUSE_PASSWORD` dbx sets only when its own config has no `user`, `password` or `ssh_key_file`. A `connections_credentials` entry named after the host does the same. Such a config file wins, so you'd connect as someone else or fail to log in. dbx can't override it without putting the password in the command line, so before starting the client it prints a warning naming the file and the setting, for example `dbx: warning: /Users/you/.clickhouse-client/config.xml sets password; clickhouse-client uses it instead of the password dbx provides`. Remove the setting, or start the client yourself. dbx checks the file the client will load: `--config-file`/`-C` if you pass one after `--`, else the first of `./clickhouse-client.*`, `$XDG_CONFIG_HOME/clickhouse/config.*` (`~/.config/clickhouse/`), `~/.clickhouse-client/config.*` and `/etc/clickhouse-client/config.*`, plus the files in its `config.d/` and `conf.d/` folders.
- **`~/.pgpass`:** `psql` uses `PGPASSWORD` when dbx sets it; for an entry without a `password`, `~/.pgpass` still applies.
- **mongosh:** mongosh can't read a password from its environment, and its own ways to take one put it on the command line. So dbx runs `mongosh --nodb --norc --shell --eval '<script>'`. The script is the same for every entry and holds no values: it reads the URL, username and password from `DBX_MONGO_URL`, `DBX_MONGO_USER` and `DBX_MONGO_PASSWORD`, connects, and removes those variables, so programs you start from the shell don't get them. As with `PGPASSWORD`, the password stays in the process's initial environment, which only you and root can read.
- **`~/.mongoshrc.js`:** mongosh skips it when started with `--eval`, so dbx's script loads it once connected: your prompt and helpers work as usual. An error in it is printed and the shell still starts. The file runs with your connection open and can change it, as it can in plain mongosh.

## Exit codes

These apply until dbx starts the client. After that, the exit code is the client's.

| Code | Meaning                                       |
| ---: | --------------------------------------------- |
|    0 | Success                                       |
|    1 | Internal error (a bug)                        |
|   64 | Usage error                                   |
|   65 | Secret not found (path, pass entry, or field) |
|   66 | No config file                                |
|   67 | Unknown alias                                 |
|   69 | Secret store unreachable                      |
|   71 | The client couldn't be started                |
|   72 | The client isn't on `PATH`                    |
|   77 | Secret store authentication failed            |
|   78 | Config error                                  |
|  130 | Cancelled                                     |

## Development setup

### Prerequisites

- [mise](https://mise.jdx.dev): installs the Go toolchain and runs the project tasks.
- Docker: runs a local Vault dev server.
- Optional, for testing database connections: `psql`, `clickhouse-client` and `mongosh`.
- Optional, for testing the `pass` store: `pass` and GnuPG.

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
