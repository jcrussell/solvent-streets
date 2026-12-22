// Command gendocs generates man pages and shell completion scripts for pvmt.
// It is invoked by GoReleaser as a before-hook and writes output outside
// of dist/ to avoid conflicts with GoReleaser's clean check.
package main

import (
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"

	cobradoc "github.com/spf13/cobra/doc"

	"github.com/jcrussell/solvent-streets/pkg/cmd/factory"
	"github.com/jcrussell/solvent-streets/pkg/cmd/root"
)

// The output directories, relative to the repository root. Each holds
// generated files only and is gitignored (TestOutputDirsAreIgnored).
const (
	manRel  = "manpages"
	mdRel   = "docs/reference"
	compRel = "completions"
)

var outputDirs = []string{manRel, mdRel, compRel}

func main() {
	if err := run("."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run writes the man pages, Markdown reference and completions under base.
func run(base string) error {
	cmd := root.NewCmdRoot(factory.New())
	cmd.DisableAutoGenTag = true

	// Generate man pages
	manDir := filepath.Join(base, manRel)
	if err := freshDir(manDir); err != nil {
		return err
	}

	header := &cobradoc.GenManHeader{Section: "1"}
	if err := cobradoc.GenManTree(cmd, header, manDir); err != nil {
		return fmt.Errorf("generate man pages: %w", err)
	}

	// Gzip each .1 file (Debian convention)
	manFiles, err := filepath.Glob(filepath.Join(manDir, "*.1"))
	if err != nil {
		return err
	}
	for _, path := range manFiles {
		if err := gzipFile(path); err != nil {
			return fmt.Errorf("gzip %s: %w", path, err)
		}
	}

	// Generate Markdown reference docs
	mdDir := filepath.Join(base, mdRel)
	if err := freshDir(mdDir); err != nil {
		return err
	}
	if err := cobradoc.GenMarkdownTree(cmd, mdDir); err != nil {
		return fmt.Errorf("generate markdown docs: %w", err)
	}

	// Generate shell completions
	compDir := filepath.Join(base, compRel)
	if err := freshDir(compDir); err != nil {
		return err
	}

	// Bash
	bashFile, err := os.Create(filepath.Join(compDir, "pvmt.bash"))
	if err != nil {
		return err
	}
	defer bashFile.Close()
	if err := cmd.GenBashCompletionV2(bashFile, true); err != nil {
		return fmt.Errorf("generate bash completion: %w", err)
	}

	// Zsh
	zshFile, err := os.Create(filepath.Join(compDir, "_pvmt"))
	if err != nil {
		return err
	}
	defer zshFile.Close()
	if err := cmd.GenZshCompletion(zshFile); err != nil {
		return fmt.Errorf("generate zsh completion: %w", err)
	}

	// Fish
	fishFile, err := os.Create(filepath.Join(compDir, "pvmt.fish"))
	if err != nil {
		return err
	}
	defer fishFile.Close()
	if err := cmd.GenFishCompletion(fishFile, true); err != nil {
		return fmt.Errorf("generate fish completion: %w", err)
	}

	return nil
}

// freshDir empties dir and recreates it, so a page for a command that has
// since been renamed or removed does not survive into the next package.
// Every output directory holds generated files only.
func freshDir(dir string) error {
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("clear %s: %w", dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	return nil
}

// gzipFile compresses a file in place, replacing it with a .gz version.
func gzipFile(path string) error {
	src, err := os.Open(path)
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.Create(path + ".gz")
	if err != nil {
		return err
	}
	defer dst.Close()

	gz := gzip.NewWriter(dst)
	if _, err := io.Copy(gz, src); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}

	return os.Remove(path)
}
