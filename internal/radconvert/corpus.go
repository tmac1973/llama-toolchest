package radconvert

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// StarterCorpusID is the stable identifier of the bundled multi-domain corpus.
const StarterCorpusID = "starter"

//go:embed corpora/starter.jsonl
var starterCorpusBytes []byte

// StarterCorpusEntry returns metadata for the embedded starter corpus.
func StarterCorpusEntry() CorpusEntry {
	lines, _ := ValidateCorpusJSONL(bytes.NewReader(starterCorpusBytes))
	return CorpusEntry{
		ID:    StarterCorpusID,
		Name:  "Built-in multi-domain starter corpus",
		Kind:  CorpusBundled,
		Lines: lines,
		Bytes: int64(len(starterCorpusBytes)),
	}
}

// EnsureStarterCorpusFile materializes the embedded starter corpus to
// <dataDir>/radiance/convert/corpora/starter.jsonl so containers can mount it.
func EnsureStarterCorpusFile(dataDir string) (string, error) {
	dir := CorporaDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "starter.jsonl")
	if info, err := os.Stat(p); err == nil && info.Size() == int64(len(starterCorpusBytes)) {
		return p, nil
	}
	if err := atomicfile.WriteMode(p, starterCorpusBytes, 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// ValidateCorpusJSONL checks that every non-empty line is valid JSON containing
// a non-empty string "prompt" field (and optional "score_from" / "source").
func ValidateCorpusJSONL(r io.Reader) (int, error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	lineNo := 0
	count := 0
	for sc.Scan() {
		lineNo++
		text := strings.TrimSpace(sc.Text())
		if text == "" {
			continue
		}
		var obj map[string]any
		if err := json.Unmarshal([]byte(text), &obj); err != nil {
			return 0, fmt.Errorf("line %d: invalid JSON: %w", lineNo, err)
		}
		p, ok := obj["prompt"].(string)
		if !ok || strings.TrimSpace(p) == "" {
			return 0, fmt.Errorf("line %d: missing non-empty string \"prompt\" field", lineNo)
		}
		count++
	}
	if err := sc.Err(); err != nil {
		return 0, fmt.Errorf("read corpus: %w", err)
	}
	if count == 0 {
		return 0, errors.New("corpus contains no prompts")
	}
	return count, nil
}

// SaveCustomCorpus validates rawJSONL, writes it under <dataDir>/radiance/convert/corpora/,
// and persists its metadata in store.
func SaveCustomCorpus(dataDir string, store *Store, id, name, kind string, rawJSONL []byte) (CorpusEntry, error) {
	lines, err := ValidateCorpusJSONL(bytes.NewReader(rawJSONL))
	if err != nil {
		return CorpusEntry{}, err
	}
	if kind != CorpusCustom && kind != CorpusBlended {
		kind = CorpusCustom
	}
	dir := CorporaDir(dataDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return CorpusEntry{}, err
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := atomicfile.WriteMode(p, rawJSONL, 0o644); err != nil {
		return CorpusEntry{}, err
	}
	entry := CorpusEntry{
		ID:        id,
		Name:      strings.TrimSpace(name),
		Kind:      kind,
		Lines:     lines,
		Bytes:     int64(len(rawJSONL)),
		Path:      p,
		CreatedAt: time.Now().UTC(),
	}
	if entry.Name == "" {
		entry.Name = id
	}
	if store != nil {
		if err := store.AddCorpus(entry); err != nil {
			_ = os.Remove(p)
			return CorpusEntry{}, err
		}
	}
	return entry, nil
}

// BlendCorpora combines a base corpus (StarterCorpusID or a stored corpus ID)
// with extra validated JSONL lines and saves the result as a blended corpus.
func BlendCorpora(dataDir string, store *Store, baseID string, extraJSONL []byte, newID, name string) (CorpusEntry, error) {
	if _, err := ValidateCorpusJSONL(bytes.NewReader(extraJSONL)); err != nil {
		return CorpusEntry{}, fmt.Errorf("extra prompts: %w", err)
	}
	var baseBytes []byte
	if baseID == "" || baseID == StarterCorpusID {
		baseBytes = starterCorpusBytes
	} else {
		if store == nil {
			return CorpusEntry{}, fmt.Errorf("base corpus %q not found", baseID)
		}
		entry, err := store.Corpus(baseID)
		if err != nil {
			return CorpusEntry{}, err
		}
		b, err := os.ReadFile(entry.Path)
		if err != nil {
			return CorpusEntry{}, err
		}
		baseBytes = b
	}
	var combined bytes.Buffer
	combined.Write(bytes.TrimRight(baseBytes, "\r\n"))
	combined.WriteByte('\n')
	combined.Write(bytes.TrimSpace(extraJSONL))
	combined.WriteByte('\n')
	return SaveCustomCorpus(dataDir, store, newID, name, CorpusBlended, combined.Bytes())
}

// ResolveCorpusPath returns the on-disk path for StarterCorpusID or a stored corpus ID.
func ResolveCorpusPath(dataDir string, store *Store, id string) (string, string, error) {
	if id == "" || id == StarterCorpusID {
		p, err := EnsureStarterCorpusFile(dataDir)
		return p, StarterCorpusEntry().Name, err
	}
	if store == nil {
		return "", "", ErrNotFound
	}
	c, err := store.Corpus(id)
	if err != nil {
		return "", "", err
	}
	return c.Path, c.Name, nil
}
