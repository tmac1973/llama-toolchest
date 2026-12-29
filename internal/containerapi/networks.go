package containerapi

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"strings"
)

// EnsureNetwork creates a bridge network with the given name when the
// engine has none. A user-defined bridge network has name lookup on, in
// Docker and in Podman, so containers on it reach each other by name.
func (c *Client) EnsureNetwork(ctx context.Context, name string) error {
	err := c.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, nil)
	if err == nil || !IsNotFound(err) {
		return err
	}
	return c.createNetwork(ctx, name, map[string]any{"Labels": map[string]string{"llama-toolchest": "radiance"}})
}

// createNetwork creates a bridge network with options. One that somebody
// else made in the meantime is not an error.
func (c *Client) createNetwork(ctx context.Context, name string, options map[string]any) error {
	body := map[string]any{"Name": name, "Driver": "bridge"}
	maps.Copy(body, options)
	err := c.doJSON(ctx, http.MethodPost, "/networks/create", nil, body, nil)
	if isAlreadyErr(err) {
		return nil
	}
	return err
}

// EnsureInternalNetwork is EnsureNetwork for a network without internet.
// Containers on it reach each other by name, and nothing outside, except
// that on Docker the host answers on its own address of the network. An
// existing network of that name is used only when it has no internet
// either; it is never changed or removed.
func (c *Client) EnsureInternalNetwork(ctx context.Context, name string) error {
	internal, err := c.networkInternal(ctx, name)
	if IsNotFound(err) {
		err = c.createNetwork(ctx, name, map[string]any{
			"Internal": true,
			"Labels":   map[string]string{"llama-toolchest": "isolated"},
		})
		if err != nil {
			return err
		}
		// Read back what the engine made, or what somebody else did.
		internal, err = c.networkInternal(ctx, name)
	}
	if err != nil {
		return err
	}
	if !internal {
		return fmt.Errorf("The network %s exists and has internet access. Remove it, and llama-toolchest makes it again.", name)
	}
	return nil
}

func (c *Client) networkInternal(ctx context.Context, name string) (bool, error) {
	var out struct {
		Internal bool `json:"Internal"`
	}
	err := c.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, &out)
	return out.Internal, err
}

// ConnectNetwork attaches a container to a network. A container that is
// already on it is not an error. The container keeps its default route:
// Docker otherwise gives it to the network whose name sorts first, moves
// the published ports there too, and so drops every open connection to
// them. Docker before 28 and Podman do not know the priority and ignore it.
func (c *Client) ConnectNetwork(ctx context.Context, network, container string) error {
	body := map[string]any{"Container": container, "EndpointConfig": map[string]any{"GwPriority": -1}}
	err := c.doJSON(ctx, http.MethodPost, "/networks/"+url.PathEscape(network)+"/connect", nil, body, nil)
	if isAlreadyErr(err) {
		return nil
	}
	return err
}

// isAlreadyErr reports the engines' "already there" answers: Docker's
// 403 or 409 "already exists", Podman's 409 or 500 "already connected"
// or "already exists".
func isAlreadyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already exists") || strings.Contains(msg, "already connected") ||
		strings.Contains(msg, "already attached")
}
