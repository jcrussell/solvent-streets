// Command wasmgen builds the dashboard's forecast WASM into
// internal/export/wasm/, which the binary embeds. `go generate
// ./internal/export` runs it, and `make build` runs that. It compiles
// cmd/wasm/pvmt for js/wasm as pvmt.wasm, and copies the toolchain's
// wasm_exec.js beside it, so the loader always matches the compiler that
// built the module. Both files are gitignored.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
)

const wasmPkg = "github.com/jcrussell/solvent-streets/cmd/wasm/pvmt"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, "wasm")
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "wasmgen:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, dir string) error {
	build := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", filepath.Join(dir, "pvmt.wasm"), wasmPkg)
	build.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build %s for js/wasm: %w", wasmPkg, err)
	}
	out, err := exec.CommandContext(ctx, "go", "env", "GOROOT").Output()
	if err != nil {
		return fmt.Errorf("go env GOROOT: %w", err)
	}
	return copyExecJS(strings.TrimSpace(string(out)), dir)
}

// copyExecJS copies goroot's lib/wasm/wasm_exec.js into dir as a 0644 file.
// It writes a new file rather than over the old one: a module-cache
// toolchain's GOROOT is read-only, and a copy that kept that 0444 mode would
// fail the next write.
func copyExecJS(goroot, dir string) error {
	data, err := os.ReadFile(filepath.Join(goroot, "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		return fmt.Errorf("read wasm_exec.js: %w", err)
	}
	dst := filepath.Join(dir, "wasm_exec.js")
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("replace %s: %w", dst, err)
	}
	if err := os.WriteFile(dst, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", dst, err)
	}
	return nil
}
