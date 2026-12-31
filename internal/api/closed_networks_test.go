package api

import (
	"io"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// A connection to a closed address ends without an answer, and the other
// addresses of the same port go on.
func TestGuardListener(t *testing.T) {
	s := &Server{}
	ln, err := net.Listen("tcp", ":0") // as the usual listen address, for IPv4 and IPv6
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "toolchest") })}
	go srv.Serve(s.GuardListener(ln))
	t.Cleanup(func() { srv.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	getFrom := func(from net.Addr, ip string) string {
		client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
			DisableKeepAlives: true, DialContext: (&net.Dialer{LocalAddr: from}).DialContext,
		}}
		resp, err := client.Get("http://" + net.JoinHostPort(ip, port))
		if err != nil {
			return "no answer"
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return string(body)
	}
	get := func(ip string) string { return getFrom(&net.TCPAddr{IP: net.ParseIP("127.0.0.1")}, ip) }
	const closed = radiancetest.JoinedAddress
	if got := get(closed); got != "toolchest" {
		t.Skipf("this system has no address %s: %s", closed, got)
	}
	s.closedNets.close("isolated", []netip.Prefix{netip.MustParsePrefix("127.0.0.2/31")})
	for _, closed := range []string{closed, "127.0.0.3"} {
		if got := get(closed); got != "no answer" {
			t.Errorf("the closed address: %q", got)
		}
		if got := get("127.0.0.1"); got != "toolchest" {
			t.Errorf("the other address: %q", got)
		}
	}
	// Rootless Podman passes on the published port from inside the container,
	// so both ends have the closed address.
	if got := getFrom(&net.TCPAddr{IP: net.ParseIP(closed)}, closed); got != "toolchest" {
		t.Errorf("a request through the published port: %q", got)
	}
	// A network that was made again can have another subnet.
	s.closedNets.close("isolated", []netip.Prefix{netip.MustParsePrefix("127.0.0.3/32")})
	if got := get(closed) + ", " + get("127.0.0.3"); got != "toolchest, no answer" {
		t.Errorf("the old and the new subnet: %q", got)
	}
}

// Every address of an interface on a closed network is closed: also the
// link-local one, which the engine does not tell.
func TestClosedInterface(t *testing.T) {
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, iface := range ifaces {
		for _, ip := range interfaceIPs(iface) {
			subnets := []netip.Prefix{netip.PrefixFrom(ip, ip.BitLen())}
			if !hostIsOn(subnets) {
				t.Errorf("%s of %s is not an address of this host", ip, iface.Name)
			}
			if ip.IsLinkLocalUnicast() {
				continue
			}
			n++
			var c closedNetworks
			link := netip.MustParseAddr("fe80::1").WithZone(iface.Name)
			if c.has(ip) || c.has(link) {
				t.Errorf("%s of %s is closed before the close", ip, iface.Name)
			}
			c.close("isolated", subnets)
			if !c.has(ip) || !c.has(netip.AddrFrom16(ip.As16())) || !c.has(link) {
				t.Errorf("%s of %s is open", ip, iface.Name)
			}
			if c.has(netip.MustParseAddr("fe80::1").WithZone("no-such-interface")) {
				t.Error("a link-local address of another interface is closed")
			}
		}
	}
	if n == 0 {
		t.Skip("this system has no addresses")
	}
	if hostIsOn([]netip.Prefix{netip.MustParsePrefix("203.0.113.0/24")}) || hostIsOn(nil) {
		t.Error("this host is on a network of nobody")
	}
}
