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

// What the reads of the public registries (hub.go, ghcr.go, digest.go) share.

// registryTimeout bounds the read of one tag list, with all its pages, and
// that of one image's manifest.
const registryTimeout = 10 * time.Second

// RegistryError is an answer of a registry other than the one asked for.
type RegistryError struct {
	Status  int
	Message string
	// login is the WWW-Authenticate header: where to get a token.
	login string
}

func (e *RegistryError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("HTTP %d", e.Status)
	}
	return fmt.Sprintf("HTTP %d: %s", e.Status, e.Message)
}

// NoAccess reports whether the registry wants a login for the image. It
// says the same of an image that does not exist.
func (e *RegistryError) NoAccess() bool {
	return e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden
}

// registryAsk sends one request. token is "" for a request without a login,
// and accept are the types that the answer may have, none for any. An
// answer other than 200 is a RegistryError.
func registryAsk(ctx context.Context, client *http.Client, method, u, token string, accept ...string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if len(accept) > 0 {
		req.Header.Set("Accept", strings.Join(accept, ", "))
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return nil, &RegistryError{Status: resp.StatusCode, Message: strings.TrimSpace(string(msg)), login: resp.Header.Get("WWW-Authenticate")}
	}
	return resp, nil
}

// registryGet reads the JSON answer of one request (registryAsk) into out,
// and returns the answer's Link header.
func registryGet(ctx context.Context, u, token string, out any, accept ...string) (link string, err error) {
	resp, err := registryAsk(ctx, http.DefaultClient, http.MethodGet, u, token, accept...)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return "", fmt.Errorf("reading the answer: %w", err)
	}
	return resp.Header.Get("Link"), nil
}
