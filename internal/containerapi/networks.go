package containerapi

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/netip"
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

// gatewayMode are the options of Docker's bridge networks that say what the
// host does on them, for IPv4 and IPv6.
var gatewayMode = []string{"com.docker.network.bridge.gateway_mode_ipv4", "com.docker.network.bridge.gateway_mode_ipv6"}

// EnsureInternalNetwork is EnsureNetwork for a network without internet:
// containers on it reach each other by name. It returns the network's
// subnets.
//
// Docker gives the host an address on such a network, where every program of
// the host that listens on all addresses answers. Without hostAccess the
// network has no such address, on Docker 28 and newer; an older Docker has no
// way to leave it out. With hostAccess the host can reach the containers.
//
// An existing network of that name is never changed or removed. One that has
// internet access is an error. One where the host has an address, made by an
// older Docker, is used with a warning in the log.
func (c *Client) EnsureInternalNetwork(ctx context.Context, name string, hostAccess bool) ([]netip.Prefix, error) {
	closed := false
	if !hostAccess {
		ver, err := c.Version(ctx)
		if err != nil {
			return nil, err
		}
		closed = ver.SupportsIsolatedGateway
	}
	have, err := c.inspectNetwork(ctx, name)
	if IsNotFound(err) {
		options := map[string]any{
			"Internal": true,
			"Labels":   map[string]string{"llama-toolchest": "isolated"},
		}
		if closed {
			mode := map[string]string{}
			for _, key := range gatewayMode {
				mode[key] = "isolated"
			}
			options["Options"] = mode
		}
		if err := c.createNetwork(ctx, name, options); err != nil {
			return nil, err
		}
		// Read back what the engine made, or what somebody else did.
		have, err = c.inspectNetwork(ctx, name)
	}
	if err != nil {
		return nil, err
	}
	if !have.Internal {
		return nil, fmt.Errorf("The network %s exists and has internet access. Remove it, and llama-toolchest makes it again.", name)
	}
	if closed && have.Options[gatewayMode[0]] != "isolated" {
		slog.Warn("containers on this network can reach programs of the host; remove the network, and llama-toolchest makes it again without that", "network", name)
	}
	return have.subnets()
}

type networkInfo struct {
	Internal bool              `json:"Internal"`
	Options  map[string]string `json:"Options"`
	IPAM     struct {
		Config []struct {
			Subnet string `json:"Subnet"`
		} `json:"Config"`
	} `json:"IPAM"`
}

func (n networkInfo) subnets() ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, c := range n.IPAM.Config {
		subnet, err := netip.ParsePrefix(c.Subnet)
		if err != nil {
			return nil, fmt.Errorf("the container engine gives a network an unknown subnet: %w", err)
		}
		out = append(out, subnet)
	}
	return out, nil
}

func (c *Client) inspectNetwork(ctx context.Context, name string) (networkInfo, error) {
	var out networkInfo
	err := c.doJSON(ctx, http.MethodGet, "/networks/"+url.PathEscape(name), nil, nil, &out)
	return out, err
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
