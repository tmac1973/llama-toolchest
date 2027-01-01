// Package filehash keeps the SHA-256 of downloaded model files, so a
// file is read in full to hash it at most once.
//
// A model file is tens of gigabytes, and hashing one takes a minute or
// more. The downloader hashes each file as it writes it and records the
// result here; a file downloaded before that existed is hashed the first
// time something asks for its hash. A record holds the file's size and
// modification time as well, and is used only while both still match,
// so a file changed on disk by anything else is hashed again.
package filehash

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

type entry struct {
	Size    int64 `json:"size"`
	ModTime int64 `json:"mod_time"` // UnixNano
	// SHA256 is empty for a file of which only the parts are known.
	SHA256 string `json:"sha256"`
	// Parts are the hashes of the file's parts, one after the other (see
	// RecordParts).
	Parts []Part `json:"parts,omitempty"`
}

// of reports whether the entry is about the file as it is now.
func (e entry) of(info os.FileInfo) bool {
	return e.Size == info.Size() && e.ModTime == info.ModTime().UnixNano()
}

// Part is a piece of a file. A file that its repository has in parts is
// compared with them part by part, because there is no hash of the whole.
type Part struct {
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Store maps file paths to their SHA-256. Safe for concurrent use.
type Store struct {
	path string

	mu      sync.Mutex
	entries map[string]entry
}

// Open loads the store saved at path. A missing or unreadable file gives
// an empty store: every record can be rebuilt by hashing again.
func Open(path string) *Store {
	s := &Store{path: path, entries: map[string]entry{}}
	data, err := os.ReadFile(path)
	if err != nil {
		return s
	}
	if err := json.Unmarshal(data, &s.entries); err != nil {
		slog.Warn("file hash store unreadable, starting empty", "path", path, "error", err)
		s.entries = map[string]entry{}
	}
	return s
}

// Lookup returns the recorded hash of a file, if there is one and the
// file's size and modification time still match the record.
func (s *Store) Lookup(path string) (string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[path]
	if !ok || !e.of(info) || e.SHA256 == "" {
		return "", false
	}
	return e.SHA256, true
}

// Record saves the hash of a file as it is on disk now.
func (s *Store) Record(path, sha string) error {
	return s.update(path, func(e *entry) { e.SHA256 = sha })
}

// RecordParts saves the hashes of the parts of a file as it is on disk now.
func (s *Store) RecordParts(path string, parts []Part) error {
	return s.update(path, func(e *entry) { e.Parts = parts })
}

// update changes the record of a file. A record of what the file was before
// is not kept.
func (s *Store) update(path string, change func(*entry)) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[path]
	if !e.of(info) {
		e = entry{Size: info.Size(), ModTime: info.ModTime().UnixNano()}
	}
	change(&e)
	s.entries[path] = e
	return s.saveLocked()
}

// LookupParts returns the recorded hashes of a file's parts of these sizes,
// as Lookup does for the whole file.
func (s *Store) LookupParts(path string, sizes []int64) ([]string, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[path]
	if !ok || !e.of(info) || len(e.Parts) == 0 || len(e.Parts) != len(sizes) {
		return nil, false
	}
	sums := make([]string, len(sizes))
	for i, p := range e.Parts {
		if p.Size != sizes[i] {
			return nil, false
		}
		sums[i] = p.SHA256
	}
	return sums, true
}

// HashParts is Hash for the parts of a file: the SHA-256 of its first
// sizes[0] bytes, of the sizes[1] bytes after them, and so on.
func (s *Store) HashParts(ctx context.Context, path string, sizes []int64, progress func(done int64)) ([]string, error) {
	if sums, ok := s.LookupParts(path, sizes); ok {
		return sums, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var start int64
	sums := make([]string, len(sizes))
	parts := make([]Part, len(sizes))
	for i, size := range sizes {
		base := start
		sum, n, err := hashReader(ctx, io.NewSectionReader(f, start, size), func(done int64) {
			if progress != nil {
				progress(base + done)
			}
		})
		if err != nil {
			return nil, err
		}
		if n != size {
			return nil, io.ErrUnexpectedEOF
		}
		start += size
		sums[i], parts[i] = sum, Part{Size: size, SHA256: sum}
	}
	if err := s.RecordParts(path, parts); err != nil {
		slog.Warn("file hashes not saved", "path", path, "error", err)
	}
	return sums, nil
}

// Hash returns a file's SHA-256, from the record when it is still valid
// and otherwise by reading the file, which is then recorded. progress,
// when set, is called with the bytes read so far.
func (s *Store) Hash(ctx context.Context, path string, progress func(done int64)) (string, error) {
	if sha, ok := s.Lookup(path); ok {
		return sha, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sha, _, err := hashReader(ctx, f, progress)
	if err != nil {
		return "", err
	}
	if err := s.Record(path, sha); err != nil {
		slog.Warn("file hash not saved", "path", path, "error", err)
	}
	return sha, nil
}

// hashReader reads r to its end and returns its SHA-256 and its length.
func hashReader(ctx context.Context, r io.Reader, progress func(done int64)) (string, int64, error) {
	h := sha256.New()
	buf := make([]byte, 1<<20)
	var done int64
	for {
		if err := ctx.Err(); err != nil {
			return "", done, err
		}
		n, readErr := r.Read(buf)
		if n > 0 {
			h.Write(buf[:n])
			done += int64(n)
			if progress != nil {
				progress(done)
			}
		}
		if readErr == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), done, nil
		}
		if readErr != nil {
			return "", done, readErr
		}
	}
}

func (s *Store) saveLocked() error {
	// Records for files that are gone are dropped here, so the store
	// does not keep every file ever downloaded.
	for p := range s.entries {
		if _, err := os.Stat(p); os.IsNotExist(err) {
			delete(s.entries, p)
		}
	}
	data, err := json.MarshalIndent(s.entries, "", "  ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, data)
}
