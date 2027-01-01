package huggingface

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"time"
)

// TaggedModel is a repository found by its tag (SearchTag).
type TaggedModel struct {
	ID        string
	Downloads int
	Likes     int
	// PipelineTag is the repo's task, "text-generation"; empty when the
	// repo does not name one.
	PipelineTag string
	// Gated is true when the repo asks users to accept its terms.
	Gated        bool
	LastModified time.Time
	CreatedAt    time.Time
	// Tags are the repo's tags, Files the paths of its files.
	Tags  []string
	Files []string
}

// Tag search sort orders.
const (
	SortDownloads = "downloads"
	SortLikes     = "likes"
	SortRecent    = "lastModified"
)

// TagSearch is what SearchTag looks for: the repositories that carry Tag.
type TagSearch struct {
	Tag string
	// Query narrows by name, and Author to the repositories of one user or
	// organisation, spelled as on the Hub. Both can be empty.
	Query, Author string
	// Sort is one of the sort orders above; anything else is SortDownloads.
	Sort  string
	Limit int
}

// SearchTag lists the repositories that s looks for, most downloaded, most
// liked or most recently changed first. Unlike Search it does not ask for
// GGUF files.
func (c *Client) SearchTag(ctx context.Context, s TagSearch) ([]TaggedModel, error) {
	switch s.Sort {
	case SortDownloads, SortLikes, SortRecent:
	default:
		s.Sort = SortDownloads
	}
	q := url.Values{}
	q.Set("filter", s.Tag)
	if s.Query != "" {
		q.Set("search", s.Query)
	}
	if s.Author != "" {
		q.Set("author", s.Author)
	}
	q.Set("sort", s.Sort)
	q.Set("direction", "-1")
	q.Set("limit", fmt.Sprint(s.Limit))
	for _, f := range []string{"downloads", "likes", "pipeline_tag", "gated", "lastModified", "createdAt", "tags", "siblings"} {
		q.Add("expand[]", f)
	}
	var raw []struct {
		ID           string          `json:"id"`
		Downloads    int             `json:"downloads"`
		Likes        int             `json:"likes"`
		PipelineTag  string          `json:"pipeline_tag"`
		Gated        json.RawMessage `json:"gated"`
		LastModified time.Time       `json:"lastModified"`
		CreatedAt    time.Time       `json:"createdAt"`
		Tags         []string        `json:"tags"`
		Siblings     []struct {
			Name string `json:"rfilename"`
		} `json:"siblings"`
	}
	if err := c.getJSON(ctx, c.apiURL()+"/models?"+q.Encode(), &raw); err != nil {
		return nil, err
	}
	out := make([]TaggedModel, 0, len(raw))
	for _, m := range raw {
		// gated is false, or the kind of approval: "auto" or "manual".
		gated := len(m.Gated) > 0 && string(m.Gated) != "false" && string(m.Gated) != "null"
		files := make([]string, 0, len(m.Siblings))
		for _, f := range m.Siblings {
			files = append(files, f.Name)
		}
		out = append(out, TaggedModel{ID: m.ID, Downloads: m.Downloads, Likes: m.Likes,
			PipelineTag: m.PipelineTag, Gated: gated, LastModified: m.LastModified, CreatedAt: m.CreatedAt,
			Tags: m.Tags, Files: files})
	}
	return out, nil
}
