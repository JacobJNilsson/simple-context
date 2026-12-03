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

## Commands

The `sctx` binary runs one command and exits with one of these codes: 0 on success, and 2 on misuse.

| Command | Job |
|---|---|
| `sctx version`, `sctx --version` | Print the version on stdout. A plain build prints `dev`. A release build prints its release version. |
| `sctx help`, `sctx --help` | Print the usage on stdout. |

With no command, or with an unknown command, sctx prints the usage on stderr and exits 2. An unknown command first prints `sctx: unknown command "<name>"`.
