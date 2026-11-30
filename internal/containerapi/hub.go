package containerapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Tag is one image tag on Docker Hub.
type Tag struct {
	Name      string
	Updated   time.Time
	SizeBytes int64
}

// hubBase is Docker Hub's API root; tests point it at a fake.
var hubBase = "https://hub.docker.com"

// hubTTL is how long a repository's tag list is kept.
const hubTTL = 10 * time.Minute

var hubCache = struct {
	sync.Mutex
	entries map[string]hubEntry
}{entries: map[string]hubEntry{}}

type hubEntry struct {
	tags []Tag
	at   time.Time
}

// HubTags lists a Docker Hub repository's tags ("stilldeadcode/radiance"),
// newest first, without "latest": an instance pins a version. The list
// is kept for 10 minutes.
func HubTags(ctx context.Context, repo string) ([]Tag, error) {
	hubCache.Lock()
	if e, ok := hubCache.entries[repo]; ok && time.Since(e.at) < hubTTL {
		hubCache.Unlock()
		return append([]Tag(nil), e.tags...), nil
	}
	hubCache.Unlock()

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	u := fmt.Sprintf("%s/v2/repositories/%s/tags?page_size=50&ordering=last_updated", hubBase, repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Docker Hub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, fmt.Errorf("Docker Hub: HTTP %d for %s: %s", resp.StatusCode, repo, msg)
	}
	var page struct {
		Results []struct {
			Name        string    `json:"name"`
			LastUpdated time.Time `json:"last_updated"`
			FullSize    int64     `json:"full_size"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page); err != nil {
		return nil, fmt.Errorf("Docker Hub: reading the tag list: %w", err)
	}
	var tags []Tag
	for _, r := range page.Results {
		if r.Name == "latest" || r.Name == "" {
			continue
		}
		tags = append(tags, Tag{Name: r.Name, Updated: r.LastUpdated, SizeBytes: r.FullSize})
	}
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Updated.After(tags[j].Updated) })
	hubCache.Lock()
	hubCache.entries[repo] = hubEntry{tags: tags, at: time.Now()}
	hubCache.Unlock()
	return append([]Tag(nil), tags...), nil
}
