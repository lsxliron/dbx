# dbx

dbx connects you to databases by alias. You list your databases in a config file that holds no passwords. `dbx connect <alias>` reads the credentials from a secret store (Vault or `pass`) and opens the database's own client (`psql` or `clickhouse-client`).

dbx is in the design stage. The approved RFC is [docs/designs/dbx.md](docs/designs/dbx.md).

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

### 6. Build

```sh
mise run build
```

This builds the `./cmd/cli` package into `./dbx`. There's no Go code yet, so the build fails until `cmd/cli` exists.
