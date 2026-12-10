# Vendored browser libraries

`make vendor` (run by `make build`) copies the pages' third-party libraries,
listed in `../libs.go`, here from `node_modules` (`npm ci`), and writes their
license texts beside them as `THIRD-PARTY-LICENSES.txt`. They are generated
and gitignored; this README is the directory's one tracked file, so
`//go:embed vendor` in `../assets.go` compiles without them. A binary built
with them serves the libraries, and their licenses, from the site itself, so
a site loads without reaching a CDN; one built without them points the pages
at the pinned CDN copies instead.
