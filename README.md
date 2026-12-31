# dbx

Connect to your databases by name, without typing or storing passwords.

![The dbx picker, listing three databases with their family, database and tags](img/dbx.png)

You list your databases once, in a config file. Instead of a password, each entry says where the password is kept: in HashiCorp Vault or in `pass`. Then `dbx connect mydb1` fetches the credentials and opens the database's own client (`psql`, `clickhouse-client` or `mongosh`), logged in and ready to use.

```console
$ dbx connect mydb1
dbx: connecting to mydb1 (postgres, localhost:5432)...
myPgDatabase=>
```

- **No passwords in your config.** The file is safe to commit or share with your team.
- **No passwords on the command line.** dbx hands them to the client privately, so they never show up in `ps`, your shell history or dbx's output.
- **PostgreSQL, ClickHouse and MongoDB**, with credentials from Vault or `pass`.
- **An interactive picker.** Run `dbx` on its own to search your databases and pick one.

## Install

```sh
go install github.com/lsxliron/dbx/cmd/dbx@latest
```

dbx uses the database clients you already have installed:

| Database   | Client                                          |
| ---------- | ----------------------------------------------- |
| PostgreSQL | `psql`                                          |
| ClickHouse | `clickhouse-client` (or `clickhouse client`)    |
| MongoDB    | `mongosh`                                       |

## Quick start

1. **Create a config file** from the built-in sample, then open it in your editor:

   ```sh
   mkdir -p ~/.config/dbx
   dbx config generate > ~/.config/dbx/config.toml
   ```

   The sample has one PostgreSQL database, `local`, on `localhost:5432`. Every other setting is there too, commented out and explained.

2. **Check it:**

   ```console
   $ dbx config check
   dbx: /Users/you/.config/dbx/config.toml: OK
   ```

3. **Log in to Vault**, if your passwords are there: `vault login`, or set `VAULT_TOKEN`.

4. **Connect:** `dbx connect local`, or run `dbx` and pick it from the list.

## Configuration

### Where dbx looks for its config

dbx uses the first of these that applies:

1. The file given with `--config <file>`.
2. `$DBX_CONFIG_HOME/config.toml`, when `DBX_CONFIG_HOME` is set. It must be an absolute path.
3. `$XDG_CONFIG_HOME/dbx/config.toml`, when `XDG_CONFIG_HOME` is set to an absolute path and the file exists.
4. `~/.config/dbx/config.toml`.

Run `dbx config generate` to see every available setting with an explanation, or read [docs/config.example.toml](docs/config.example.toml).

### A complete example

```toml
# Where passwords are kept.
[secretStore.myVault]
kind = "vault"
url = "http://localhost:8200"   # left out: $VAULT_ADDR
mountPath = "secret"

[secretStore.myPass]
kind = "pass"
storeDir = "~/.password-store"  # left out: $PASSWORD_STORE_DIR, else ~/.password-store

# One [db.<alias>] table per database.
[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
database = "myPgDatabase"
tags = ["dev"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { sslmode = "disable" }

[db.analytics]
family = "clickhouse"
hosts = ["ch.internal:9000"]
tags = ["prod", "reporting"]
username = "readonly"           # a plain username is fine
password = "myPass://work/clickhouse/analytics"

[db.orders]
family = "mongodb"
url = "mongodb://db1:27017,db2:27017/orders?replicaSet=rs0&authSource=admin"
tags = ["prod"]
username = "myVault://db/orders#username"
password = "myVault://db/orders#password"
```

### Database entries

Every entry has a `family`, which is `postgres`, `clickhouse` or `mongodb`, and can have:

- `username`: plain text, or a reference to a secret store.
- `password`: always a reference to a secret store, never the password itself. Leave it out if the database needs no password.
- `tags`: labels for your own use. The picker shows and searches them, and `dbx list --tag` filters on them.

