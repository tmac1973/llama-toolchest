package containerapi

import (
	"context"
	"fmt"
	"sort"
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

// HubTags lists a Docker Hub repository's tags ("stilldeadcode/radiance"),
// newest first, without "latest": an instance pins a version.
func HubTags(ctx context.Context, repo string) ([]Tag, error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	var page struct {
		Results []struct {
			Name        string    `json:"name"`
			LastUpdated time.Time `json:"last_updated"`
			FullSize    int64     `json:"full_size"`
		} `json:"results"`
	}
	u := fmt.Sprintf("%s/v2/repositories/%s/tags?page_size=50&ordering=last_updated", hubBase, repo)
	if _, err := registryGet(ctx, u, "", &page); err != nil {
		return nil, fmt.Errorf("Docker Hub: %s: %w", repo, err)
	}
	var tags []Tag
	for _, r := range page.Results {
		if r.Name == "latest" || r.Name == "" {
			continue
		}
		tags = append(tags, Tag{Name: r.Name, Updated: r.LastUpdated, SizeBytes: r.FullSize})
	}
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Updated.After(tags[j].Updated) })
	return tags, nil
}
