package api

import (
	"io"
	"net"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// A connection to a closed address ends without an answer, and the other
// addresses of the same port go on.
func TestGuardListener(t *testing.T) {
	s := &Server{}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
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
	s.closedAddrs.close("isolated", net.ParseIP(closed))
	for range 2 {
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
	// After a restart, toolchest can have another address on the network.
	s.closedAddrs.close("isolated", net.ParseIP("127.0.0.3"))
	if got := get(closed) + ", " + get("127.0.0.3"); got != "toolchest, no answer" {
		t.Errorf("the old and the new address: %q", got)
	}
}

// The engine tells one address, and the interface can have more.
func TestInterfaceIPs(t *testing.T) {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		addrs, _ := iface.Addrs()
		for _, a := range addrs {
			ip := a.(*net.IPNet).IP
			got := interfaceIPs(ip)
			if !slices.ContainsFunc(got, ip.Equal) {
				t.Errorf("%s of %s: %v", ip, iface.Name, got)
			}
		}
	}
	if got := interfaceIPs(net.ParseIP("203.0.113.9")); got != nil {
		t.Errorf("an address of nobody: %v", got)
	}
}
