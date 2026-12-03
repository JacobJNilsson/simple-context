# simple context spec

sctx gives an agent one tree of context libraries. The agent searches, describes and calls the tools that the libraries serve. This spec covers version 1.

Each change adds its part of this spec, so the spec matches the code at every commit.

## Scope

The first version holds:

- The protocol with three operations: search, describe and call.
- A router library that mounts other libraries over HTTP or stdio.
- Flat search over a subtree with full tree ids.
- The CLI (`sctx search`, `describe`, `call`, `serve`, `mcp`, `check`, `config`, `version`).
- An MCP server over stdio with three tools.
- A conformance check that adapter authors run.

The first version leaves out these parts:

- Caching and rate limits. The core leaves room to add both later as a wrapper around a mount.
- Cost tracking, billing and user accounts.
- Discovery of libraries. The operator writes each mount in config.
- Web page scraping. A scraper is an adapter in the adapters repo.
- A web UI. The HTTP listener serves only the protocol endpoint.
- Tools that the sctx binary serves itself. Its children are its mounts.
- Nested tool ids inside one leaf library.
- A public Go SDK for adapter authors.
- Folder overrides on a walk, as sfy has them. sctx reads only its home folder and its `config.d/`.
- A sandbox for stdio mounts. The operator can wrap a mount's command in a sandbox.

## Decisions

The operator made these decisions. The design keeps to them.

1. Everything is a library. A library is a process that serves one protocol with three operations: search, describe and call. The operator's local sctx is a library too. The agent talks to one root library.
2. Libraries form a tree. A library can mount other libraries under a name. A library reaches a mount over HTTP, for a remote library, or over stdio, for a local program that it starts.
3. The agent sees flat search with tree ids. A tool id is a path, like a file path: `team/foods/product`. One search covers the whole subtree below the library that gets it, and the result lists full paths. A search can be narrowed to a branch, as in `sctx search --in team/papers`. describe and call take a full path. Each library routes the request to the mount that owns the next path segment.
4. An adapter is a library. An adapter is a leaf library that wraps one API and serves the same protocol, over stdio or HTTP. The sctx repo holds no adapter code. Adapters live in a separate repo. The sctx docs state the contract that an adapter author follows and how to test against it. Tests in this repo use small fake leaf libraries written in Go test code.
5. Agents use two interfaces: the `sctx` CLI, and an MCP server over stdio (`sctx mcp`) that shows only three tools: search, describe and call. Both are thin layers over the same core.
6. Libraries talk HTTP JSON to remote mounts, and send the same JSON messages over stdio to local mounts.
7. Keys and secrets stay in the library that holds them. A library never forwards its own credentials to a mount, except the token configured for that mount. No result or error prints a secret, and the config printout shows `<set>`.
8. Every result carries its source URL, its license, the fetch time, and the path it came through. The license is an SPDX id, a terms URL, or the literal `unknown`. Each library on the way adds its own hop to that path.
9. Storage is plain files only. Config is TOML with `config.d/` layers, as in sfy.
10. The first version has no caching, rate limits, cost tracking, discovery of libraries, web page scraping, billing, user accounts or web UI. The core leaves room to add caching and rate limits later as a wrapper around a mount.
11. The license is Apache 2.0.
12. A library that listens only on localhost or a Unix socket asks clients for no auth. Any other listener asks for a static bearer token.

These questions are settled for now:

1. Search hits carry no provenance. A hit holds only its id, title, summary and score. The operator may still change this.
2. An HTTP listener on a non-loopback address without a TLS certificate starts with a warning. The operator may still change this.
3. Releases publish a cask to the Homebrew tap.
4. The MCP server is hand-written and uses no SDK.
5. The home folder is `~/.sctx`.
6. The name of the adapters repo is not decided yet.
7. Every client token reaches the whole subtree of the library.

## Protocol

### Transport and framing

One JSON envelope shape serves both transports.

- **HTTP.** The client sends `POST <mount url>` with `Content-Type: application/json` and one request envelope as the body. The server answers with one reply envelope. `sctx serve` serves the endpoint at the path `/sctx`. A mount's `url` names the full endpoint, such as `https://ctx.example.org/sctx`, so a reverse proxy can map it anywhere.
- **Unix socket.** A mount `url` of `unix:///home/you/.sctx/sctx.sock` sends the same HTTP request over the socket, to the path `/sctx`.
- **stdio.** The library starts the mount's command. Each request is one line of JSON on the child's stdin. Each reply is one line of JSON on the child's stdout. Lines end with `\n`. The child writes logs only to stderr. The child exits when its stdin closes. A client may send several requests before the first reply. A child may answer in any order, and the `id` matches a reply to its request. A child that answers one request at a time is valid.

### HTTP status codes

| Case | Status | Body |
|---|---|---|
| Any well-formed request, success or protocol error | 200 | Reply envelope |
| Missing or wrong bearer token | 401 | Reply envelope, kind `unauthorized` |
| Body over the request limit | 413 | Reply envelope, kind `too_large` |
| Body is not a JSON envelope | 400 | Reply envelope, kind `bad_request`, id `""` |
| Method other than POST | 405 | Reply envelope, kind `bad_request` |

The client reads the envelope whenever the body parses. A non-200 status without a parseable envelope becomes kind `unavailable` with the status text.

