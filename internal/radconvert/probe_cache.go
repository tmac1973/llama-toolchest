package radconvert

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// probeCache caches ImageInfo by OCI image ID (SHA-256) in memory and
// under <dataDir>/radiance/convert/image-cache/<image-id>.json.
type probeCache struct {
	mu  sync.Mutex
	mem map[string]ImageInfo
}

var defaultProbeCache = &probeCache{mem: map[string]ImageInfo{}}

// normalizeImageID strips the "sha256:" prefix and any path-unsafe
// characters so an OCI image ID can be used directly as a filename.
func normalizeImageID(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "sha256:")
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (c *probeCache) get(cacheDir, imageID string) (ImageInfo, bool) {
	key := normalizeImageID(imageID)
	if key == "" {
		return ImageInfo{}, false
	}
	c.mu.Lock()
	if info, ok := c.mem[key]; ok {
		c.mu.Unlock()
		return info, true
	}
	c.mu.Unlock()

	if cacheDir == "" {
		return ImageInfo{}, false
	}
	raw, err := os.ReadFile(filepath.Join(cacheDir, key+".json"))
	if err != nil {
		return ImageInfo{}, false
	}
	var info ImageInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return ImageInfo{}, false
	}
	if info.SchemaVersion < probeSchemaVersion {
		return ImageInfo{}, false
	}
	// Re-parse cached recipe contents so newly added metadata fields (e.g.
	// SuggestedDraftRepo, ExtraSetFlags) populate without re-probing the image.
	for i, r := range info.Recipes {
		if r.Content != "" {
			info.Recipes[i] = ParseStockRecipe(r.Name, r.Path, r.Content)
		}
	}
	c.mu.Lock()
	c.mem[key] = info
	c.mu.Unlock()
	return info, true
}

func (c *probeCache) set(cacheDir, imageID string, info ImageInfo) {
	key := normalizeImageID(imageID)
	if key == "" {
		return
	}
	c.mu.Lock()
	c.mem[key] = info
	c.mu.Unlock()

	if cacheDir == "" {
		return
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return
	}
	raw, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return
	}
	_ = atomicfile.WriteMode(filepath.Join(cacheDir, key+".json"), raw, 0o644)
}

// resetProbeCache clears the in-memory probe cache (tests only).
func resetProbeCache() {
	defaultProbeCache.mu.Lock()
	defaultProbeCache.mem = map[string]ImageInfo{}
	defaultProbeCache.mu.Unlock()
}
