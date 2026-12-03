# Configuration

One sctx home holds the config of one library. The config is plain TOML in a few files. The [Config section of SPEC.md](../SPEC.md#config) states each rule that config load applies.

## Files and layers

The home folder is `$SCTX_HOME`, or `~/.sctx` when it is unset. The global flag `--home <dir>` overrides both. To run a second library on one machine, give it a second home.

sctx reads the files of the home in this order:

1. `<home>/config.d/*.toml`, in name order.
2. `<home>/config.toml`.

A later file wins key by key at every depth. A list replaces the earlier list as a whole. sctx skips files in `config.d/` that do not end in `.toml`.

A file that does not parse is an error that names the file. An unknown key is an error that names the key and the file.

A missing home or missing files give the defaults: the name `local`, no listeners and no mounts. sctx writes no file in the home. The only file it creates is the Unix socket of `sctx serve`.

For example, `config.d/50-team.toml` can add a shared mount, and `config.toml` can turn it off on one machine:

```toml
# ~/.sctx/config.d/50-team.toml
[mounts.team]
url = "https://ctx.example.org/sctx"
token = "env:SCTX_TEAM_TOKEN"
```

```toml
# ~/.sctx/config.toml
[mounts.team]
enabled = false
```

## Keys

```toml
# ~/.sctx/config.toml
name = "local"                          # a segment, shown in via
description = "The operator's root library."  # optional, shown by describe

[listen]
unix = "~/.sctx/sctx.sock"              # optional, never asks for a token
http = "0.0.0.0:7410"                   # optional, a loopback address never asks for a token
client_tokens = ["file:~/.sctx/clients/agent-box.token", "env:SCTX_CLIENT_TOKEN"]
                                        # used only by an http listener on a non-loopback address
tls_cert = "~/.sctx/tls/cert.pem"       # optional, both or neither
tls_key = "~/.sctx/tls/key.pem"

[mounts.team]
url = "https://ctx.example.org/sctx"    # http, https or unix scheme
token = "env:SCTX_TEAM_TOKEN"           # optional secret reference
timeout = "30s"                         # optional cap on forwarded timeouts

[mounts.foods]
command = ["sctx-openfoodfacts", "--region", "se"]
dir = "~/adapters"                      # optional working folder
env = { OFF_USER_AGENT = "env:OFF_USER_AGENT", OFF_KEY = "file:~/.sctx/keys/off" }
enabled = true                          # optional, false lets a later layer turn a mount off
```

Config never holds a secret value. A `token`, each `client_tokens` entry and each `env` value is a secret reference: `env:NAME` or `file:PATH`. The [Secrets section of SPEC.md](../SPEC.md#secrets) states how a reference resolves.

Config load refuses a value under these rules. Each error names the key and the last file that set it.

- `name` and every mount name are segments: `^[a-z0-9][a-z0-9_-]{0,47}$`.
- A mount sets exactly one of `url` and `command`. `command` is a non-empty list.
- `url` has the scheme `http`, `https` or `unix`. An `http` or `https` URL names a host, and a `unix` URL names a socket path.
- `token` on an `http` URL needs a loopback host: `localhost`, an address in `127.0.0.0/8`, or `::1`. Use `https` or a `unix` URL for any other host.
- `token`, each `client_tokens` entry and each `env` value are secret references.
- `timeout` is a duration above 0.
- A library has at most 64 mounts. The count includes mounts that are turned off.
- `tls_cert` and `tls_key` come together.

A `~` at the start of `listen.unix`, `listen.tls_cert`, `listen.tls_key` or a mount's `dir` expands to the user's home folder.

A stdio mount runs in its `dir`, or in the folder of the config file that set its `command`. Its child gets only `PATH`, `HOME`, `LANG`, `TMPDIR` and its `env` entries. A mount's `timeout` caps the time that each request to the mount may take. A mount with a `url` gets its `token` as a bearer token. The [Library section of SPEC.md](../SPEC.md#library) states how sctx opens the mounts.

The check that a non-loopback `http` listener has `client_tokens` belongs to `sctx serve`, because only it listens.

## Serve a library

`sctx serve` serves the library of the home at the path `/sctx` on the listeners that `[listen]` names. It runs until you stop it with an interrupt or a terminate signal.

To keep stdio mounts running between commands, serve the library on a Unix socket:

```toml
# ~/.sctx/config.toml
[listen]
unix = "~/.sctx/sctx.sock"
```

```sh
sctx serve
```

Then point the CLI at it from another shell:

```sh
export SCTX_URL=unix:///home/you/.sctx/sctx.sock
sctx search barcode
```

With `SCTX_URL` set, `search`, `describe`, `call` and `mcp` send their requests to that library and do not read the config. Set `SCTX_TOKEN` when the library asks for a token. The socket has mode 0600, so only your user can connect.

Each listener asks for a token by these rules:

| Listener | Token |
|---|---|
| `listen.unix` | None |
| `listen.http` on `localhost`, `127.0.0.0/8` or `::1` | None |
| `listen.http` on any other address, such as `0.0.0.0:7410` | One of `listen.client_tokens` |

To serve other machines, listen on a non-loopback address, set at least one client token, and set a TLS certificate:

```toml
[listen]
http = "0.0.0.0:7410"
client_tokens = ["file:~/.sctx/clients/agent-box.token"]
tls_cert = "~/.sctx/tls/cert.pem"
tls_key = "~/.sctx/tls/key.pem"
```

A client then mounts the library with `url = "https://<host>:7410/sctx"` and the same token. `sctx serve` refuses to start when a non-loopback `http` listener has no client token. It warns on stderr when such a listener has no TLS certificate, and when `client_tokens` is set but no listener asks for a token.

`sctx serve --stdio` serves the library on stdin and stdout instead, so another library can mount it as a stdio mount. The [Serve section of SPEC.md](../SPEC.md#serve) states each rule.

## Print the merged config

`sctx config` prints the config that sctx reads after it merges the layers. Add `--home <dir>` before the command to print another home.

```
$ sctx config
# Home: /home/you/.sctx
# Files, lowest first:
# - /home/you/.sctx/config.d/50-team.toml
# - /home/you/.sctx/config.toml
name = "local"

[listen]
unix = "/home/you/.sctx/sctx.sock"

[mounts.foods]
command = ["sctx-openfoodfacts", "--region", "se"]
env.OFF_KEY = <unset>

[mounts.team]
url = "https://ctx.example.org/sctx"
token = <set>
```

A secret prints as `<set>` when its reference resolves, and as `<unset>` when it does not. Use `<unset>` to find a missing environment variable or a key file with the wrong mode. The printout never shows a secret value. The [sctx config section of SPEC.md](../SPEC.md#sctx-config) states each rule of the printout.
