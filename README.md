# solvent-streets

[![CI](https://github.com/jcrussell/solvent-streets/actions/workflows/ci.yaml/badge.svg?branch=main)](https://github.com/jcrussell/solvent-streets/actions/workflows/ci.yaml)
[![Release](https://img.shields.io/github/v/release/jcrussell/solvent-streets?logo=github)](https://github.com/jcrussell/solvent-streets/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/jcrussell/solvent-streets)](go.mod)
[![License](https://img.shields.io/badge/license-BSD--3--Clause-blue.svg)](LICENSE)

Can a city afford the streets it has? `pvmt` measures how much pavement a city
maintains — roads, parking, sidewalks — from OpenStreetMap and agency GIS data,
forecasts how it deteriorates and what keeping it up costs, and publishes the
result as an interactive map and financial dashboard. It is a single pure-Go
binary with a local SQLite database, and it handles many cities side by side.

**Live showcase:** <https://joncrussell.com/solvent-streets/> — 407 US cities,
built from the configs in [`examples/`](examples/).

## Install

Download a `.deb` or a Linux/macOS tarball from the
[latest release](https://github.com/jcrussell/solvent-streets/releases/latest):

```
sudo apt install ./pvmt_<version>_linux_amd64.deb   # Debian/Ubuntu: binary, completions, manpages
tar -xzf pvmt_<version>_<os>_<arch>.tar.gz && sudo mv pvmt /usr/local/bin/   # anywhere else
```

On macOS, a tarball downloaded with a browser is quarantined, so clear it
before the first run with `xattr -d com.apple.quarantine pvmt`. To build from
source, clone the repo and run `make install`, which installs to
`~/.local/bin` (with the Go version `go.mod` names; see [CONTRIBUTING.md](CONTRIBUTING.md)). `go install
github.com/jcrussell/solvent-streets/cmd/pvmt@latest` also works, but builds
without the in-browser forecast, so it can't export or serve a dashboard (see
[troubleshooting](docs/troubleshooting.md#export-errnowasm)).

Every release file is signed in the release workflow with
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

The data does not live beside `pvmt.toml`: every config on the machine shares
one database and one download cache (see
[Files and directories](docs/configuration.md#files-and-directories)).

Roads are buffered to a width. Until a city's streets are measured it takes
the mean width of each road class across other cities, which runs about 7%
high and is off by about 11% for a typical city. For a city in the United
States, measure them from public aerial imagery between the ingest and the
compute:

```
pvmt widths measure                                    # read street widths off USDA NAIP imagery, about two minutes a city
pvmt widths status --extremes extremes.csv             # what became of each city, and the widths to look at
pvmt widths review --streets extremes.csv --out review # look at those; decide keep or blank in the list
pvmt widths review --record extremes.csv               # give the decisions back
pvmt widths import                                     # store the widths; then pvmt all compute
```

`import` holds back a city with a width outside 3.5 to 25 m that has no
decision ([running it](docs/widths.md#running-it)). [Widths](docs/widths.md)
says how the widths are read, how far to trust them, and where there is no
imagery.

`pvmt forecast` prints the same deterioration and cost projections in the
terminal. The forecast is simulated whenever it is read, so tuning `[forecast]`
never needs a recompute.

## Where next

Every command documents itself: `pvmt help <command>`, or `man pvmt-<command>`
once the `.deb` is installed (the tarballs carry the same manpages).
[Configuration](docs/configuration.md) covers every `pvmt.toml` setting, and [examples](examples/README.md) holds real multi-city
configs to start from. When something fails, the error's hint has a matching
section in [troubleshooting](docs/troubleshooting.md); when a release needs
action from you, [upgrading](docs/upgrading.md) says what. The
[methodology](docs/methodology.md) explains the models behind
the dashboard (whose About tab is a short summary of it), and
[validation](docs/validation.md) tests them against published city data. To
work on the code, start with [CONTRIBUTING.md](CONTRIBUTING.md) and
[architecture](docs/architecture.md).

## License

BSD-3-Clause. See [LICENSE](LICENSE).

That license covers the code. The OpenStreetMap data `pvmt` ingests is ©
[OpenStreetMap contributors](https://www.openstreetmap.org/copyright) under
the Open Database License. A site published with `pvmt export` credits them
on its maps and About tab; keep that credit.
