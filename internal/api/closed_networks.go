package api

import (
	"log/slog"
	"net"
	"net/netip"
	"slices"
	"sync"
)

// closedNetworks are container networks where toolchest calls the containers
// and they must not call back. Strata's containers have no internet access.
// Toolchest has it, and can be reached on their network, so without this they
// could ask toolchest's API for a download.
type closedNetworks struct {
	mu      sync.RWMutex
	subnets map[string][]netip.Prefix // for each network
}

// close replaces the subnets of a network.
func (c *closedNetworks) close(network string, subnets []netip.Prefix) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.subnets == nil {
		c.subnets = map[string][]netip.Prefix{}
	}
	c.subnets[network] = subnets
}

// refuses reports whether a connection comes from another container on a
// closed network.
//
// One whose two ends have the same address comes from inside toolchest's own
// container, or from its host on a host install. Rootless Podman passes on
// the published port that way, and it can use any of the container's
// addresses, so these connections are the user's. No other container can
// send from this address: the kernel drops a packet from outside that claims
// to come from one of its own.
func (c *closedNetworks) refuses(conn net.Conn) bool {
	to, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return false
	}
	if from, ok := conn.RemoteAddr().(*net.TCPAddr); ok && from.IP.Equal(to.IP) {
		return false
	}
	return c.has(to.AddrPort().Addr())
}

// has reports whether ip is an address of toolchest on a closed network.
func (c *closedNetworks) has(ip netip.Addr) bool {
	if zone := ip.Zone(); zone != "" {
		// Every interface has a link-local IPv6 address, which is in no
		// subnet of the network. Look at the other ones there.
		iface, err := net.InterfaceByName(zone)
		return err == nil && slices.ContainsFunc(interfaceIPs(*iface), func(other netip.Addr) bool {
			return other.Zone() == "" && !other.IsLinkLocalUnicast() && c.has(other)
		})
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, subnets := range c.subnets {
		if contains(subnets, ip) {
			return true
		}
	}
	return false
}

// contains reports whether ip is in one of the subnets.
func contains(subnets []netip.Prefix, ip netip.Addr) bool {
	return slices.ContainsFunc(subnets, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
}

// hostIsOn reports whether this host has an address in one of the subnets.
func hostIsOn(subnets []netip.Prefix) bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	return slices.ContainsFunc(ifaces, func(iface net.Interface) bool {
		return slices.ContainsFunc(interfaceIPs(iface), func(ip netip.Addr) bool { return contains(subnets, ip) })
	})
}

// interfaceIPs are the addresses of an interface.
func interfaceIPs(iface net.Interface) (out []netip.Addr) {
	addrs, err := iface.Addrs()
	if err != nil {
		return nil
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(n.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out
}

// closedListener drops the connections of containers on a closed network.
type closedListener struct {
	net.Listener
	closed *closedNetworks
	warn   sync.Once
}

// GuardListener is the listener of the HTTP server without the connections
// from containers that must not call toolchest.
func (s *Server) GuardListener(ln net.Listener) net.Listener {
	return &closedListener{Listener: ln, closed: &s.closedNets}
}

func (l *closedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if !l.closed.refuses(conn) {
			return conn, nil
		}
		l.warn.Do(func() {
			slog.Warn("refused a connection from a container that must not call llama-toolchest; more of them are not logged", "from", conn.RemoteAddr().String())
		})
		conn.Close()
	}
}
