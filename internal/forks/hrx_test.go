package forks

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAvalonOffersHRX(t *testing.T) {
	av, ok := Find("avalon")
	if !ok || !av.HRX {
		t.Fatalf("avalon HRX = %v, ok %v", av.HRX, ok)
	}
	amp, ok := Find("llamampere")
	if !ok || amp.HRX {
		t.Fatalf("llamampere HRX = %v, ok %v", amp.HRX, ok)
	}
}

func TestInstallHRX(t *testing.T) {
	body := []byte("hrx-library-bytes")
	sum := sha256.Sum256(body)
	want := hex.EncodeToString(sum[:])
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path != "/libamdhip64.so.7" {
			t.Errorf("path %s", r.URL.Path)
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	spec := HRXSpec{Tag: "hrx-test", SHA256: want, File: "libamdhip64.so.7", URL: srv.URL + "/libamdhip64.so.7"}
	get := func(rawURL string) (io.ReadCloser, error) {
		if rawURL != spec.URL {
			t.Errorf("url %s", rawURL)
		}
		return httpGet(rawURL)
	}
	if err := installHRX(dir, spec, get); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("downloads = %d, want 1", hits)
	}
	got, err := os.ReadFile(HRXPath(dir, spec))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("stored %q, %v", got, err)
	}
	if parts := hrxParts(t, dir, spec); len(parts) != 0 {
		t.Errorf("partial left behind: %v", parts)
	}
	// A matching file is not fetched again.
	if err := installHRX(dir, spec, get); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("downloads after a match = %d, want 1", hits)
	}
	// A different file is replaced.
	if err := os.WriteFile(HRXPath(dir, spec), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installHRX(dir, spec, get); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("downloads after a mismatch = %d, want 2", hits)
	}
	// A bad hash leaves the previous file and removes the partial.
	bad := spec
	bad.SHA256 = "deadbeef"
	if err := installHRX(dir, bad, get); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("bad hash: %v", err)
	}
	if hits != 3 {
		t.Fatalf("downloads for a bad hash = %d, want 3", hits)
	}
	got, _ = os.ReadFile(HRXPath(dir, spec))
	if !bytes.Equal(got, body) {
		t.Errorf("bad hash replaced the library with %q", got)
	}
	if parts := hrxParts(t, dir, spec); len(parts) != 0 {
		t.Errorf("partial left after a bad hash: %v", parts)
	}
}

// hrxParts lists the temporary download files left next to spec's library.
func hrxParts(t *testing.T, dir string, spec HRXSpec) []string {
	t.Helper()
	parts, err := filepath.Glob(HRXPath(dir, spec) + ".*.part")
	if err != nil {
		t.Fatal(err)
	}
	return parts
}

const hrxInstaller = `
REPO_URL=https://github.com/freriadoc/Avalon
# HRX_TAG is the release the launcher preloads.
HRX_TAG=hrx-avalon-1213
HRX_SHA256=eb68267d2f32e2430efddbaf618796f9f52bda0f708b475eea9b594c4008806b
curl -fsSL -o "$HRX_LIB.part" "$REPO_URL/releases/download/$HRX_TAG/libamdhip64.so.7"
`

func TestParseHRXInstaller(t *testing.T) {
	spec, ok, err := ParseHRXInstaller(hrxInstaller)
	if err != nil || !ok {
		t.Fatalf("parse: ok %v, %v", ok, err)
	}
	if spec.Tag != "hrx-avalon-1213" || spec.File != "libamdhip64.so.7" ||
		spec.URL != "https://github.com/freriadoc/Avalon/releases/download/hrx-avalon-1213/libamdhip64.so.7" ||
		spec.SHA256 != "eb68267d2f32e2430efddbaf618796f9f52bda0f708b475eea9b594c4008806b" {
		t.Fatalf("spec = %+v", spec)
	}
	if _, ok, err := ParseHRXInstaller("REPO_URL=https://github.com/freriadoc/Avalon\n"); err != nil || ok {
		t.Fatalf("no tag: ok %v, %v", ok, err)
	}
	if _, _, err := ParseHRXInstaller("HRX_TAG=hrx-avalon-1213\n"); err == nil {
		t.Fatal("a tag without a hash and a file was accepted")
	}
	quoted := strings.Replace(hrxInstaller, "HRX_TAG=hrx-avalon-1213", `HRX_TAG="hrx-avalon-9999"`, 1)
	quoted = strings.Replace(quoted, "hrx-avalon-1213/libamdhip64.so.7", "hrx-avalon-9999/libamdhip64.so.7", 1)
	// The file name is taken from $HRX_TAG in the curl line, not from the tag value.
	spec, ok, err = ParseHRXInstaller(quoted)
	if err != nil || !ok || spec.Tag != "hrx-avalon-9999" {
		t.Fatalf("quoted tag: ok %v, %+v, %v", ok, spec, err)
	}
}