**PostgreSQL and ClickHouse** entries list their servers in `hosts`, such as `"db.example.com"`, `"db.example.com:5433"` or `"[::1]:5432"`. You can add a `database`, and client settings in `params` (for psql, libpq's names such as `sslmode` or `connect_timeout`).

- PostgreSQL tries each host in turn. The default port is 5432.
- ClickHouse uses only the first host, and `dbx config check` warns if you list more.

**MongoDB** entries take the whole connection string as `url` instead of `hosts` and `params`:

```toml
[db.atlas]
family = "mongodb"
url = "mongodb+srv://cluster0.example.net/?retryWrites=true"
database = "app"                # only when url names no database; left out: "test"
username = "app"
password = "myVault://db/atlas#password"
```

- Use `mongodb://host1:27017,host2:27017/...` for a list of servers, or `mongodb+srv://name` for a DNS name that lists them, as MongoDB Atlas gives you. Put options after `?`, as mongosh documents them.
- Never put a username or password in `url`. dbx refuses `mongodb://user:pass@host`, and options that hold secrets, such as `tlsCertificateKeyFilePassword` or `proxyPassword`.
- Set both `username` and `password`, or neither: mongosh can't ask you for a password when dbx starts it.

dbx checks every key name, including its case, and suggests a fix for a typo: see [`dbx config check`](#dbx-config-check).

### Secret stores and references

A `username` or `password` that contains `://` is a **reference**: it tells dbx where to read the value. The part before `://` is the name of a `[secretStore.<name>]` table.

| Store | Reference                  | Example                             | What dbx reads           |
| ----- | -------------------------- | ----------------------------------- | ------------------------ |
| Vault | `<store>://<path>#<field>` | `myVault://db/mydb1#password`       | that field of the secret |
| pass  | `<store>://<path>`         | `myPass://work/clickhouse/analytics` | the entry's first line   |

For Vault, dbx detects whether the KV engine is version 1 or 2; set `kvVersion` to skip the check.

### Splitting the config into several files

List more files in `[imports]`, for example one per environment:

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

- Paths are relative to the file that lists them. `~/` and globs such as `conf.d/*.toml` work.
- Imported files can hold databases, secret stores and more imports. `[log]` and `[rex]` settings belong in the main file.
- Each alias and store name can be defined only once across all files. dbx reports a duplicate, a missing file or an import loop, and names the file. A glob that matches nothing is only a warning.

## Commands

### `dbx`

On its own, `dbx` opens the picker (shown at the top of this page), a full-screen list of your databases with the keys at the bottom.

| Key        | Action                                                          |
| ---------- | --------------------------------------------------------------- |
| `j` / `k`  | Move down / up (the arrow keys work too)                        |
| `/`        | Filter by name, family, database, tags, hosts or secret store    |
| Enter      | Connect to the selected database                                |
| `y`        | Show the selected entry's config                                |
| Tab        | Switch between the databases and the secret stores              |
| Esc        | Clear the filter                                                |
| `q`        | Quit                                                            |

The filter ignores case and matches as you type. Every word you type must match, so `prod mongo` finds production MongoDB databases. While typing, Enter keeps the filter and Esc clears it. The header shows dbx's version.

### `dbx connect`

Connects to a database by its alias:

```console
$ dbx connect mydb1
dbx: connecting to mydb1 (postgres, localhost:5432)...
```

Arguments after `--` go to the client:

```sh
dbx connect mydb1 -- -c 'select count(*) from users'
dbx connect orders -- --quiet
```

Add `--dry-run` to see what dbx would run, without reading any secret or running anything. References show where each secret would come from:

```console
$ dbx connect --dry-run analytics
dry run: nothing is resolved or run
binaries  clickhouse-client, clickhouse client (first found on PATH)
argv      clickhouse-client --host ch.internal --port 9000
set       CLICKHOUSE_PASSWORD=<myPass://work/clickhouse/analytics> CLICKHOUSE_USER=readonly
remove    CLICKHOUSE_* VAULT_*
```

Inside the Rex terminal, dbx can open the connection in a new Rex block: set `openInNewBlock = true` under `[rex]`. Use `--here` to connect in the current terminal anyway.

### `dbx list`

Lists your databases:

```console
$ dbx list
ALIAS      FAMILY      HOSTS              DATABASE      TAGS
analytics  clickhouse  ch.internal:9000                 prod,reporting
mydb1      postgres    localhost:5432 +1  myPgDatabase  dev
orders     mongodb     db1:27017 +1       orders        prod
```

`--tag` keeps the entries with any of the tags you give:

```console
$ dbx list --tag prod
ALIAS      FAMILY      HOSTS              DATABASE      TAGS
analytics  clickhouse  ch.internal:9000                 prod,reporting
orders     mongodb     db1:27017 +1       orders        prod
```

`--json` prints the list as JSON for scripts. Its format may still change, and it never includes usernames or references.

### `dbx info`

Shows one entry and where its credentials come from. It doesn't contact any secret store:

```console
$ dbx info mydb1
alias     mydb1
family    postgres
hosts     localhost:5432, localhost:5433
database  myPgDatabase
tags      dev
params    sslmode="disable"
username  myVault://db/mydb1#username (store myVault, vault, http://localhost:8200)
password  myVault://db/mydb1#password (store myVault, vault, http://localhost:8200)
config    /Users/you/.config/dbx/config.toml
```

### `dbx config check`

Checks the config and lists every problem at once:

```console
$ dbx config check
dbx: /Users/you/.config/dbx/config.toml: db.broken.family: unknown family "mysql"; one of: clickhouse, mongodb, postgres
dbx: /Users/you/.config/dbx/config.toml: db.analytics.host: unknown key "host"; did you mean "hosts"?
dbx: /Users/you/.config/dbx/config.toml: db.analytics.password: refers to a secret store that isn't defined; defined stores: myPass, myVault
```

When everything is fine, it prints `OK`.

### `dbx config show`

Prints the config, including imported files. A password typed into the file by mistake is hidden:

```console
$ dbx config show
# /Users/you/.config/dbx/config.toml
[db]
  [db.mydb1]
    family = "postgres"
    hosts = ["localhost:5432"]
    password = "[redacted]"
    username = "postgres"
  [db.orders]
    family = "mongodb"
    url = "mongodb://[redacted]@db1:27017/orders"
```

dbx reads and re-writes the file to show it, so comments and the order of keys aren't kept.

### `dbx config generate`

Prints a sample config with every setting explained, ready to save and edit:

```console
$ dbx config generate
# dbx config, from `dbx config generate`.
#
# Save it as ~/.config/dbx/config.toml (or $DBX_CONFIG_HOME/config.toml),
# edit it, then run `dbx config check`.
...
[db.local]
# The database family: "postgres", "clickhouse" or "mongodb".
family = "postgres"
# The server, as "host", "host:port", "[ipv6]" or "[ipv6]:port". List more
# than one and PostgreSQL tries them in order. Without a port: 5432.
hosts = ["localhost:5432"]
...
```

### Options for every command

- `--config <file>`: use this config file.
- `--verbose`: print debug messages.

## Using Vault

dbx uses your normal Vault login: `VAULT_TOKEN` if it's set, otherwise the token saved by `vault login`.

- dbx won't send a saved token to a different server than the one it was issued for. If `VAULT_ADDR` names another server than your store's `url`, dbx refuses the saved token rather than send it to the wrong place.
- Your secret stores can be on different Vault servers. dbx sends the same token to each one, so make sure you're logged in to the server of the database you connect to. `dbx config check` reminds you when your stores use more than one server.

## How dbx keeps your passwords safe

- dbx passes the password to the client in its environment, never as a command-line argument. Other users on the machine can't see it, and it doesn't appear in `ps`.
- Before starting the client, dbx removes any database variables already set in your shell, such as an old `PGPASSWORD`, so they can't send you to the wrong server. Your Vault token is removed too, so the client never sees it.
- dbx never prints a password, in its output, its log or its error messages.

Some things to know about each client:

- **psql:** for an entry without a `password`, psql can still use your `~/.pgpass` file.
- **clickhouse-client:** if its own config file sets a `user`, `password` or `ssh_key_file`, that wins over what dbx passes, and you'd log in as someone else. dbx warns you before connecting and names the file and setting.
- **mongosh:** mongosh can't take a password from its environment, so dbx starts it with a small fixed script. The script reads the connection details from `DBX_MONGO_URL`, `DBX_MONGO_USER` and `DBX_MONGO_PASSWORD`, connects, and clears those variables, so programs you start from the shell don't get them. It then loads your `~/.mongoshrc.js`, so your prompt and helpers work as usual.

## Exit codes

If something goes wrong before the client starts, dbx exits with one of these codes. Once the client is running, the exit code is the client's.

| Code | Meaning                                     |
| ---: | ------------------------------------------- |
|    0 | Success                                     |
|    1 | Internal error (a bug)                      |
|   64 | Wrong command or option                     |
|   65 | Secret not found (path, pass entry or field) |
|   66 | No config file                              |
|   67 | Unknown alias                               |
|   69 | Secret store unreachable                    |
|   71 | The client couldn't be started              |
|   72 | The client isn't installed or isn't on `PATH` |
|   77 | Secret store login failed                   |
|   78 | Config error                                |
|  130 | Cancelled                                   |

## Development

### Prerequisites

- [mise](https://mise.jdx.dev): installs the Go toolchain and runs the project tasks.
- Docker: runs a local Vault dev server.
- Optional, for trying real connections: `psql`, `clickhouse-client` and `mongosh`.
- Optional, for testing the `pass` store: `pass` and GnuPG.

### 1. Install the toolchain

```sh
mise trust
mise install
```

`mise trust` lets mise load this repo's config, and `mise install` installs the Go version pinned in `mise.toml`.

### 2. Create your local settings

The project tasks need `VAULT_TOKEN`, which isn't committed. Create `mise.local.toml` in the repo root (it's in `.gitignore`):

```toml
[env]
VAULT_TOKEN = "myroot"
```

Any value works: it becomes the root token of your local Vault dev server. Until this file exists, every `mise run`, `mise exec` and `mise env` command fails with an error that `VAULT_TOKEN` isn't defined.

mise also sets `VAULT_ADDR=http://localhost:1234`. If mise is activated in your shell, both variables are set whenever you're in the repo. Otherwise, run commands through `mise exec -- <command>`.

### 3. Start Vault

```sh
mise run start_vault
```

This starts a `vault` container in dev mode on port 1234, with your `VAULT_TOKEN` as the root token. Dev mode keeps everything in memory and has a KV version 2 engine at `secret/`. Check that it's up:

```sh
mise exec -- sh -c 'curl -s "$VAULT_ADDR/v1/sys/health"'
```

To start again from scratch (this deletes every secret in it):

```sh
docker rm -f vault
mise run start_vault
```

### 4. Add a test secret

This saves a username and password at `secret/db/mydb1`, which a config can use as `myVault://db/mydb1#username` and `myVault://db/mydb1#password`:

```sh
mise exec -- sh -c 'curl -s -X POST \
  -H "X-Vault-Token: $VAULT_TOKEN" \
  -d "{\"data\":{\"username\":\"postgres\",\"password\":\"postgres\"}}" \
  "$VAULT_ADDR/v1/secret/data/db/mydb1"'
```

With the `vault` CLI, the same is `vault kv put -mount=secret db/mydb1 username=postgres password=postgres`.

### 5. Optional: a separate `pass` store

To test `pass` without touching your own store, add a test folder to `mise.local.toml`:

```toml
[env]
VAULT_TOKEN = "myroot"
PASSWORD_STORE_DIR = "{{config_root}}/.dev/password-store"
```

Then set it up with one of your GPG key IDs and add an entry:

```sh
mise exec -- pass init <your-gpg-key-id>
mise exec -- pass insert work/clickhouse/analytics
```

`.dev/` is in `.gitignore`.

### 6. Build and test

```sh
mise run build             # writes ./dbx
mise run test              # unit tests
mise run test:race         # unit tests with the race detector
mise run cover             # coverage by function
mise run lint              # gofmt and go vet
mise run test:integration  # end-to-end test against the local Vault (start it first)
```

The integration test builds dbx, saves test secrets under `secret/dbx-it/`, and runs `dbx connect` with fake `psql` and `clickhouse-client` scripts. It's skipped when Vault isn't running.
