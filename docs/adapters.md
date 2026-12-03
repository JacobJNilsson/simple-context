# Adapters

An adapter is a leaf library that wraps one provider API. It serves the sctx protocol over stdio or HTTP, and it mounts no other library. Adapters live in a separate repo (to come). The [Protocol section of SPEC.md](../SPEC.md#protocol) states every rule that this page cites.

## The contract

An adapter keeps these rules:

1. Serve the protocol over stdio, as [Transport and framing](../SPEC.md#transport-and-framing) states, or as an HTTP POST endpoint.
2. Answer `describe` with an empty path with `kind: "library"`, your `name`, `protocol: "1"`, and `children` that list your tools. Your `name` is a segment. Leave `id` out or send `""`.
3. Give each tool a single-segment id, as [Ids and paths](../SPEC.md#ids-and-paths) states.
4. Answer `describe <tool>` with `kind: "tool"`, `id` set to the tool's segment, `title`, `summary`, `description`, `input_schema`, `source` and `via`. The `input_schema` is a JSON Schema whose `type` is `object`. The `source` holds `url` and `license`. The `via` is `["<your name>"]`. A router turns a reply that breaks this rule into `bad_reply`, as [describe](../SPEC.md#describe) states.
5. Answer `search` with matching tools. You may return all of them, because the parent ranks hits. Answer `not_found` when `in` is not empty.
6. Answer `call` with `content`, `source.url`, `source.license`, `source.fetched_at`, and `via: ["<your name>"]`.
7. Use the [error kinds](../SPEC.md#error-kinds). Use `upstream` when your provider fails, and `bad_request` when `args` do not match the schema.
8. Answer `unsupported_version` with `supported: ["1"]` to any other `sctx` major. Ignore unknown fields.
9. Answer `bad_request` with id `""` to a line that is not a JSON object. Answer `bad_request` with the request's id when `params` or `args` is not an object.
10. Finish within `timeout_ms`.
11. Read your provider keys from your own environment or files. Never put a key in a result, an error or a log line on stdout.
12. Over stdio, write only replies to stdout and write logs to stderr. Exit when stdin closes.

An adapter never forwards a request, so it needs no `trace` handling.

## The smallest adapter

[`docs/examples/hello_adapter.py`](examples/hello_adapter.py) serves one tool, `echo`, over stdio. It is Python with only the standard library, because adapter authors use many languages. `make check` runs `sctx check` against it, so the example keeps to the contract.

Run the conformance suite against it from the repo root:

```
$ sctx check --call echo --args '{"text":"hi"}' -- python3 docs/examples/hello_adapter.py
ok   describe-root
ok   children
ok   search-all
ok   describe-tools
ok   not-found
ok   unknown-op
ok   unknown-version
ok   unknown-fields
ok   pipelining
ok   call
```

## Test an adapter

`sctx check` runs the conformance suite against one adapter and reads no config. Give it a command after `--` for a stdio adapter, or a URL for an HTTP adapter:

```sh
sctx check -- ./sctx-openfoodfacts
sctx check --token-env OFF_TOKEN https://off.example/sctx
sctx check --call product --args '{"barcode":"7310865004703"}' -- ./sctx-openfoodfacts
```

`--token-env` names the variable that holds the bearer token for an HTTP adapter. `--call` runs the `call` check against one tool, with the args of `--args`. Each check prints `ok   <name>` or `FAIL <name>: <reason>`, and any failed check exits 1. The [Conformance suite section of SPEC.md](../SPEC.md#conformance-suite) lists what each check sends and what passes.

Then mount the adapter in a scratch home and search through it:

```sh
export SCTX_HOME="$(mktemp -d)"
printf '[mounts.foods]\ncommand = ["%s"]\n' "$PWD/sctx-openfoodfacts" > "$SCTX_HOME/config.toml"
sctx search barcode
```

The adapter runs in the folder of the config file, so the example gives `command` an absolute path.
