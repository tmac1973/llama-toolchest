package containerapi

import (
	"context"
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
	body := map[string]any{
		"Name":   name,
		"Driver": "bridge",
		"Labels": map[string]string{"llama-toolchest": "radiance"},
	}
	err = c.doJSON(ctx, http.MethodPost, "/networks/create", nil, body, nil)
	if isAlreadyErr(err) {
		return nil // made by someone else in the meantime
	}
	return err
}

// ConnectNetwork attaches a container to a network. A container that is
// already on it is not an error.
//
// The network gets a gateway priority below the default: Docker 28 and
// later otherwise may move the container's default route to the new
// network, which drops the connections the container has open (the
// request that started the first ACE Music instance, on compute2). Older
// Docker and Podman ignore the field.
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
