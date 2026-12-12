# solvent-streets

[![CI](https://github.com/jcrussell/solvent-streets/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/jcrussell/solvent-streets/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/jcrussell/solvent-streets?logo=github)](https://github.com/jcrussell/solvent-streets/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/jcrussell/solvent-streets)](go.mod)
[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue.svg)](LICENSE)

Can a city afford the streets it has? `pvmt` measures how much pavement a
city maintains (roads, parking, sidewalks) from OpenStreetMap and agency GIS
data, forecasts how it deteriorates and what keeping it up costs, and
publishes the result as an interactive map and financial dashboard. It is one
pure-Go binary with a local SQLite database, and it handles many cities side
by side.

**Showcase:** <https://joncrussell.com/solvent-streets/>, built from the
configs in [`examples/`](examples/README.md).

## Install

Download a `.deb` or a Linux/macOS tarball from the
[latest release](https://github.com/jcrussell/solvent-streets/releases/latest):

```
sudo apt install ./pvmt_<version>_linux_amd64.deb   # Debian/Ubuntu: binary, completions, manpages
tar -xzf pvmt_<version>_<os>_<arch>.tar.gz && sudo mv pvmt /usr/local/bin/   # anywhere else
```

- **macOS:** a tarball downloaded with a browser is quarantined. Clear it
  before the first run with `xattr -d com.apple.quarantine pvmt`.
- **From source:** clone the repo and run `make install`, which installs to
  `~/.local/bin` ([CONTRIBUTING](CONTRIBUTING.md#build-test-lint)).
- **`go install github.com/jcrussell/solvent-streets/cmd/pvmt@latest`** works
  but builds without the in-browser forecast, so it cannot export or serve a
  dashboard.

Every release file is signed with
[cosign](https://docs.sigstore.dev/cosign/system_config/installation/), and
its signature is the `.cosign.bundle` file beside it. To check a download,
fetch `checksums.txt` and its bundle too:

```
cosign verify-blob checksums.txt --bundle checksums.txt.cosign.bundle \
  --certificate-identity https://github.com/jcrussell/solvent-streets/.github/workflows/release.yaml@refs/tags/v<version> \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum --check --ignore-missing checksums.txt
```

The first command proves `checksums.txt` came from this repository's release
of that tag, and the second that your download matches it. Each tarball also
has a CycloneDX SBOM, `<file>.sbom.cdx.json`.

## Quickstart

Create a `pvmt.toml`:

```toml
[[cities]]
name = "Alameda, CA"
overpass = true
```

Fetch the data, compute it, snapshot it, and look at it:

```
pvmt all ingest
pvmt all compute
pvmt snapshots create 2026-11 # freeze every city under a name, like a git tag
pvmt serve                    # http://localhost:8080; publishes the newest snapshot
pvmt export                   # or: a static site in ./site for any web host
```

Three things to know:

- The data does not live beside `pvmt.toml`. Every config on the machine
  shares one database and one download cache
  ([where](docs/configuration.md#files-and-directories)).
- The forecast is simulated whenever it is read, so tuning `[forecast]` never
  needs a recompute. `pvmt forecast` prints it in the terminal.
- Road area depends on street widths. Until a US city's streets are measured
  from aerial imagery with `pvmt widths`, it takes other cities' mean widths,
  which is less accurate ([widths](docs/widths.md)).

## Where next

`pvmt help <command>` documents every command, as does `man pvmt-<command>`
once the `.deb` is installed. `pvmt help <page>` prints a page of `docs/`
below in the terminal, and `pvmt help <page> <section>` one section of it.
The widths page is `pvmt help street-widths`, since `widths` is a command.

- [Configuration](docs/configuration.md): every `pvmt.toml` setting.
- [Examples](examples/README.md): real multi-city configs to start from.
- [Troubleshooting](docs/troubleshooting.md): errors and their fixes.
- [Methodology](docs/methodology.md): the models behind the dashboard.
  [Validation](docs/validation.md) and [widths](docs/widths.md) test them
  against published city data.
- [CONTRIBUTING](CONTRIBUTING.md) and [architecture](docs/architecture.md):
  working on the code.

## License

BSD-3-Clause. See [LICENSE](LICENSE).

That license covers the code. The OpenStreetMap data `pvmt` ingests is ©
[OpenStreetMap contributors](https://www.openstreetmap.org/copyright) under
the Open Database License. A site published with `pvmt export` credits them
on its maps and About tab; keep that credit.
