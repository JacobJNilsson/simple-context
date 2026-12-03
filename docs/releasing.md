# Releasing sctx

Each pushed tag `v*` triggers a release. GoReleaser builds sctx for macOS and Linux on amd64 and arm64, publishes a GitHub release, and updates the cask in `JacobJNilsson/homebrew-tap`.

The workflow needs the repository secret `HOMEBREW_TAP_GITHUB_TOKEN`, a token with write access to the tap.

## Release a version

1. Run `make check` on `main`.
2. Tag the commit, for example `git tag v0.1.0`.
3. Push the tag with `git push origin v0.1.0`.

The release workflow in `.github/workflows/release.yml` runs `goreleaser release --clean`. Each archive is named `sctx_<version>_<os>_<arch>.tar.gz`, and `checksums.txt` holds their SHA-256 sums.

## Test the release config

Run these commands before you change `.goreleaser.yaml`:

```sh
goreleaser check
goreleaser release --snapshot --clean
```

The snapshot build writes all four archives to `dist/` and publishes nothing. Delete `dist/` afterwards.

## Install and upgrade

- Install from the tap with `brew install jacobjnilsson/tap/sctx`. Upgrade with `brew upgrade sctx`.
- On Linux, download the tarball for amd64 or arm64 from GitHub Releases. Check it against `checksums.txt`, then put `sctx` in a folder on your `PATH`.
- From source, run `make install`. It runs `go install ./cmd/sctx`.

Run `sctx --version` to see the installed version. A build from source prints `dev`.
