# simple context

sctx gives an agent one tree of context libraries. A library serves tools over one small protocol with three operations: search, describe and call. A library can mount other libraries over HTTP or stdio. The agent talks to one root library and reaches every tool below it by a path such as `team/foods/product`.

Every call result carries its source URL, its license, its fetch time and the libraries it passed through.

Adapters live in a separate repo (to come). An adapter is a leaf library that wraps one provider API.

## Status

sctx is at an early stage. The binary prints its version and its usage, and nothing more yet. [SPEC.md](SPEC.md) states the scope and the decisions that the first version follows.

## Build

sctx needs Go. Install the binary with `make install`, and print its version with `sctx --version`.

## License

sctx is licensed under the Apache License 2.0. See [LICENSE](LICENSE).
