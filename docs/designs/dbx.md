# dbx: connect to databases by alias, with credentials pulled from secret stores

* **Author:** lsxliron
* **Date:** 2026-12-23 (first draft 2026-12-22; revised after the second review)
* **Status:** Approved by the team, with one amendment made after approval (see [Amendment 1](#amendment-1-2026-12-23-dbx-opens-rex-blocks-itself)).

## Overview

dbx is a command-line tool written in Go, for a single developer on their own machine. The developer keeps a TOML file that lists the databases they use. Each entry has a short alias, the hosts, the database family, and references to where the username and password live in a secret store. The file holds no passwords.

When the developer runs `dbx connect <alias>`, dbx reads the credentials from the secret store. It then replaces itself with the database's own client (`psql` or `clickhouse-client`), with the credentials already supplied. The developer works in that client as usual.

First-version scope:

* **Commands:**
  * `dbx list`
  * `dbx info <alias>`
  * `dbx connect <alias>`
  * `dbx` with no arguments, which opens an interactive picker
* **Database families:** PostgreSQL and ClickHouse.
* **Secret stores:** HashiCorp Vault (KV) and `pass`.
* **Output:** `list` and `info` are formatted with lipgloss. The picker uses bubbletea.
* **Later, a Rex front end:** typing `dbx` in Rex shows a picker, and choosing an entry opens a new Rex block that runs `dbx connect <alias>`. A native Rex picker block depends on a Rex feature that doesn't exist yet (see Analysis). Until then, dbx's own picker runs in an ordinary shell block.

Key Decisions is the single source for rules. Other sections refer to it.

### Terms

* **Launch plan:** dbx's internal description of what to run: the client binary, its arguments, and the environment. Before secrets are read, it holds only secret *references*.
* **Reference:** a string such as `myVault://db/mydb1#password` that says where a secret lives, not what it is.
* **Rex:** the terminal multiplexer dbx should later integrate with (by Superlogical).
* **Block:** a pane in Rex, such as a terminal or a file browser. Each block has a type, called its flavor.
* **Program-resume records:** Rex's saved notes on how to restart a program after Rex itself restarts. Programs can report them with the OSC 7577 escape sequence. Rex can also detect them through trust rules in the user's Rex config, `init.lua`.

### Example config

```toml
[secretStore.myVault]
kind = "vault"
mountPath = "secret"
url = "http://localhost:1234"
# kvVersion = 2                        # optional; otherwise detected

[secretStore.myPass]
kind = "pass"
# storeDir = "~/.password-store"       # optional; overrides PASSWORD_STORE_DIR

[db.mydb1]
family = "postgres"
hosts = ["localhost:5432", "localhost:5433"]
tags = ["dev", "test"]
username = "myVault://db/mydb1#username"
password = "myVault://db/mydb1#password"
params = { sslmode = "disable" }       # in the client's own vocabulary, not translated
database = "myPgDatabase"

[db.analytics]
family = "clickhouse"
hosts = ["ch.internal:9000"]
username = "readonly"                  # a plain value: usernames may be written directly
password = "myPass://work/clickhouse/analytics"

[db.localdev]
family = "postgres"
hosts = ["localhost:5432"]
username = "postgres"                  # no password: PostgreSQL "trust" auth in pg_hba.conf
```

On KV version 2, `myVault://db/mydb1#password` reads `GET /v1/secret/data/db/mydb1` and returns `data.data.password`.

## Analysis

### Review history

* **First review (2026-12-22):** seven lenses. It found 5 blocking issues. All were later settled by author decisions:
  * process model;
  * Vault token rules;
  * `params` semantics, which still needs the per-family table;
  * credential schema;
  * multi-host.
* **Second review (2026-12-23):** seven lenses on this brief. It found 2 blocking issues, 11 major, and about 20 minor. None calls for reversing a decision; the problems sit at the edges of decided items. The findings follow, and each proposed fix is listed in Key Decisions under "Proposed after the second review."

### Does this need to exist?

For one database, a five-line shell function does the job: `PGPASSWORD=$(vault kv get -field=password secret/x) psql -h ...`. dbx earns its place through what a shell function lacks:

* one validated config across database families and secret stores;
* a list with tags;
* a picker;
* a point where Rex can attach.

If the config never grows past a handful of entries, aliases in `~/.zshrc` are the cheaper choice.

### Threat model

"Passwords are never passed as plaintext" can't be met literally, because the client has to hold the password to log in. The requirement is restated:

* The password never appears in:
  * the config file;
  * command-line arguments;
  * shell history;
  * `info`, `list`, or `--dry-run` output;
  * any error message.
* Other non-root users on the machine can't read the password. Root and `sudo` can.
* Processes running as the same user are trusted. They could read `pass` or the Vault token directly anyway.

Consequences to accept and document:

* **Child processes inherit the password.** `PGPASSWORD` stays in `psql`'s environment and passes to anything `psql` starts: a `\!` shell, the pager, `\o |command`.
* **Your own processes can read it.** On macOS that's `ps eww <pid>`; on Linux, `/proc/<pid>/environ`. Default `ps` output shows arguments only.
* **A username passed as `-U` appears in `ps`.** See the proposed fix in Key Decisions.
* **Known unverified exception: Rex restore state.** Rex may save a client's starting environment to disk (see below). Until that's tested, the README should say so.

### Blocking issues from the second review

**B1. Credential variables the shell already exports pass through to the client.**

* `syscall.Exec` doesn't search PATH or remove duplicate environment entries.
* **Duplicates:** if dbx appends `PGPASSWORD=...` to the inherited environment and the shell already exports `PGPASSWORD`, both copies are present. The C library usually returns the first one, which is the stale value.
* **Password sent to the wrong server:** for a password-less entry like `localdev`, a `PGPASSWORD` exported for another server gets sent to this one.
* **Target silently changed:** `PGUSER`, `PGHOST`, `PGDATABASE`, `PGSERVICE`, and `PGPASSFILE` (and `CLICKHOUSE_USER` and `CLICKHOUSE_HOST` on newer clients) change where the client connects. "The client's default user" really means "the OS user unless `PGUSER` is set."
* **Vault token exposed:** an inherited `VAULT_TOKEN` reaches `psql` and its child processes. That token is usually worth more than the database password.

**B2. The per-family table is unwritten, and the backend code depends on it.** See the open questions in Key Decisions for the columns it needs.

### Major issues from the second review

* **M1. The single Vault token can be sent to the wrong server.**
  * Two Vault stores with different `url`s would both receive the same token.
  * `~/.vault-token` belongs to whatever address the `vault` CLI last logged in to, which may differ from the store's `url`.
* **M2. Error messages could echo a pasted password.** A real password containing `://` would be read as a reference to an unknown store, and the error could print part of it.
* **M3. The Vault SDK reads environment defaults that change the stated rules.**
  * With `VAULT_ADDR` unset, `api.DefaultConfig()` uses `https://127.0.0.1:8200` rather than failing.
  * `VAULT_AGENT_ADDR` overrides `VAULT_ADDR`.
  * The SDK also honours `VAULT_NAMESPACE`, the TLS variables (`VAULT_CACERT`, `VAULT_SKIP_VERIFY`, and others), `VAULT_CLIENT_TIMEOUT`, and `VAULT_MAX_RETRIES`.
  * Its default 60-second timeout with retries is too long for an interactive command.
* **M4. Token-helper users get advice that loops.** (Resolved by P5.)
  * With a token helper configured, `vault login` stores the token in the helper, not `~/.vault-token`, so "run `vault login`" doesn't help.
  * The earlier text also disagreed on whether a rejected `VAULT_TOKEN` falls back to the file.
* **M5. `pass` problems that change the order of the connect steps.**
  * `pass show <folder>` prints a tree and exits 0, so a path typo would send the tree's first line as the password.
  * Pinentry needs `pass` to inherit stdin and stderr.
  * Without a fixed order, a user could type a GPG passphrase and only then learn `psql` isn't installed.
  * `syscall.Exec` runs no deferred code, so the picker's terminal restore must finish explicitly before exec.
* **M6. The Rex restore-state risk contradicts "never in a file."** The test stays non-blocking (author decision), so the exception must be documented.
* **M7. `dbx list --json` is now a public contract with no schema.**
  * Rex depends on it, and the two ship separately.
  * The old non-goal "no public format for Rex" disowned it.
  * The block Rex opens may also see a different `DBX_CONFIG_HOME` than the shell that ran `list`.
* **M8. Exit codes clash with the client's codes after exec.**
  * Once dbx has replaced itself, the exit status is the client's.
  * `psql` exits 3 on a script error. `clickhouse-client` exits with its error code modulo 256, so it can produce any value.
  * Picker cancel (130) looks the same as a client killed by Ctrl-C.
* **M9. The secret-store interface is only assumed, but decided behaviour depends on it.** Three behaviours need the core to know more than "the store parses the rest":
  * reading a repeated path once;
  * checking references at config load;
  * classifying store errors into exit codes.

  Future dynamic credentials make reading once a correctness rule. Two separate reads would create two leases with mismatched usernames and passwords.
* **M10. The reference parse rules are underspecified:** whitespace, empty segments, `..` (which could escape the `pass` store directory), `#`, and `#field` on `pass`.
* **M11. Vault KV details are open:** what happens when version detection is denied, non-string field values, deleted secrets, and tokens that can't call `lookup-self`.

### What the Rex API allows today (checked 2026-12-23 against rex 1.0.1, API revision 31)

* **Opening a block that runs a command is public.** Either `rex run [--split right] -- dbx connect <alias>`, or `session.new_split` with the `com.superlogical.terminal.shell` flavor and its `command` option.
* **There is no picker block type.** The available flavors are filesystem, onboarding, shell, and two tunnel types. No way for third parties to add block types was visible.
* **Rex saves environments it is given.** `rex run --env` is documented as "saved with the terminal, not for secrets."
* **Program-resume records can capture a process's starting environment.**
  * For a trusted record, Rex reads the environment the process started with, filtered by the trust rule.
  * If a rule matches `psql` or `clickhouse-client`, the password could land in Rex's restore state.
  * This applies whenever dbx runs inside Rex, today's CLI included.
  * Untested: whether default rules match these clients, and whether trust-rule detection after exec overwrites a record dbx reported itself.
  * If dbx reports its own resume command and Rex restarts with several dbx blocks open, dbx would trigger several Vault reads and pinentry prompts at once.

### Facts the design has to account for

* **Vault KV:**
  * The dev server in `mise.toml` mounts KV version 2 at `secret/`.
  * The SDK helpers `client.KVv2(mount).Get` and `client.KVv1(mount).Get` handle the `/data/` path segment. `KVv2` returns `ErrSecretNotFound` for missing or deleted secrets.
  * Raw `Logical().Read` returns `(nil, nil)` on a 404.
  * Version detection uses `GET sys/internal/ui/mounts/<mount>`, which some policies deny.
* **Vault errors:**
  * An expired token and a missing policy both return 403.
  * `auth/token/lookup-self` tells them apart, except for tokens created with `-no-default-policy`, which can't call it.
* **ClickHouse:**
  * On macOS the binary is often a single `clickhouse` run as `clickhouse client`. That multi-call binary picks its tool from `argv[0]`.
  * The client uses the native protocol on port 9000 (9440 with TLS), not HTTP on 8123.
  * Unverified: whether a password in `~/.clickhouse-client/config.xml` overrides `CLICKHOUSE_PASSWORD`.
  * Unverified: whether current `clickhouse-client` accepts several hosts.
* **PostgreSQL:** `target_session_attrs=primary` needs libpq 14 or later; versions 10–13 only have `read-write`.
* **TOML:**
  * `BurntSushi/toml` supports two-stage decoding (`Primitive`, `PrimitiveDecode`) and reports unknown keys (`MetaData.Undecoded()`).
  * It matches struct fields case-insensitively, so `mountpath` decodes quietly. dbx has to check key spelling itself.
  * "Nearest valid key" suggestions are dbx's own code.
* **Windows:** `syscall.Exec` doesn't exist there.
* **`mise.toml`:**
  * The Vault container listens only on port 1234, so `-p 8200:8200` does nothing.
  * The build target should be `./cmd/cli`.
  * Local tests need `VAULT_TOKEN=myroot`.
  * `docker run --name vault` fails if the container already exists.
  * The `go = "1.27.5"` and `hashicorp/vault:2.2` tags are unverified.

### Trade-offs and inventive options

* **One shared core, but secrets must not cross process boundaries.** Plan first, holding only references, which is safe for `info`, `--dry-run`, and the picker. Read secrets last, inside the process that becomes the client.
* **The password in the client's environment, but children inherit it.**
  * Option for `psql`: set `PSQLRC` to a static file owned by dbx that unsets `PGPASSWORD` (`\setenv PGPASSWORD`) and then includes the user's own `~/.psqlrc`. `psql` reads psqlrc after the first connection, so the password is gone before the user can start a child process. The file never holds a secret.
  * Limits:
    * it takes over `PSQLRC`;
    * `-X` skips it;
    * the starting environment visible to `ps eww` and Rex is unchanged;
    * it needs a check that `psql` reuses the password from memory on `\c` and on reconnect.
  * ClickHouse has no known equivalent.
* **Expiring credentials, but dbx exits on exec.** Vault leases expire by TTL without help. Revoking a lease at session end could use a small detached "reaper" process that waits on the client's process ID, without giving up exec. Not in scope.
* **A client without a password variable**, if one is added later. One option is a 0600 file that is deleted right away, which the client reads through an inherited descriptor (`/dev/fd/3`). Caveats:
  * Go opens files with close-on-exec, so that flag must be cleared.
  * On macOS, `/dev/fd/N` shares the read position; on Linux it doesn't.
* **Shareable config versus personal settings.** A shared file plus a personal override would separate them. Team sharing is out of scope.

### Ideal Final Result

* **Config:** holds only addresses and secret references. A value that looks like a secret is rejected and never echoed.
* **When secrets are read:** at the last moment, once per launch, inside the process that becomes the client, after the binary has been found.
* **Where the password lives:**
  * Only in the client's starting environment.
  * Where the client allows it, removed before the user can start a child process.
  * Variables dbx owns are always set or cleared, never inherited.
  * Beyond the first version: short-lived credentials that expire by TTL.
* **Vault tokens:** go only to the server they belong to, and never reach the client's environment.
* **Delivery:** each family declares how it receives the password and which variables it owns. The core never writes a password to a path, a command line, or an error message.
* **Rex:**
  * Contains no credential code.
  * Only `dbx connect <alias>` and the versioned `dbx list --json` cross into Rex.
  * Rex's restore state holds only the command, never the client's environment. This depends on the OSC 7577 decision.

## Goals vs. Non-Goals

* **In-Scope Goals:**
  * `dbx connect <alias>` for PostgreSQL and ClickHouse, under the process and password rules in Key Decisions.
  * `dbx list`: a formatted table, plain text when output isn't a terminal, with `--tag` filtering and versioned `--json` output.
  * `dbx info <alias>`: shows the entry, its references and store kinds, and which config file it came from. Never contacts a secret store.
  * Bare `dbx`: a bubbletea picker that runs the same connect path as `dbx connect`.
  * Vault KV v1 and v2, and `pass`, under the rules in Key Decisions.
  * Strict config decoding. Errors name the entry and the bad key, suggest the nearest valid key, and never echo a `password` value.
  * Config lookup in the order in Key Decisions. The error lists every path checked.
  * `--dry-run`: prints the launch plan, which holds only references. Never contacts a store.
  * Logging with logrus to stderr and to an audit log file, at a level set in `config.toml` (default `info`). `--verbose` switches to `debug`. At `info`, dbx prints a "connecting" line before reading secrets (P14).
  * Documented exit codes for failures before exec (provisional; see Key Decisions). After exec, the exit status is the client's.
  * A test of whether Rex's restore state captures the password. Required work, but it doesn't block the release.
* **Out-of-Scope Non-Goals:**
  * MySQL and MariaDB.
  * A login flow inside dbx. Vault login is already handled: users run `vault login` (with LDAP, OIDC, or any other method) themselves, and dbx reuses the resulting token (Key Decision 5).
  * Dynamic or expiring Vault credentials. Room is left through a batched store interface that can return lease metadata later.
  * Multiple Vault servers.
  * Old ClickHouse clients that don't read `CLICKHOUSE_PASSWORD`.
  * Team-shared or layered config files.
  * Translating `params` into a common vocabulary.
  * dbx trying hosts itself for clients that accept only one.
  * A built-in SQL client, SSH tunnels, Windows.
  * Runtime plugins.
  * A public launch-plan format. (`list --json` and the exit codes are public; the launch plan is not.)
  * 1Password and other stores. The store interface allows them later.

## Alternatives Weighed

* **Shell functions or aliases per database.** Rejected by author: the goal is one config of aliases, without credentials, that can be listed and browsed.
* **dbx logging in to Vault itself.** Rejected by author: that brings back credential typing. The user runs `vault login`.
* **Running the `vault` CLI instead of the Go SDK.** Rejected by author: it requires the `vault` binary, adds a process per lookup, and means parsing stderr. The SDK module covers token helpers (`api/cliconfig`), namespaces, and TLS.
* **Translating `params` into shared keys.** Rejected by author: the mapping code isn't worth maintaining.
* **MySQL in the first version.** Rejected by author: `MYSQL_PWD` is deprecated as of MySQL 8.0, and its replacement is a temporary option file, which conflicts with "never in a file." It could return through the deleted-file-plus-descriptor approach.
* **Supporting old ClickHouse clients through a version check or a config-file fallback.** Rejected by author.
* **Runtime plugins** (`dbx-<name>` binaries, `go-plugin`, Go's `plugin` package). Rejected by author: they need a versioned protocol and would send the password outside dbx's process.
* **Flat credential fields on the database entry** (`secretPath`, `usernameProperty`, `usernamePath`, and so on). Rejected by author: the core would have to know every store's fields.
* **A nested `[db.<alias>.credentials]` table.** Rejected by author in favor of reference strings.
* **The store kind as the scheme** (`vault://myVault/db/mydb1#password`). Rejected by author in favor of the store name as the scheme. Cost: a reference doesn't show its kind, so `info` displays it.
* **One `pass` entry with `username:` on a later line.** Rejected by author in favor of separate entries. A future `myPass://db#username` form could add it.
* **Per-store token sources** (`tokenFile` or `tokenEnv` per Vault store). Rejected by author: most users have one Vault server.
* **Handing a resolved launch plan, with the password, to Rex.** Rejected in review and confirmed by the author's Rex-boundary decision: Rex saves environments it is given.
* **Each family's own alias and password files** (`pg_service.conf` plus `.pgpass`, ClickHouse connection credentials). Rejected in review: one family each, and secrets on disk.
* **usql.** Rejected in review: it replaces the native clients and keeps credentials in URLs or plaintext.
* **envconsul or `op run`.** Rejected in review as the main tool: no aliases, list, or picker. dbx borrows their reference syntax.

## Key Decisions & Staging for Next Steps

### Decided by the author

1. **Use:** single user. Shared team config is a possible later use, with no design work now.
2. **Database families:** PostgreSQL and ClickHouse. ClickHouse clients too old to read `CLICKHOUSE_PASSWORD` aren't supported or checked; the README says so.
3. **Process model and password delivery:**
   * dbx replaces itself with the client (`syscall.Exec`).
   * The password goes only in the client's environment (`PGPASSWORD`, `CLICKHOUSE_PASSWORD`).
   * It's never put on the command line, never exported in the user's shell, and never written to a file.
   * dbx needs no cleanup code or signal forwarding.
   * Revisit only if a client without a password variable is added.
4. **Extensibility:** database backends are Go packages compiled into dbx, each implementing an interface and registered in a registry. Adding one means adding a package and rebuilding.
5. **Vault access:** through the Go SDK.
   * Address: the store's `url`, then `VAULT_ADDR`, else a config error.
   * Token: `VAULT_TOKEN`, then the configured token helper or `~/.vault-token` through the SDK's `cliconfig.DefaultTokenHelper()` (P5). One token serves all Vault stores.
   * KV version is detected through `sys/internal/ui/mounts/<mount>`, with a `kvVersion` override.
   * `auth/token/lookup-self` tells an expired token from a missing policy.
   * When there's no usable token, dbx fails and says to run `vault login`.

   The author confirmed the single-token rule explicitly and accepted the rest without objection.
6. **Credentials:** reference strings in `username` and `password`, in the form `<store>://<path>[#<field>]`.
   * The scheme is a store's section name: case-sensitive, using TOML bare-key characters (`A-Z a-z 0-9 _ -`).
   * A value containing `://` is a reference. An unknown store name is a config error.
   * Vault: the path is relative to `mountPath`, and `#field` is required.
   * `pass`: the path is the entry name, and dbx reads the first line.
   * `password` is optional, but when set it must be a reference.
   * `username` is optional and may be plain or a reference.
   * A secret referenced twice is read once.
   * dbx parses references by hand, not with `net/url`.
7. **`params`:** passed in each client's own vocabulary, not translated.
8. **Config lookup:** `--config <file>` (P16) > `$DBX_CONFIG_HOME/config.toml` > `$XDG_CONFIG_HOME/dbx/config.toml` > `~/.config/dbx/config.toml`. dbx builds these paths itself, not with `os.UserConfigDir`.
9. **Core design:** the core produces a launch plan; the CLI carries it out.
10. **Rex boundary:**
    * Rex runs `dbx connect <alias>` in a new block and builds its picker from `dbx list --json`.
    * The password never passes through Rex's API.
    * The launch plan stays internal.
11. **Rex restore-state test:** required work, not a release blocker.

### Second-review proposals and their status

Status on 2026-12-23: all proposals are **accepted by the author** except P8, which is deferred. P5 and P14 were accepted with the author's changes. Open sub-points remain under P14.


* **P1 (B1), accepted. Build the client's environment explicitly.**
  * Each backend declares the variables it owns: for PostgreSQL, `PGPASSWORD`, `PGUSER`, `PGHOST`, `PGPORT`, `PGDATABASE`, `PGSERVICE`, `PGPASSFILE`; for ClickHouse, `CLICKHOUSE_PASSWORD`, `CLICKHOUSE_USER`, `CLICKHOUSE_HOST`.
  * dbx starts from its own environment, removes those variables and every `VAULT_*` variable, then adds only what the plan sets.
  * A test asserts there are no duplicates.
  * The binary is found with `exec.LookPath`, treating a match through a relative PATH entry (`exec.ErrDot`) as not found.
  * When `password` is omitted, `~/.pgpass` may still supply one. The README documents this.
* **P2 (M1), accepted. Enforce the single-token rule.**
  * Reject a config whose Vault stores resolve to more than one address.
  * Refuse to send a token from `~/.vault-token` when `VAULT_ADDR` is set and differs from the store's `url`.
  * Optionally warn when `url` is `http://` and not a loopback address.
* **P3 (M2), accepted. Never echo credential values.** Errors about `username` and `password` name the alias, the key, and the rule that failed, never any part of the value.
* **P4 (M3), accepted. Pin down SDK behaviour.**
  * dbx resolves the address itself and calls `SetAddress`.
  * Document which `VAULT_*` variables are honoured, shared by all Vault stores: namespace and TLS yes; `VAULT_AGENT_ADDR` no.
  * Set a 10-second timeout with no retries.
* **P5 (M4), accepted with the author's changes. Token lookup without loops.**
  * Order: `VAULT_TOKEN` if set; otherwise the token helper from `cliconfig.DefaultTokenHelper()`.
    * That function lives in `github.com/hashicorp/vault/api/cliconfig`, part of the SDK module dbx already uses. Its helper code is in `api/tokenhelper`. Both are MPL 2.0 and in released versions from `api/v1.13.0` through at least `api/v1.23.0`.
    * It reads `VAULT_CONFIG_PATH` or `~/.vault`. If `token_helper` is set, it runs that program. Otherwise it reads `~/.vault-token`.
    * This is the same logic the `vault` CLI uses. dbx doesn't write its own.
  * The first source that yields a token wins. A rejected `VAULT_TOKEN` doesn't fall back to the helper. Whitespace is trimmed from the token.
  * When no token is found or the token is rejected, the error says to run `vault login`. That advice now holds for helper users too, because `vault login` stores the token where the helper reads it.
  * Correction: an earlier version of this brief said this needed `github.com/hashicorp/vault/command/token` and the whole Vault server module. That was wrong; the code has moved into the `api` module.
* **P6 (M5), accepted. Fixed connect sequence:**
  1. Load and validate the config; parse references offline.
  2. Find the binary.
  3. Restore the terminal if the picker ran.
  4. Read secrets. For `pass`:
     * check that `<storeDir>/<path>.gpg` exists;
     * run `pass show -- <path>` with stdin and stderr inherited;
     * take the bytes up to the first newline and strip one trailing `\r`;
     * treat an empty first line as missing.
  5. Build the environment.
  6. Exec.

  Also: a leading `~` in the `storeDir` value is replaced with the user's home directory, so `storeDir = "~/.password-store"` works. TOML doesn't expand `~`, and Go doesn't either.
* **P7 (M6), accepted. Document the Rex restore-state exception** in the threat model and README until the test is done.
* **P8 (M7), deferred by the author** until it's known how Rex will render the data. The draft below is kept for reference. Two parts hold regardless, because they follow from accepted items: no secrets or references in the output (P3), and errors on stderr with nothing on stdout. Draft:
  * Shape: `{"schemaVersion":1,"configPath":...,"entries":[{alias,family,hosts,database,tags}]}`.
  * Password references are left out. `username` is shown only when it's a plain value.
  * Within a version, changes are additive only.
  * Errors go to stderr with a nonzero exit and nothing on stdout.
  * `--tag` applies to the JSON output too.
  * Aliases are limited to bare-key characters, so a Rex command line needs no shell quoting.
  * Rex passes `configPath` back through the `--config` flag (accepted in P16).
* **P9 (M8), accepted. Exit codes apply only before exec.**
  * Every dbx error on stderr starts with `dbx:`.
  * Exec failure gets its own code.
  * The code range is still open (see Disagreements).
* **P10 (M9), accepted. Store interface stated as decided:**
  * `Kind()`
  * `Decode(config)`
  * `ParseRef(rest) (Ref, error)`: offline, returning a key used for deduplication
  * `Resolve(ctx, []Ref) (map[Ref]string, error)`: batched
  * sentinel errors `ErrAuth`, `ErrNotFound`, `ErrUnavailable`, which the core maps to exit codes
* **P11 (M10), accepted. Reference parse rules:**
  * Split on the first `://`.
  * The store name must match `^[A-Za-z0-9_-]+$`. Checked explicitly, because quoted TOML keys allow any characters.
  * No trimming and no percent-decoding.
  * Reject an empty path, a leading or trailing `/`, empty segments, and `.` or `..` segments.
  * `#` is forbidden in paths in the first version.
  * Field names may not be empty or contain `#`.
  * `#field` on `pass` is rejected for now.
  * References are parsed at config load.
  * A plain username can't contain `://`.
* **P12 (M11), accepted. Vault KV details:**
  * Use the SDK's `KVv1`/`KVv2` helpers.
  * If version detection is denied, fail with a hint to set `kvVersion`.
  * Accept only string field values.
  * Validate `kvVersion` (1 or 2) at load.
  * Word the `lookup-self` failure as "token invalid or lacks lookup-self."
* **P13 (minor), accepted. Usernames out of `ps`:** pass the username through `PGUSER` (and `CLICKHOUSE_USER` where supported) instead of `-U`.
* **P14 (minor), accepted with the author's changes. Logging:**
  * **Library:** logrus (author's choice). Reviewer note: logrus describes itself as being in maintenance mode, and Go's standard library has had `log/slog` since Go 1.21. The author chose logrus anyway.
  * **Level:** set in `config.toml`, defaulting to `info`. `--verbose` overrides it to `debug`. `DBX_DEBUG` is dropped. Proposed shape: a top-level `[log]` table with `level = "debug" | "info" | "warn" | "error"`.
  * **Terminal output at `info`:** dbx prints that it's connecting, such as `dbx: connecting to mydb1 (postgres, localhost:5432)...`, before it reads secrets. Vault or `pass` (and a pinentry prompt) can take a moment, and the line shows dbx isn't stuck.
  * **Audit log file (author's request and decisions):**
    * location: `~/.local/state/dbx.log`. Assumed: `$XDG_STATE_HOME/dbx.log` when that variable is set, consistent with the config lookup. Overridable with `[log] file = "..."`;
    * permissions: file mode 0600;
    * one entry per connect attempt: time, alias, family, hosts, the store names and paths referenced (never values), and the outcome (launched, or which step failed);
    * records only "launched", not how the session ended, because dbx is gone after exec. The author accepted this limit;
    * flushed and closed before exec;
    * no rotation or size cap.
  * **Secrets:** wrapped in a type whose string form is `[redacted]`, so no log level or log file can contain them.
  * At `debug`, dbx writes:
  * the chosen config path and every path checked;
  * where the Vault address and token came from (never the token's value);
  * the KV version and how it was chosen;
  * the binary and `argv[0]`;
  * the names of variables set or removed;
  * on "binary not found," the PATH that was searched.
* **P15 (minor), accepted. Picker behaviour:**
  * It's shown only when stdin and stdout are both terminals, and it draws on `/dev/tty`.
  * Esc, `q`, and Ctrl-C cancel.
  * With zero entries, it prints a message and exits.
* **P16 (minor), accepted. Small items:**
  * Keep camelCase keys.
  * Add a `--config <file>` flag, highest in the lookup order.
  * Treat `XDG_CONFIG_HOME` without a dbx file as "not set" and fall through. Only `DBX_CONFIG_HOME` and `--config` count as explicit.
  * Drop `authMethod`, since dbx never logs in.

### Still open

These are design details for `/egm-draft` to settle. None of them changes the direction above. The deferred P8 (`list --json` schema) waits on how Rex will render the data.

1. **The per-family table (B2).** For each family:
   * **Binary candidates:** a binary plus leading arguments (`clickhouse-client` with none, or `clickhouse` with `client`). Set `argv[0]` to the name that was found.
   * **Password variable:** and which variables the backend owns (P1).
   * **How `params` are rendered:**
     * PostgreSQL: one quoted conninfo string passed with `-d`.
     * ClickHouse: `true` becomes `--key`, `false` is dropped, any other value becomes `--key=value`, and `-` and `_` count as the same character in keys.
   * **Reserved `params` keys:**
     * PostgreSQL: `password`, `passfile`, `user`, `host`, `hostaddr`, `port`, `dbname`, `service`.
     * ClickHouse: `password`, `user`, `host`, `port`, `config-file`, `ask-password`, `connection`, `database`.
   * **Host format:** `host:port`, IPv6 in brackets, default ports 5432 and 9000.
   * **Multiple hosts:** PostgreSQL passes all of them as matching `host=` and `port=` lists. ClickHouse: see Disagreements.
   * **Omitted `database`.**
   * **One worked example** of the full arguments and environment per family.
   * **To verify:** `CLICKHOUSE_PASSWORD` precedence against `config.xml`.
2. **OSC 7577 self-report:** whether dbx reports `dbx connect <alias>` as its resume command before exec. If it does, decide whether resuming asks for confirmation, to avoid many Vault reads and pinentry prompts at once after a Rex restart.
3. **The `PSQLRC` trick** for clearing `PGPASSWORD` inside `psql`: adopt it, defer it, or drop it.
4. **Validation scope:** does one bad entry reject the whole file (which breaks `list` and the Rex picker), or only that entry?

### Disagreements between reviewers

* **OSC 7577 self-report.** Adopt it now (design and inventive lenses), or defer it until the restore test shows a real risk (zoom-out). All three agree it must be tested after exec.
* **Interface size.** Zoom-out wants:
  * one shared `[db.*]` struct;
  * a backend interface of binary candidates plus argument and environment building;
  * a literal map instead of `init()` registration;
  * none of: KV auto-detection (default to v2), the `lookup-self` check, read-once caching, `--dry-run`, nearest-key suggestions, or the exit-code table.

  Readiness and design want the full signatures (P10). A middle ground: keep the batched store interface and simplify the backend side.
* **Exit codes.** The sysexits range 64–78 (readiness, design), or only 0, 1, and 130 (zoom-out).
* **ClickHouse with several hosts.** Use the first host and warn (readiness, codebase), or reject it as a config error (zoom-out).

## Amendment 1 (2026-12-23): dbx opens Rex blocks itself

Added after the team approved this RFC, before the design document. This section overrides earlier text where they differ.

### What changed

The approved text has Rex call dbx: a future Rex front end runs `dbx connect <alias>` in a new block and builds its picker from `dbx list --json`. That still holds.

The amendment adds the reverse direction, available in the first version. When dbx runs inside Rex and the config allows it, `dbx connect <alias>` (and choosing an entry in the picker) opens the database client in a new Rex block instead of in the current terminal. To do that, dbx asks Rex to run `dbx connect <alias>` in the new block, through `rex run` or the equivalent API call (`session.new_split` or `session.new_window` with the shell block type).

### Rules

* **Detecting Rex:**
  * If `REX_SERVER` isn't set, dbx isn't running in Rex. It connects in the current terminal, with no warning and no error. This covers Ghostty, iTerm, and other terminals.
  * If `REX_SERVER` is set and Rex integration is turned on, dbx tries to open a new block. `REX_BLOCK` names the block to split next to.
* **Fallback:** if talking to Rex fails, dbx prints one warning to stderr saying why and connects in the current terminal. Failures include a missing `rex` CLI, an unreachable server, an error reply, or a timeout.
* **Short timeout:** the Rex call has its own short time limit, so an unresponsive Rex server delays the connect by a moment, not by the `rex` CLI's default 10 seconds.
* **No loop:** the `dbx connect <alias>` that runs inside the new block is told to connect in place, through a flag or an environment variable that dbx sets. Without that, it would see `REX_SERVER` and open another block.
* **No secrets cross into Rex:** dbx reads no secret before it hands off. The command sent to Rex is only `dbx connect <alias>` plus the in-place marker. The secret is read inside the new block by the dbx process that becomes the client. This keeps the threat model and the Rex-boundary decision intact: Rex never receives a password in a command, an environment variable, or an API call.

### Configuration

A new `[rex]` table in `config.toml`. The settings come from the author. The exact key names will be fixed in the design document:

```toml
[rex]
openInNewBlock = true        # off by default; ignored when REX_SERVER isn't set
placement = "right"          # "right", "below", or "window"
ratio = 0.5                  # share of the split given to the new block
focus = true                 # move focus to the new block
labelWithAlias = true        # label the block with the connection alias
```

Still open, for the design document: whether dbx reports `dbx connect <alias>` as the new block's restart command (OSC 7577), and whether a restart asks before reconnecting.

### Effect on the rest of this RFC

* **Rex boundary (Key Decision 10):** extended. Rex still never receives a password. dbx now also calls Rex, sending only the command.
* **Dependencies:** dbx may run the `rex` CLI or call its API. Only when `REX_SERVER` is set and `openInNewBlock` is on.
* **Goals:** add "open the client in a new Rex block when configured, with a warning and in-place fallback if Rex can't be reached."
* **Testing:** cover three cases: `REX_SERVER` unset (no Rex call, no warning), Rex reachable (one block opened, the inner call connects in place), and Rex unreachable (one warning, then in-place connect).

