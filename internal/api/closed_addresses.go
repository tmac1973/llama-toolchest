package api

import (
	"log/slog"
	"net"
	"slices"
	"sync"
)

// closedAddresses are toolchest's own addresses on networks where toolchest
// calls the containers and they must not call back. Strata's containers have
// no internet access. Toolchest has it, and shares a network with them, so
// without this they could ask toolchest's API for a download.
type closedAddresses struct {
	mu  sync.RWMutex
	ips map[string][]net.IP // for each network
}

// close replaces the address of a network. The other addresses of the same
// interface are closed too, such as an IPv6 one that the engine does not tell.
func (c *closedAddresses) close(network string, ip net.IP) {
	ips := append(interfaceIPs(ip), ip)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ips == nil {
		c.ips = map[string][]net.IP{}
	}
	c.ips[network] = ips
}

// refuses reports whether a connection comes from another container on a
// closed network.
//
// One whose two ends have the same address comes from inside toolchest's own
// container. Rootless Podman passes on the published port that way, and it
// can use any of the container's addresses, so these connections are the
// user's. No other container can send from this address: the kernel drops a
// packet from outside that claims to come from one of its own.
func (c *closedAddresses) refuses(conn net.Conn) bool {
	to, ok := conn.LocalAddr().(*net.TCPAddr)
	if !ok {
		return false
	}
	if from, ok := conn.RemoteAddr().(*net.TCPAddr); ok && from.IP.Equal(to.IP) {
		return false
	}
	return c.has(to.IP)
}

func (c *closedAddresses) has(ip net.IP) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, ips := range c.ips {
		if slices.ContainsFunc(ips, ip.Equal) {
			return true
		}
	}
	return false
}

// interfaceIPs are the addresses of the interface that has ip.
func interfaceIPs(ip net.IP) []net.IP {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var ips []net.IP
		found := false
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				ips = append(ips, n.IP)
				found = found || n.IP.Equal(ip)
			}
		}
		if found {
			return ips
		}
	}
	return nil
}

// closedListener drops the connections of containers to a closed address.
type closedListener struct {
	net.Listener
	closed *closedAddresses
	warn   sync.Once
}

// GuardListener is the listener of the HTTP server without the connections
// from containers that must not call toolchest.
func (s *Server) GuardListener(ln net.Listener) net.Listener {
	return &closedListener{Listener: ln, closed: &s.closedAddrs}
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
