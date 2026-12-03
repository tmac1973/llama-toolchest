package builder

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIsSharedLib(t *testing.T) {
	for name, want := range map[string]bool{
		"libllama.so":                true,
		"libggml.so.0":               true,
		"libllama-server-impl.dylib": true,
		"libggml-metal.1.0.0.dylib":  true,
		"llama-server":               false,
		"libggml.a":                  false,
		"notes.solution":             false,
	} {
		if got := isSharedLib(name); got != want {
			t.Errorf("isSharedLib(%q) = %v, want %v", name, got, want)
		}
	}
}

// A library's soname symlinks must stay symlinks in the installed build: as
// copies, ggml's backend loader dlopens libggml-hip.so as a second instance
// beside the linked libggml-hip.so.1, then unloads it, and an initializer
// that registered into the first instance leaves it calling unmapped code.
func TestInstallLibKeepsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no symlinked libraries on Windows")
	}
	src, out := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "libggml-hip.so.1.1.1"), []byte("elf"), 0o644); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"libggml-hip.so.1": "libggml-hip.so.1.1.1",
		"libggml-hip.so":   "libggml-hip.so.1",
	} {
		if err := os.Symlink(target, filepath.Join(src, link)); err != nil {
			t.Fatal(err)
		}
	}
	// A symlink out of the folder has nothing to point at once installed,
	// so it is copied.
	elsewhere := filepath.Join(t.TempDir(), "libother.so.2")
	if err := os.WriteFile(elsewhere, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(src, "libother.so")); err != nil {
		t.Fatal(err)
	}
	// An earlier install left a full copy where the symlink now goes.
	if err := os.WriteFile(filepath.Join(out, "libggml-hip.so"), []byte("stale copy"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"libggml-hip.so", "libggml-hip.so.1", "libggml-hip.so.1.1.1", "libother.so"} {
		if err := installLib(filepath.Join(src, name), filepath.Join(out, name)); err != nil {
			t.Fatalf("installLib(%s): %v", name, err)
		}
	}

	for link, want := range map[string]string{
		"libggml-hip.so.1": "libggml-hip.so.1.1.1",
		"libggml-hip.so":   "libggml-hip.so.1",
	} {
		got, err := os.Readlink(filepath.Join(out, link))
		if err != nil || got != want {
			t.Errorf("%s: link = %q, %v; want a symlink to %q", link, got, err, want)
		}
	}
	for name, want := range map[string]string{"libggml-hip.so.1.1.1": "elf", "libggml-hip.so": "elf", "libother.so": "other"} {
		if b, err := os.ReadFile(filepath.Join(out, name)); err != nil || string(b) != want {
			t.Errorf("%s reads %q, %v; want %q", name, b, err, want)
		}
	}
	if st, err := os.Lstat(filepath.Join(out, "libother.so")); err != nil || st.Mode()&os.ModeSymlink != 0 {
		t.Errorf("libother.so: want a regular file, got %v, %v", st, err)
	}
	if _, err := os.Lstat(filepath.Join(out, "libggml-hip.so.part")); !os.IsNotExist(err) {
		t.Errorf("a .part file was left behind: %v", err)
	}
}