### Request envelope

```json
{
  "sctx": "1",
  "id": "7",
  "op": "search",
  "trace": ["5f1c9a0e7b2d4c11"],
  "timeout_ms": 9800,
  "params": {}
}
```

| Field | Type | Rule |
|---|---|---|
| `sctx` | string | The protocol major version. Version 1 is `"1"`. Required. |
| `id` | string | Chosen by the sender, at most 64 bytes. The reply echoes it. Required. |
| `op` | string | `search`, `describe` or `call`. Required. |
| `trace` | array of strings | The instance ids of the libraries that forwarded this request, oldest first. Empty or missing from an agent. |
| `timeout_ms` | integer | The time the sender waits for the reply. Missing or 0 means the default of the op. |
| `params` | object | The op's parameters. |

A library checks the envelope in this order and answers the first rule that the request breaks:

1. A `sctx` other than `"1"` gives `unsupported_version`.
2. An unknown `op` gives `bad_request`.
3. A missing `id`, or one over 64 bytes, gives `bad_request`.
4. A `trace` of more than 8 entries gives `too_deep`.

### Reply envelope

Success:

```json
{"sctx": "1", "id": "7", "ok": true, "result": {}}
```

Failure:

```json
{
  "sctx": "1",
  "id": "7",
  "ok": false,
  "error": {"kind": "not_found", "message": "no tool or mount named \"food\"", "path": "team/food"}
}
```

`error.path` is the path that failed, relative to the library that sends the reply. Each library prefixes its mount name to `error.path` on the way up, so the agent sees the full path. `error.supported` lists the supported majors on `unsupported_version`.

### Error kinds

| Kind | Meaning | Retry helps |
|---|---|---|
| `bad_request` | The request breaks a rule: unknown op, bad params, a bad path, a bad id. | No |
| `not_found` | No tool or mount has this path. | No |
| `unsupported_version` | The envelope's `sctx` is a major the library does not speak. | No |
| `unauthorized` | The bearer token is missing or wrong. | No |
| `too_large` | A request or a reply is over its size limit. | No |
| `too_deep` | The trace or the path is over the depth limit. | No |
| `loop` | The library found its own instance id in the trace. | No |
| `timeout` | The deadline passed before the reply. | Yes |
| `unavailable` | A mount cannot be reached, or its process is down. | Yes |
| `bad_reply` | A mount answered with a reply that breaks the protocol. | No |
| `upstream` | An adapter's provider API failed. Adapters use it. | Yes |
| `internal` | A bug in the library. | No |

A client treats an unknown kind as `internal`. New kinds are an additive change.

### Versioning

- The envelope carries the major version as `sctx: "1"`. `describe` with an empty path reports `protocol: "1"`.
- A receiver ignores unknown fields. A new optional field or a new error kind keeps major 1.
- A change that breaks a version 1 reader becomes major 2.
- A library that gets a major it does not speak answers `unsupported_version` with `supported: ["1"]`. It answers in the version 1 envelope.

### Limits

| Limit | Value |
|---|---|
| Request size | 1 MiB |
| Reply size | 8 MiB |
| Request id | 64 bytes |
| Query | 1 KiB |
| Search limit | 1 to 100, default 20 |
| Title | 100 runes |
| Summary | 300 runes |
| Description | 16 KiB, cut with "…" |
| Input schema | 64 KiB, a larger one gives `bad_reply` |
| Error message | 300 runes |
| Path depth | 8 segments |
| Trace length | 8 entries, a longer one gives `too_deep` |
| Mounts per library | 64 |
| Default timeout | search 10 s, describe 10 s, call 60 s |
| Maximum timeout | 300 s |
| Forwarding margin | 200 ms |

A `timeout_ms` over 300 s counts as 300 s. The router sets each forwarded request's `timeout_ms` to the remaining time minus the 200 ms margin. With less than 200 ms left, it answers `timeout` without forwarding. A mount's own `timeout` in config caps that value further.

## Commands

The `sctx` binary runs one command and exits with one of these codes: 0 on success, and 2 on misuse.

| Command | Job |
|---|---|
| `sctx version`, `sctx --version` | Print the version on stdout. A plain build prints `dev`. A release build prints its release version. |
| `sctx help`, `sctx --help` | Print the usage on stdout. |

With no command, or with an unknown command, sctx prints the usage on stderr and exits 2. An unknown command first prints `sctx: unknown command "<name>"`.

## Secrets

Config never holds a secret value. A secret field holds a reference in one of two forms:

- `env:NAME` reads the environment variable `NAME` of the library process.
- `file:PATH` reads the file at `PATH`. A leading `~` in `PATH` stands for the user's home folder.

A reference in any other form, or a form with an empty name or path, is refused. The error never repeats the refused text, because that text may be a pasted secret.

A reference resolves to a value under these rules:

- An `env:` reference fails when the variable is unset or empty.
- A `file:` reference fails when the file is missing, when another user owns it, or when the group or others may read it. The error names the file.
- The value of a file is its content without leading and trailing white space. An empty value fails.

Redaction replaces each secret value in a text with `<redacted>`. It replaces the raw value and the forms that the value takes inside a JSON string, with and without the escapes of `<`, `>` and `&`. A longer value is replaced before a shorter one, so a value that holds another value is replaced whole.
