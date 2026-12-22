package main

import (
	"os"
	"path/filepath"
	"testing"
)

// A wasm_exec.js left read-only by an earlier copy from a module-cache
// GOROOT is replaced, not written through, and the new file is 0644.
func TestCopyExecJS_ReplacesAReadOnlyCopy(t *testing.T) {
	goroot, dir := t.TempDir(), t.TempDir()
	src := filepath.Join(goroot, "lib", "wasm")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "wasm_exec.js"), []byte("new"), 0o444); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "wasm_exec.js")
	if err := os.WriteFile(dst, []byte("old"), 0o444); err != nil {
		t.Fatal(err)
	}

	if err := copyExecJS(goroot, dir); err != nil {
		t.Fatalf("copyExecJS: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dst)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new" || info.Mode().Perm() != 0o644 {
		t.Errorf("wasm_exec.js = %q mode %v, want %q mode 0644", got, info.Mode().Perm(), "new")
	}
}
