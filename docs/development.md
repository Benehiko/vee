# Development

```sh
make hooks   # enable the pre-commit hook for this clone
make fmt     # format with gofumpt and goimports
make lint    # format check and golangci-lint, as CI runs them
make build   # build vee
make test    # go test -race ./...
make install # build and install to ~/.vee/bin
```

`make lint` fails on unformatted code, so run `make fmt` before you commit. The
rules are in `.golangci.yml`. CI reads the Go version from `go.mod`.

The pre-commit hook lives in `.githooks/`. It runs only when Go files are staged,
and checks the format, the linter and the build. `git commit --no-verify` skips
it for one commit.

## Tools from Nix

The flake has two shells:

- `nix develop .#native` has Meson, Ninja, pkg-config, and Python with PyYAML,
  for building virglrenderer.
- `nix develop` adds Go, golangci-lint, ShellCheck and Make.

`flake.lock` pins every tool by hash, so each checkout of a commit gets the same
ones, and nothing comes from pip. `nix flake update` moves the pins. Nix needs
`experimental-features = nix-command flakes` in `nix.conf`.

On a Mac both shells set `CC` and `CXX` to Apple's compiler, which Nix does not
pin. Install it with `xcode-select --install`.

`scripts/build-qemu-macos.sh` still installs its libraries with Homebrew, so the
QEMU bundle is not pinned yet.

## Apple Silicon

`make build` and `make install` also build `vee-vz-helper`, the binary that hosts
Virtualization.framework guests (`--template macos` and `--backend vz`).
`make vz-helper` builds and installs it alone. It needs cgo, and the Makefile
signs it ad hoc with the `com.apple.security.virtualization` entitlement. macOS
accepts that without a paid Apple Developer account.

vee looks for the helper in `$VEE_VZ_HELPER`, next to its own binary, in
`~/.vee/bin`, and then on `PATH`.

## Releases

Pushing a `v*` tag runs
[the release workflow](https://github.com/Benehiko/vee/blob/main/.github/workflows/release.yml):

```sh
git tag -s v0.4.0
git push origin v0.4.0
```

- It builds `vee` for `linux/amd64`, `linux/arm64`, `darwin/amd64`,
  `darwin/arm64` and `windows/amd64`, with the tag, commit and build date that
  `vee version` prints.
- Each build becomes a `.tar.gz` with the binary, `LICENSE`, `README.md` and
  `THIRD_PARTY_LICENSES`. It is published as `vee-<tag>-<os>-<arch>.tar.gz` and
  as `vee-<os>-<arch>.tar.gz`, each with a `.sha256`. The second name keeps
  `releases/latest/download/…` links stable.
- The `darwin/arm64` archive also holds `vee-vz-helper`. The release fails if
  the helper lacks its entitlement, because macOS would refuse to run it.
- The release notes list the commits since the previous tag. If
  `docs/release-notes/<tag>.md` exists, its text comes first.
- A tag with a hyphen, such as `v0.4.0-rc1`, becomes a pre-release.

## Documentation

See [docs-site.md](docs-site.md) for the site at <https://vee.benehiko.com/>.
