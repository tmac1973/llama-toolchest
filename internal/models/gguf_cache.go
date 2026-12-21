package models

import (
	"os"
	"sync"
	"time"
)

// ggufMetaEntry is one file's parsed header, kept with the size and time
// the file had when it was read.
type ggufMetaEntry struct {
	size int64
	mod  time.Time
	meta *GGUFMeta // nil when the header could not be parsed
}

// ggufMetas caches ParseGGUFMeta by path. An entry is used while the
// file's size and modification time are unchanged.
var ggufMetas sync.Map // path -> ggufMetaEntry

// cachedGGUFMeta is ParseGGUFMeta, read once for each version of the
// file: the model list reads every projector on each request, and the
// VRAM estimate reads a drafter's header for every plan Autoconfigure
// tries. It returns nil when the file is missing or its header cannot be
// parsed. A failed parse is cached too, until the file changes. The
// result is shared between callers: do not change it. Safe for
// concurrent use.
func cachedGGUFMeta(path string) *GGUFMeta {
	fi, err := os.Stat(path)
	if err != nil {
		return nil
	}
	if e, ok := ggufMetas.Load(path); ok {
		if e := e.(ggufMetaEntry); e.size == fi.Size() && e.mod.Equal(fi.ModTime()) {
			return e.meta
		}
	}
	meta, err := ParseGGUFMeta(path)
	if err != nil {
		meta = nil
	}
	ggufMetas.Store(path, ggufMetaEntry{fi.Size(), fi.ModTime(), meta})
	return meta
}
