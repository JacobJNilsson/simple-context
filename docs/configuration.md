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
```

```toml
# ~/.sctx/config.toml
[mounts.team]
enabled = false
```