func TestRecordHRXSpec(t *testing.T) {
	src, out := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "install.sh"), []byte(hrxInstaller), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, ok, err := RecordHRXSpec(src, out)
	if err != nil || !ok || spec.Tag != "hrx-avalon-1213" {
		t.Fatalf("record: ok %v, %+v, %v", ok, spec, err)
	}
	got, err := ReadHRXSpec(out)
	if err != nil || got != spec {
		t.Fatalf("read %+v, %v", got, err)
	}
	// A later compile that names another release records that one.
	next := strings.ReplaceAll(hrxInstaller, "hrx-avalon-1213", "hrx-avalon-9999")
	if err := os.WriteFile(filepath.Join(src, "install.sh"), []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	spec, ok, err = RecordHRXSpec(src, out)
	if err != nil || !ok || spec.Tag != "hrx-avalon-9999" {
		t.Fatalf("second record: ok %v, %+v, %v", ok, spec, err)
	}
	if _, err := ReadHRXSpec(t.TempDir()); err == nil {
		t.Fatal("a build with no record was accepted")
	}
}

func TestHTTPGetFollowsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/go" {
			http.Redirect(w, r, "/file", http.StatusFound)
			return
		}
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	rc, err := httpGet(srv.URL + "/go")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	got, _ := io.ReadAll(rc)
	if string(got) != "ok" {
		t.Errorf("body %q", got)
	}
}

func TestHRXReady(t *testing.T) {
	av, _ := Find("avalon")
	amp, _ := Find("llamampere")
	on := Instance{HRX: true}
	if err := av.HRXReady(Instance{}, "rocm", 1); err != nil {
		t.Errorf("switch off: %v", err)
	}
	if err := av.HRXReady(on, "rocm", 1); err != nil {
		t.Errorf("one ROCm GPU: %v", err)
	}
	if err := av.HRXReady(on, "cuda", 1); err == nil || !strings.Contains(err.Error(), "ROCm") {
		t.Errorf("cuda: %v", err)
	}
	if err := av.HRXReady(on, "rocm", 2); err == nil || !strings.Contains(err.Error(), "one GPU") {
		t.Errorf("two GPUs: %v", err)
	}
	if err := amp.HRXReady(on, "cuda", 1); err == nil || !strings.Contains(err.Error(), "no HRX") {
		t.Errorf("other fork: %v", err)
	}
}

func TestBinarySupportsHRX(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "llama-server")
	// The symbol straddles the 64 KiB read.
	pad := bytes.Repeat([]byte("a"), 64*1024-8)
	raw := append(pad, []byte(hrxSymbol)...)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := BinarySupportsHRX(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("no hrx here"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A note beside the executable is not a library, so it does not count.
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte(hrxSymbol), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := BinarySupportsHRX(path); err == nil || !strings.Contains(err.Error(), hrxSymbol) {
		t.Errorf("build without the symbol: %v", err)
	}
	// The live Avalon layout: llama-server is a small launcher and the
	// hook is in the versioned HIP library. Soname links point at it.
	lib := filepath.Join(dir, "libggml-hip.so.0.28.0")
	libPad := bytes.Repeat([]byte("b"), 64*1024-4)
	if err := os.WriteFile(lib, append(libPad, []byte(hrxSymbol)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "libggml-cpu.so.0.28.0"), []byte("cpu"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"libggml-hip.so", "libggml-hip.so.0"} {
		if err := os.Symlink("libggml-hip.so.0.28.0", filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	if err := BinarySupportsHRX(path); err != nil {
		t.Fatal(err)
	}
	if err := BinarySupportsHRX(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing build reported HRX support")
	}
}

func TestEnvHRX(t *testing.T) {
	m := Model{Env: []string{"A=1"}, HRXLib: "/data/hrx/libamdhip64.so.7"}
	got := Env(m, Instance{}, "rocm", []int{1}, nil)
	want := []string{
		"HIP_VISIBLE_DEVICES=1", "A=1",
		"LD_PRELOAD=/data/hrx/libamdhip64.so.7", "GPU_MAX_HW_QUEUES=" + hrxMaxQueues,
	}
	if !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
	// Extra environment replaces either HRX line and keeps its place.
	over := Instance{ExtraEnv: []string{"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4", "B=2"}}
	got = Env(m, over, "rocm", []int{0}, nil)
	want = []string{
		"HIP_VISIBLE_DEVICES=0", "A=1",
		"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4", "B=2",
	}
	if !slices.Equal(got, want) {
		t.Errorf("override env = %v, want %v", got, want)
	}
	plain := Model{Env: []string{"A=1"}}
	got = Env(plain, Instance{}, "rocm", []int{1}, nil)
	if !slices.Equal(got, []string{"HIP_VISIBLE_DEVICES=1", "A=1"}) {
		t.Errorf("no HRX env = %v", got)
	}
}
