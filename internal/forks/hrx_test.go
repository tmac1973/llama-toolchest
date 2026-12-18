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
		if r.URL.Path != "/"+hrxFile {
			t.Errorf("path %s", r.URL.Path)
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	get := func(rawURL string) (io.ReadCloser, error) {
		if rawURL != srv.URL+"/"+hrxFile {
			t.Errorf("url %s", rawURL)
		}
		return httpGet(rawURL)
	}
	if err := installHRX(dir, srv.URL+"/"+hrxFile, want, get); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("downloads = %d, want 1", hits)
	}
	got, err := os.ReadFile(HRXPath(dir))
	if err != nil || !bytes.Equal(got, body) {
		t.Fatalf("stored %q, %v", got, err)
	}
	if _, err := os.Stat(HRXPath(dir) + ".part"); !os.IsNotExist(err) {
		t.Errorf("partial left behind: %v", err)
	}
	// A matching file is not fetched again.
	if err := installHRX(dir, srv.URL+"/"+hrxFile, want, get); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("downloads after a match = %d, want 1", hits)
	}
	// A different file is replaced.
	if err := os.WriteFile(HRXPath(dir), []byte("nope"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installHRX(dir, srv.URL+"/"+hrxFile, want, get); err != nil {
		t.Fatal(err)
	}
	if hits != 2 {
		t.Fatalf("downloads after a mismatch = %d, want 2", hits)
	}
	// A bad hash leaves the previous file and removes the partial.
	if err := installHRX(dir, srv.URL+"/"+hrxFile, "deadbeef", get); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("bad hash: %v", err)
	}
	if hits != 3 {
		t.Fatalf("downloads for a bad hash = %d, want 3", hits)
	}
	got, _ = os.ReadFile(HRXPath(dir))
	if !bytes.Equal(got, body) {
		t.Errorf("bad hash replaced the library with %q", got)
	}
	if _, err := os.Stat(HRXPath(dir) + ".part"); !os.IsNotExist(err) {
		t.Errorf("partial left after a bad hash: %v", err)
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
	if err := BinarySupportsHRX(path); err == nil || !strings.Contains(err.Error(), hrxSymbol) {
		t.Errorf("build without the symbol: %v", err)
	}
	if err := BinarySupportsHRX(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing build reported HRX support")
	}
}

func TestEnvHRX(t *testing.T) {
	m := Model{Env: []string{"A=1"}, HRXLib: "/data/hrx/libamdhip64.so.7"}
	got := Env(m, Instance{}, "rocm", []int{1})
	want := []string{
		"HIP_VISIBLE_DEVICES=1", "A=1",
		"LD_PRELOAD=/data/hrx/libamdhip64.so.7", "GPU_MAX_HW_QUEUES=" + hrxMaxQueues,
	}
	if !slices.Equal(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
	// Extra environment replaces either HRX line and keeps its place.
	over := Instance{ExtraEnv: []string{"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4", "B=2"}}
	got = Env(m, over, "rocm", []int{0})
	want = []string{
		"HIP_VISIBLE_DEVICES=0", "A=1",
		"LD_PRELOAD=/other", "GPU_MAX_HW_QUEUES=4", "B=2",
	}
	if !slices.Equal(got, want) {
		t.Errorf("override env = %v, want %v", got, want)
	}
	plain := Model{Env: []string{"A=1"}}
	got = Env(plain, Instance{}, "rocm", []int{1})
	if !slices.Equal(got, []string{"HIP_VISIBLE_DEVICES=1", "A=1"}) {
		t.Errorf("no HRX env = %v", got)
	}
}
