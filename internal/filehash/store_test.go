package filehash

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// Hash reads a file once, saves the result, and a store opened again
// from disk answers without reading the file.
func TestHashIsSavedAndReused(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.gguf")
	if err := os.WriteFile(file, []byte("model bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	storePath := filepath.Join(dir, "cache", "hashes.json")
	s := Open(storePath)
	var read int64
	got, err := s.Hash(context.Background(), file, func(done int64) { read = done })
	if err != nil {
		t.Fatal(err)
	}
	if got != sum("model bytes") {
		t.Errorf("hash = %s, want %s", got, sum("model bytes"))
	}
	if read != int64(len("model bytes")) {
		t.Errorf("progress reported %d bytes, want %d", read, len("model bytes"))
	}

	again := Open(storePath)
	if sha, ok := again.Lookup(file); !ok || sha != got {
		t.Errorf("reopened store Lookup = %q, %v; want the saved hash", sha, ok)
	}
}

// A file changed after its hash was recorded is not given the old hash.
func TestLookupIgnoresAChangedFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.gguf")
	os.WriteFile(file, []byte("old"), 0o644)
	s := Open(filepath.Join(dir, "hashes.json"))
	if err := s.Record(file, sum("old")); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, []byte("new"), 0o644)
	later := time.Now().Add(time.Minute)
	os.Chtimes(file, later, later)
	if _, ok := s.Lookup(file); ok {
		t.Fatal("Lookup returned the hash of the old contents")
	}
	got, err := s.Hash(context.Background(), file, nil)
	if err != nil || got != sum("new") {
		t.Errorf("Hash = %s, %v; want the hash of the new contents", got, err)
	}
}

// The hashes of a file's parts are recorded beside that of the whole file,
// and count only for parts of the same sizes and an unchanged file.
func TestHashParts(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "m.rad")
	os.WriteFile(file, []byte("part onepart two and"), 0o644)
	storePath := filepath.Join(dir, "hashes.json")
	s := Open(storePath)
	sizes := []int64{8, 12}
	if _, ok := s.LookupParts(file, sizes); ok {
		t.Error("parts known before the file was read")
	}
	var read int64
	sums, err := s.HashParts(context.Background(), file, sizes, func(done int64) { read = done })
	if err != nil || len(sums) != 2 || sums[0] != sum("part one") || sums[1] != sum("part two and") {
		t.Fatalf("HashParts = %q, %v", sums, err)
	}
	if read != 20 {
		t.Errorf("progress reported %d bytes, want 20", read)
	}
	if sha, ok := s.Lookup(file); ok {
		t.Errorf("the hash of the whole file is %q, and it was not read", sha)
	}
	if _, err := s.Hash(context.Background(), file, nil); err != nil {
		t.Fatal(err)
	}

	again := Open(storePath)
	if got, ok := again.LookupParts(file, sizes); !ok || got[1] != sums[1] {
		t.Errorf("reopened store: %q, %v", got, ok)
	}
	if _, ok := again.Lookup(file); !ok {
		t.Error("reopened store: the hash of the whole file is gone")
	}
	for _, other := range [][]int64{{12, 8}, {20}, nil} {
		if got, ok := again.LookupParts(file, other); ok {
			t.Errorf("parts of %v: %q", other, got)
		}
	}
	later := time.Now().Add(time.Minute)
	os.Chtimes(file, later, later)
	if _, ok := again.LookupParts(file, sizes); ok {
		t.Error("the parts of a file that changed are still known")
	}
	if _, err := again.HashParts(context.Background(), file, []int64{8, 100}, nil); err == nil {
		t.Error("parts longer than the file: no error")
	}
}
