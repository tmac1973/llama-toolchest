package radconvert

import (
	"bufio"
	"bytes"
	"cmp"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// The IDs of the built-in corpora. They are stable: saved jobs and calibrations
// name them. An ID is also the name of the corpus file, and a KLD report names
// its corpus by that file.
const (
	// GeneralCorpusID is large enough to calibrate with, and the default.
	GeneralCorpusID = "general"
	// ScoreCorpusID is the default text of a KLD score. It shares no text with
	// the general corpus, because a model does best on the text it was
	// calibrated with.
	ScoreCorpusID = "score"
	// StarterCorpusID is a short one for a quick test. Saved jobs and
	// calibrations without an ID mean this one, so its text must not change.
	StarterCorpusID = "starter"
)

//go:embed corpora/*.jsonl
var builtinCorpusFiles embed.FS

// builtinCorpora are the built-in corpora, the default first.
var builtinCorpora = []struct{ id, name string }{
	{GeneralCorpusID, "Built-in general corpus"},
	{ScoreCorpusID, "Built-in score text"},
	{StarterCorpusID, "Built-in multi-domain starter corpus"},
}

// builtinCorpus returns the name and the text of a built-in corpus.
func builtinCorpus(id string) (name string, text []byte, ok bool) {
	for _, c := range builtinCorpora {
		if c.id == id {
			text, err := builtinCorpusFiles.ReadFile("corpora/" + id + ".jsonl")
			return c.name, text, err == nil
		}
	}
	return "", nil, false
}

// BuiltinCorpora returns the metadata of the built-in corpora, the default
// first.
func BuiltinCorpora() []CorpusEntry { return slices.Clone(builtinCorpusEntries()) }

var builtinCorpusEntries = sync.OnceValue(func() []CorpusEntry {
	var out []CorpusEntry
	for _, c := range builtinCorpora {
		_, text, _ := builtinCorpus(c.id)
		lines, _ := ValidateCorpusJSONL(bytes.NewReader(text))
		out = append(out, CorpusEntry{ID: c.id, Name: c.name, Kind: CorpusBundled, Lines: lines, Bytes: int64(len(text))})
	}
	return out
})

// writeBuiltinCorpus writes a built-in corpus to
// <dataDir>/radiance/convert/corpora/<id>.jsonl, so that containers can mount
// it. A file that is already there stays when it has the same text.
func writeBuiltinCorpus(dataDir, id string, text []byte) (string, error) {
	dir := CorporaDir(dataDir)
	if err := privateDir(dir); err != nil {
		return "", err
	}
	p := filepath.Join(dir, id+".jsonl")
	if onDisk, err := os.ReadFile(p); err == nil && bytes.Equal(onDisk, text) {
		return p, nil
	}
	if err := atomicfile.WriteMode(p, text, 0o600); err != nil {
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
	if err := privateDir(dir); err != nil {
		return CorpusEntry{}, err
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := atomicfile.WriteMode(p, rawJSONL, 0o600); err != nil {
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

// BlendCorpora combines a base corpus (a built-in or a stored one, "" for the
// default) with extra validated JSONL lines and saves the result as a blended corpus.
func BlendCorpora(dataDir string, store *Store, baseID string, extraJSONL []byte, newID, name string) (CorpusEntry, error) {
	if _, err := ValidateCorpusJSONL(bytes.NewReader(extraJSONL)); err != nil {
		return CorpusEntry{}, fmt.Errorf("extra prompts: %w", err)
	}
	baseID = cmp.Or(baseID, GeneralCorpusID)
	_, baseBytes, builtin := builtinCorpus(baseID)
	if !builtin {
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

// ResolveCorpusPath returns the path on disk and the name of a built-in or a
// stored corpus.
func ResolveCorpusPath(dataDir string, store *Store, id string) (string, string, error) {
	id = corpusKey(id)
	if name, text, ok := builtinCorpus(id); ok {
		p, err := writeBuiltinCorpus(dataDir, id, text)
		return p, name, err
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

// corpusKey is the ID of a corpus. Jobs and calibrations that an older
// toolchest saved without one used the starter corpus.
func corpusKey(id string) string {
	return cmp.Or(id, StarterCorpusID)
}
