package huggingface

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// FetchRawFile downloads a single text or metadata file (such as config.json,
// model.safetensors.index.json, or README.md) from a Hugging Face repository
// without downloading model weights. maxBytes caps the read (default 4 MiB).
func (c *Client) FetchRawFile(ctx context.Context, modelID, rev, filename string, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(modelID) == "" || strings.TrimSpace(filename) == "" {
		return nil, fmt.Errorf("repository and filename are required")
	}
	if rev == "" {
		rev = "main"
	}
	if maxBytes <= 0 {
		maxBytes = 4 << 20
	}
	site := SiteURL
	if c.siteBase != "" {
		site = strings.TrimRight(c.siteBase, "/")
	}
	u := site + "/" + modelID + "/resolve/" + url.PathEscape(rev) + "/" + strings.TrimPrefix(filename, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, statusError(resp, modelID, c.Token() != "")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s/%s: %w", modelID, filename, err)
	}
	if int64(len(data)) > maxBytes {
		data = data[:maxBytes]
	}
	return data, nil
}
