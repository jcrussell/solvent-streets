// Command libsgen vendors the pages' third-party libraries (export.Libs) from
// node_modules. `go generate ./internal/export` runs it, and `make build`
// runs that. It:
//
//   - copies each library's dist file into internal/export/vendor/, which the
//     binary embeds (gitignored);
//   - writes the packages' license texts there as export.LibLicensesFile, a
//     section per package headed by its name;
//   - writes internal/export/libs_gen.go, the installed version and SRI hash
//     of each library (committed: a binary built without node_modules points
//     the pages at the pinned CDN copies).
//
// Without node_modules, or with a library's package not installed, it warns
// and changes nothing, so the build falls back to the CDN. A file missing
// from an installed package is an error: a partial set would build a binary
// whose export refuses to run. So is a package whose installed version is
// not the one package-lock.json locks: pinning a stale node_modules would
// move libs_gen.go back to an old version.
package main

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jcrussell/solvent-streets/internal/export"
)

func main() {
	if err := run("."); err != nil {
		fmt.Fprintln(os.Stderr, "libsgen:", err)
		os.Exit(1)
	}
}

// run vendors the libraries for the export package in dir.
func run(dir string) error {
	modules, err := findNodeModules(dir)
	if err != nil {
		return err
	}
	if modules == "" {
		fmt.Fprintln(os.Stderr, "libsgen: warning: node_modules missing (run 'npm ci'); the site will load its libraries from their CDN")
		return nil
	}
	libs := export.Libs()
	var pkgs []string
	for _, l := range libs {
		if !slices.Contains(pkgs, l.Pkg) {
			pkgs = append(pkgs, l.Pkg)
		}
	}
	// A package not installed at all is node_modules from before it was
	// added: like no node_modules, the build falls back to the CDN.
	for _, pkg := range pkgs {
		if _, err := os.Stat(filepath.Join(modules, pkg)); errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "libsgen: warning: node_modules/%s missing (run 'npm ci'); the site will load its libraries from their CDN\n", pkg)
			return nil
		}
	}
	versions, err := installedVersions(modules, pkgs)
	if err != nil {
		return err
	}

	vendor := filepath.Join(dir, "vendor")
	integrity := map[string]string{}
	for _, l := range libs {
		data, err := os.ReadFile(filepath.Join(modules, l.Pkg, l.Dist))
		if err != nil {
			return fmt.Errorf("%w; fix export.libs or the package version", err)
		}
		if err := os.WriteFile(filepath.Join(vendor, l.File()), data, 0o644); err != nil {
			return err
		}
		sum := sha512.Sum384(data)
		integrity[l.Pkg+"/"+l.Dist] = "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
	}

	licenses, err := licenseFile(modules, pkgs)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(vendor, export.LibLicensesFile), licenses, 0o644); err != nil {
		return err
	}
	src, err := pinsFile(versions, integrity)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "libs_gen.go"), src, 0o644)
}

// findNodeModules is the node_modules directory of the module dir is in, or
// "" when it has none.
func findNodeModules(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, "go.mod")); err == nil {
			modules := filepath.Join(d, "node_modules")
			if _, err := os.Stat(modules); errors.Is(err, fs.ErrNotExist) {
				return "", nil
			}
			return modules, nil
		}
		if filepath.Dir(d) == d {
			return "", fmt.Errorf("no go.mod above %s", abs)
		}
	}
}

// installedVersions is the installed version of each of pkgs. A version
// other than the one package-lock.json (beside node_modules) locks is an
// error: node_modules is stale, and pinning it would move libs_gen.go back
// to an old version.
func installedVersions(modules string, pkgs []string) (map[string]string, error) {
	locked, err := lockedVersions(filepath.Join(filepath.Dir(modules), "package-lock.json"))
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	for _, pkg := range pkgs {
		v, err := packageVersion(filepath.Join(modules, pkg))
		if err != nil {
			return nil, err
		}
		if want, ok := locked[pkg]; ok && want != v {
			return nil, fmt.Errorf("node_modules/%s is %s, but package-lock.json locks %s; run 'npm ci'", pkg, v, want)
		}
		versions[pkg] = v
	}
	return versions, nil
}

// lockedVersions is the version package-lock.json at path locks for each
// installed package, by name; none when there is no lockfile.
func lockedVersions(path string) (map[string]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var lock struct {
		Packages map[string]struct {
			Version string `json:"version"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(raw, &lock); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := map[string]string{}
	for k, p := range lock.Packages {
		if name, ok := strings.CutPrefix(k, "node_modules/"); ok {
			out[name] = p.Version
		}
	}
	return out, nil
}

// packageVersion is the version in an installed package's package.json.
func packageVersion(pkgDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(pkgDir, "package.json"))
	if err != nil {
		return "", err
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pkg); err != nil {
		return "", fmt.Errorf("%s: %w", pkgDir, err)
	}
	return pkg.Version, nil
}

// licenseFile is the license text of each package, a section per package
// headed by its name.
func licenseFile(modules string, pkgs []string) ([]byte, error) {
	const rule = "========================================"
	var b bytes.Buffer
	b.WriteString("Licenses of the third-party libraries this site and pvmt carry.\n")
	for _, pkg := range pkgs {
		matches, err := filepath.Glob(filepath.Join(modules, pkg, "LICENSE*"))
		if err != nil {
			return nil, err
		}
		if len(matches) != 1 {
			return nil, fmt.Errorf("%s: want one LICENSE file, found %d", pkg, len(matches))
		}
		text, err := os.ReadFile(matches[0])
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n", rule, pkg, rule)
		b.Write(text)
	}
	return b.Bytes(), nil
}

// pinsFile is libs_gen.go for the versions by package and the SRI hashes by
// Pkg + "/" + Dist.
func pinsFile(versions, integrity map[string]string) ([]byte, error) {
	var b strings.Builder
	b.WriteString("// Code generated by libsgen from node_modules; DO NOT EDIT.\n\npackage export\n\n")
	b.WriteString("// libVersions is each lib package's installed version.\nvar libVersions = map[string]string{\n")
	for _, k := range slices.Sorted(maps.Keys(versions)) {
		fmt.Fprintf(&b, "\t%q: %q,\n", k, versions[k])
	}
	b.WriteString("}\n\n// libIntegrity is each lib file's SRI hash, keyed by Pkg + \"/\" + Dist.\nvar libIntegrity = map[string]string{\n")
	for _, k := range slices.Sorted(maps.Keys(integrity)) {
		fmt.Fprintf(&b, "\t%q: %q,\n", k, integrity[k])
	}
	b.WriteString("}\n")
	return format.Source([]byte(b.String()))
}
