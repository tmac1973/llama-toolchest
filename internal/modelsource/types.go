// Package modelsource holds the types shared by the model repositories
// llama-toolchest can search and download from (HuggingFace, ModelScope).
//
// They live here rather than in one provider's package so a second
// provider does not have to import the first just to describe a search
// result. The provider packages alias these names, so existing references
// like huggingface.ModelFile keep working and mean exactly this type.
package modelsource

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os"
)

// SearchResult is one model repository returned by a search.
type SearchResult struct {
	ID        string   `json:"id"`
	Author    string   `json:"author"`
	Downloads int      `json:"downloads"`
	Likes     int      `json:"likes"`
	Tags      []string `json:"tags"`
	License   string   `json:"license,omitempty"`
}

// File is a single GGUF file (or a grouped shard set) in a repository.
type File struct {
	Filename  string   `json:"filename"`
	Size      int64    `json:"size"`
	Quant     string   `json:"quant"`
	VRAMEstGB float64  `json:"vram_est_gb"`
	Shards    []string `json:"shards,omitempty"` // all shard filenames if split; nil for single files
	// ShardSizes parallels Shards. Grouping sums the shards into Size,
	// but the individual lengths are what a header probe needs, so keep
	// them rather than paying a HEAD per shard to ask again.
	ShardSizes []int64 `json:"shard_sizes,omitempty"`
	// StreamedBytes is the part of this download that llama.cpp reads
	// from disk on demand and never makes resident (the per-layer
	// embedding table). Zero when there is none, or when it was not
	// measured — see StreamProbed.
	StreamedBytes int64 `json:"streamed_bytes,omitempty"`
	StreamProbed  bool  `json:"stream_probed,omitempty"`
	IsMMProj      bool  `json:"is_mmproj,omitempty"` // true for vision projector files
	// OID identifies the file's content on the host (HuggingFace's LFS
	// sha256; the first shard's for a split file). Empty when the host
	// gives none. Used to key cached header reads.
	OID string `json:"oid,omitempty"`
	// MainlineCopy marks a GGUF the publisher renamed to "*.gguf_file"
	// (see models.MainlineGGUFSuffix): a copy for mainline llama.cpp, saved
	// as "*.gguf".
	MainlineCopy bool `json:"mainline_copy,omitempty"`
	// HasMainlineCopy marks a file the repository also holds as a
	// MainlineCopy. The publisher keeps that copy apart because this file
	// needs their own llama.cpp build.
	HasMainlineCopy bool `json:"has_mainline_copy,omitempty"`
}

// Detail holds one repository's GGUF files.
type Detail struct {
	ID    string `json:"id"`
	Files []File `json:"files"`
	// ParamCount is the model's parameter count as the host reports it
	// (HuggingFace's gguf.total), or 0 when it does not. It lets one
	// header read describe every quant in the repository; see
	// models.GGUFMeta.DerivedFor.
	ParamCount int64 `json:"param_count,omitempty"`
}

// Source ids for the model repositories llama-toolchest can use. They are
// persisted on download records and model registry entries, so the string
// values are part of the on-disk format and must not change.
const (
	SourceHuggingFace = "hf"
	SourceModelScope  = "modelscope"
)

// KnownSource reports whether id names a source this build understands.
// The empty string is HuggingFace: every record written before a second
// source existed came from there.
func KnownSource(id string) bool {
	return id == "" || id == SourceHuggingFace || id == SourceModelScope
}

// NormalizeSource maps an empty or unrecognized source id onto
// HuggingFace, the default.
func NormalizeSource(id string) string {
	if id == SourceModelScope {
		return SourceModelScope
	}
	return SourceHuggingFace
}

// Client is what a model source must provide for the browse-and-download
// flow. Both the HuggingFace and ModelScope clients implement it, which
// is what lets the API layer pick one by source id and leave every
// downstream handler, template and struct untouched.
type Client interface {
	Search(ctx context.Context, query string) ([]SearchResult, error)
	GetModel(ctx context.Context, modelID string) (*Detail, error)
	// ModelURL is the human-facing repository page, or empty when the id
	// is not a linkable owner/name pair.
	ModelURL(modelID string) string
	// DownloadURL locates one file within a repository.
	DownloadURL(modelID, filename string) string
	// RepoFiles lists every file in a repository with its size and
	// SHA-256, for checking downloaded files against the current version.
	RepoFiles(ctx context.Context, modelID string) ([]RepoFile, error)
}

// RepoFile is one file in a repository as the host has it now.
type RepoFile struct {
	Path string
	Size int64
	// SHA256 is the file's content hash, empty when the host gives none
	// (HuggingFace has one only for files stored with Git LFS, which
	// every model file is).
	SHA256 string
	// GitOID is the Git blob SHA-1 of a file kept in plain Git, not in
	// Git LFS (HuggingFace only): small text files such as configs.
	// GitBlobSHA1 works out the same hash of a file on disk.
	GitOID string
	// Parts are set on a file that the repository has only in parts, which
	// make the file when they are put one after the other. Path is then the
	// name of the whole file, Size the size of all parts, and SHA256 is
	// empty. A host's listing never has such a file: radiance.JoinParts
	// makes them.
	Parts []RepoFile
}

// GitBlobSHA1 returns the Git blob SHA-1 of the file at path: the hash
// Git gives a file's content, which HuggingFace lists as the oid of a
// file not kept in Git LFS (RepoFile.GitOID).
func GitBlobSHA1(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	h := sha1.New()
	fmt.Fprintf(h, "blob %d\x00", info.Size())
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
