package huggingface

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/redact"
)

// FetchRawFile downloads a single text or metadata file (such as config.json,
// model.safetensors.index.json, or README.md) from a Hugging Face repository
// without downloading model weights. maxBytes caps the read (default 4 MiB).
func (c *Client) FetchRawFile(ctx context.Context, modelID, rev, filename string, maxBytes int64) ([]byte, error) {
	if strings.TrimSpace(modelID) == "" || strings.TrimSpace(filename) == "" {
		return nil, errors.New("repository and filename are required")
	}
	if err := checkRepoID(modelID); err != nil {
		return nil, err
	}
	path, err := escapeRepoPath(strings.TrimPrefix(filename, "/"))
	if err != nil {
		return nil, err
	}
	if rev == "" {
		rev = "main"
	}
	if maxBytes <= 0 {
		maxBytes = 4 << 20
	}
	u := c.siteURL() + "/" + modelID + "/resolve/" + url.PathEscape(rev) + "/" + path
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	c.SetAuth(req)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// After a redirect the URL can be a CDN's signed one.
		return nil, redact.Error(err)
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

// escapeRepoPath escapes each part of a file's path in a repository for a
// URL. It refuses a path that has an empty, "." or ".." part.
func escapeRepoPath(path string) (string, error) {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if p == "" || p == "." || p == ".." {
			return "", fmt.Errorf("file name %q is not a valid path in a repository", path)
		}
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/"), nil
}
