package containerapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// What the reads of the public registries (hub.go, ghcr.go) share.

// registryTimeout bounds the read of one tag list, with all its pages, and
// that of one image's manifest.
const registryTimeout = 10 * time.Second

// registryGet reads the JSON answer of one request into out, and returns
// the answer's Link header. token is "" for a request without a login, and
// accept are the types that the answer may have, none for any.
func registryGet(ctx context.Context, u, token string, out any, accept ...string) (link string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if len(accept) > 0 {
		req.Header.Set("Accept", strings.Join(accept, ", "))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return "", fmt.Errorf("reading the answer: %w", err)
	}
	return resp.Header.Get("Link"), nil
}
