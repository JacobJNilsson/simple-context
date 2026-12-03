# simple context

sctx gives an agent one tree of context libraries. A library serves tools over one small protocol with three operations: search, describe and call. A library can mount other libraries over HTTP or stdio. The agent talks to one root library and reaches every tool below it by a path such as `team/foods/product`.

Every call result carries its source URL, its license, its fetch time and the libraries it passed through.

Adapters live in a separate repo (to come). An adapter is a leaf library that wraps one provider API. [docs/adapters.md](docs/adapters.md) states the contract that an adapter follows and how to test an adapter against it.

## Status

sctx is at an early stage. It can search, describe and call the tools of stdio mounts, and print the merged config. [SPEC.md](SPEC.md) states the scope and the decisions that the first version follows.

## Build

sctx needs Go. Install the binary with `make install`, and print its version with `sctx --version`.

## Quick start

Mount an adapter that runs as a local program, and call one of its tools. This example uses a scratch home and an adapter program `my-adapter` in the current folder that serves a tool `echo`:

```sh
export SCTX_HOME="$(mktemp -d)"
printf '[mounts.hello]\ncommand = ["%s"]\n' "$PWD/my-adapter" > "$SCTX_HOME/config.toml"
sctx search echo
sctx describe
sctx describe hello/echo
sctx call hello/echo '{"text":"hi"}'
```

sctx starts the adapter at the first request and stops it when the command exits. The adapter runs in the folder of the config file, so the example gives `command` an absolute path. `sctx search` lists the matching tools of every mount with their full paths. `sctx describe` lists the mounts of the root. `sctx call` prints the source, the license, the fetch time and the libraries that the result passed through, then the content. Add `--json` to get the result as one line of JSON. [docs/configuration.md](docs/configuration.md) shows every config key.

## License

sctx is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
