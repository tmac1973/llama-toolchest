// Package containerapi is a small client for the Docker Engine REST API
// over a unix socket. Docker serves that API, and so does Podman's
// compat API, rootful or rootless. It covers what toolchest needs to run
// Radiance containers (#746): version and info, image pulls, containers,
// logs, networks and toolchest's own container. It uses net/http only:
// no SDK and no docker CLI.
package containerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// EnvSocket names an engine socket to use before the default paths.
// setup.sh sets it when it mounts the host's socket into toolchest's
// container.
const EnvSocket = "LLAMA_TOOLCHEST_ENGINE_SOCKET"

// MountedSocket is where setup.sh's compose override mounts the host's
// engine socket inside toolchest's container.
const MountedSocket = "/run/llama-toolchest/engine.sock"

// minAPIVersion is the oldest API version the client talks. Docker 20.10
// and Podman 3 serve it.
const minAPIVersion = "1.41"

// APIError is an answer outside 2xx, with the engine's message.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("container engine: HTTP %d", e.Status)
	}
	return fmt.Sprintf("container engine: %s (HTTP %d)", e.Message, e.Status)
}

// IsNotFound reports whether err is the engine's 404.
func IsNotFound(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

// Client talks to one engine socket.
type Client struct {
	socket string
	http   *http.Client

	mu sync.Mutex
	// apiVersion is the version path every request uses ("v1.44"): the
	// engine's own API version, so fields a newer API added (volume
	// subpaths, 1.45) are not dropped. Set by the first request.
	apiVersion string
}

// New returns a client for the socket at path. Nothing is sent until the
// first call.
func New(socket string) *Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &Client{
		socket: socket,
		http: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
			MaxIdleConns:    4,
			IdleConnTimeout: 30 * time.Second,
		}},
	}
}

// Socket returns the socket path the client uses.
func (c *Client) Socket() string { return c.socket }

// SocketCandidates lists the socket paths Discover tries, in order.
func SocketCandidates() []string {
	var out []string
	if p := os.Getenv(EnvSocket); p != "" {
		out = append(out, p)
	}
	out = append(out, MountedSocket)
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		out = append(out, filepath.Join(dir, "podman", "podman.sock"))
	}
	return append(out, "/run/podman/podman.sock", "/var/run/docker.sock")
}

// Discover returns a client for the first socket that answers /_ping
// within 2 s. The error names every path tried and why it failed, since
// the Server page shows it.
func Discover(ctx context.Context) (*Client, error) {
	return discover(ctx, SocketCandidates())
}

func discover(ctx context.Context, paths []string) (*Client, error) {
	var tried []string
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Stat(p); err != nil {
			tried = append(tried, p+": not found")
			continue
		}
		c := New(p)
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err := c.Ping(pctx)
		cancel()
		if err == nil {
			return c, nil
		}
		reason := err.Error()
		if errors.Is(err, os.ErrPermission) || strings.Contains(reason, "permission denied") {
			reason = "permission denied"
		}
		tried = append(tried, p+": "+reason)
	}
	return nil, fmt.Errorf("no container engine socket answered (%s)", strings.Join(tried, "; "))
}

// Ping asks the engine whether it is up.
func (c *Client) Ping(ctx context.Context) error {
	resp, err := c.raw(ctx, http.MethodGet, "/_ping", nil, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64))
	return nil
}

// version returns the API version path, asking the engine once.
func (c *Client) version(ctx context.Context) (string, error) {
	c.mu.Lock()
	v := c.apiVersion
	c.mu.Unlock()
	if v != "" {
		return v, nil
	}
	var info struct {
		APIVersion string `json:"ApiVersion"`
	}
	resp, err := c.raw(ctx, http.MethodGet, "/version", nil, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&info); err != nil {
		return "", fmt.Errorf("container engine: reading /version: %w", err)
	}
	v = "v" + minAPIVersion
	if versionAtLeast(info.APIVersion, minAPIVersion) {
		v = "v" + info.APIVersion
	}
	c.mu.Lock()
	c.apiVersion = v
	c.mu.Unlock()
	return v, nil
}

// raw sends a request with no version prefix and returns the response
// when its status is 2xx or 304; otherwise an *APIError.
func (c *Client) raw(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	var rdr io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rdr = bytes.NewReader(buf)
	}
	u := "http://engine" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("container engine at %s: %w", c.socket, err)
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusNotModified {
		return resp, nil
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(msg, &e) != nil || e.Message == "" {
		e.Message = strings.TrimSpace(string(msg))
	}
	return nil, &APIError{Status: resp.StatusCode, Message: e.Message}
}

// do sends a versioned request.
func (c *Client) do(ctx context.Context, method, path string, query url.Values, body any) (*http.Response, error) {
	v, err := c.version(ctx)
	if err != nil {
		return nil, err
	}
	return c.raw(ctx, method, "/"+v+path, query, body)
}

// doJSON sends a versioned request and decodes the answer into out (nil:
// the body is dropped).
func (c *Client) doJSON(ctx context.Context, method, path string, query url.Values, body, out any) error {
	resp, err := c.do(ctx, method, path, query, body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
		io.Copy(io.Discard, resp.Body)
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("container engine: reading %s: %w", path, err)
	}
	return nil
}

// versionAtLeast compares dotted versions ("1.44" >= "1.41"). Parts
// that are not numbers count as 0.
func versionAtLeast(v, min string) bool {
	a, b := versionParts(v), versionParts(min)
	for i := 0; i < max(len(a), len(b)); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			return x > y
		}
	}
	return true
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+ "); i >= 0 {
		v = v[:i]
	}
	var out []int
	for _, p := range strings.Split(v, ".") {
		n := 0
		for _, r := range p {
			if r < '0' || r > '9' {
				break
			}
			n = n*10 + int(r-'0')
		}
		out = append(out, n)
	}
	return out
}
