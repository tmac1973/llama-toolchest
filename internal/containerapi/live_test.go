//go:build live

package containerapi

// Live checks against a real engine, run by hand on a test machine:
//
//	go test -c -tags live -o containerapi.live ./internal/containerapi
//	LIVE_IMAGE=stilldeadcode/radiance:2.4.1 LIVE_VOLUME=llama-toolchest-data \
//	  LIVE_SECCOMP=seccomp-radiance.json ./containerapi.live -test.run Live -test.v
//
// TestLiveLimits needs only LIVE_LIMITS_IMAGE, a local image with a shell.
// TestLiveIsolatedNetwork needs only LIVE_BUSYBOX_IMAGE, a local BusyBox.
//
// The image must be local already; the volume must hold a "config"
// folder (as toolchest's data volume does).

import (
	"cmp"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/coredump"
)

func TestLiveEngine(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("socket %s", c.Socket())
	v, err := c.Version(ctx)
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Info(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("engine %+v, rootless %v", v, info.Rootless)

	list, err := c.List(ctx, "llama-toolchest.instance")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("labelled containers: %d", len(list))

	if name := os.Getenv("LIVE_INSPECT"); name != "" {
		ci, err := c.Inspect(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: network mode %q, networks %v", ci.Name, ci.NetworkMode, ci.Networks)
		for _, m := range ci.Mounts {
			t.Logf("  mount %+v", m)
		}
	}

	tags, err := HubTags(ctx, "stilldeadcode/radiance")
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) > 0 {
		t.Logf("newest Hub tag %s (%s), %d tags", tags[0].Name, tags[0].Updated.Format(time.DateOnly), len(tags))
	}

	image, volume := os.Getenv("LIVE_IMAGE"), os.Getenv("LIVE_VOLUME")
	if image == "" || volume == "" {
		t.Skip("LIVE_IMAGE and LIVE_VOLUME not set: no container test")
	}
	if ok, err := c.ImageExists(ctx, image); err != nil || !ok {
		t.Fatalf("image %s: %v %v", image, ok, err)
	}
	if err := c.EnsureNetwork(ctx, "llama-toolchest-livetest"); err != nil {
		t.Fatal(err)
	}
	spec := CreateSpec{
		Name: "llama-toolchest-livetest", Image: image, Init: true,
		Entrypoint:  []string{"busybox", "sh", "-c", "ls /m; grep Seccomp: /proc/self/status"},
		Labels:      map[string]string{"llama-toolchest.livetest": "1"},
		NetworkMode: "llama-toolchest-livetest",
		Mounts:      []Mount{{Type: "volume", Source: volume, Target: "/m", ReadOnly: true, Subpath: "config"}},
		StopTimeout: 5,
	}
	if path := os.Getenv("LIVE_SECCOMP"); path != "" {
		// Docker takes the profile's text; Podman takes a path on its host.
		ver, err := c.Version(ctx)
		if err != nil {
			t.Fatal(err)
		}
		profile, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		opt := "seccomp=" + string(profile)
		if ver.Engine == "podman" {
			abs, _ := filepath.Abs(path)
			opt = "seccomp=" + abs
		}
		spec.SecurityOpt = append(spec.SecurityOpt, opt)
	}
	c.Remove(ctx, spec.Name, true)
	id, err := c.Create(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Remove(context.Background(), id, true)
	if err := c.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	logs, err := c.Logs(ctx, id, true, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for l := range logs {
		out = append(out, l)
	}
	code, err := c.Wait(ctx, id)
	t.Logf("exit %d %v; output:\n%s", code, err, strings.Join(out, "\n"))
	joined := strings.Join(out, "\n")
	if !strings.Contains(joined, "llama-toolchest.yaml") {
		t.Error("the subpath mount does not show the config folder")
	}
	// The volume's root holds the folders "builds" and "models"; the
	// config folder holds only files.
	if slices.Contains(out, "builds") || slices.Contains(out, "models") {
		t.Error("the mount shows the whole volume, not the subpath")
	}
	if os.Getenv("LIVE_SECCOMP") != "" && !strings.Contains(joined, "Seccomp:\t2") {
		t.Error("seccomp filter mode is not 2 (filtered)")
	}
}

// The engine applies the limits of a spec. The first container has none,
// which shows that the checks can fail.
func TestLiveLimits(t *testing.T) {
	image := os.Getenv("LIVE_LIMITS_IMAGE")
	if image == "" {
		t.Skip("LIVE_LIMITS_IMAGE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c, err := Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const script = `touch /probe 2>/dev/null && echo root: writable || echo root: read-only
touch /tmp/probe 2>/dev/null && echo tmp: writable || echo tmp: read-only
grep -q " /tmp tmpfs " /proc/mounts && echo tmp: in RAM || echo tmp: on disk
grep CapEff /proc/self/status
echo pids: $(cat /sys/fs/cgroup/pids.max)
echo core: $(ulimit -c)`
	base := CreateSpec{
		Name: "llama-toolchest-livelimits", Image: image, User: "0:0", Init: true, NetworkMode: "none",
		Entrypoint: []string{"sh", "-c", script}, Labels: map[string]string{"llama-toolchest.livetest": "1"},
	}
	limited := base
	// Not 2048: that is Podman's own default process limit.
	limited.ReadOnlyRootfs, limited.CapDrop, limited.PidsLimit = true, []string{"ALL"}, 1000
	limited.Tmpfs = map[string]string{"/tmp": ""}

	run := func(spec CreateSpec) string {
		c.Remove(ctx, spec.Name, true)
		id, err := c.Create(ctx, spec)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Remove(context.Background(), id, true)
		if err := c.Start(ctx, id); err != nil {
			t.Fatal(err)
		}
		if code, err := c.Wait(ctx, id); err != nil || code != 0 {
			t.Fatalf("exit %d, %v", code, err)
		}
		logs, err := c.Logs(ctx, id, false, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for l := range logs {
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	limits := []string{"root: read-only", "tmp: writable", "tmp: in RAM", "CapEff:\t0000000000000000", "pids: 1000", "core: 0"}
	// Core dumps are off for every container, so the one without limits
	// needs them turned on.
	defer coredump.Allow(false)
	coredump.Allow(true)
	free := run(base)
	coredump.Allow(false)
	t.Logf("no limits:\n%s", free)
	for _, l := range limits {
		if l != "tmp: writable" && strings.Contains(free, l) {
			t.Errorf("a container without limits already has %q", l)
		}
	}
	got := run(limited)
	t.Logf("limits:\n%s", got)
	for _, l := range limits {
		if !strings.Contains(got, l) {
			t.Errorf("limits: %q is missing", l)
		}
	}
}

// A container on an internal network has no internet and no name lookup of
// public names. A container that is on a normal network too reaches it by
// name and keeps its own internet, as toolchest does; it also shows that the
// probes can succeed. What the containers get from the host is logged: it
// depends on the engine and its firewall.
func TestLiveIsolatedNetwork(t *testing.T) {
	t.Run("closed to the host", func(t *testing.T) { liveIsolatedNetwork(t, false) })
	t.Run("with host access", func(t *testing.T) { liveIsolatedNetwork(t, true) })
}

func liveIsolatedNetwork(t *testing.T, hostAccess bool) {
	image := os.Getenv("LIVE_BUSYBOX_IMAGE")
	if image == "" {
		t.Skip("LIVE_BUSYBOX_IMAGE not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	c, err := Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ver, _ := c.Version(ctx)
	info, _ := c.Info(ctx)
	t.Logf("engine %s %s, rootless %v", ver.Engine, ver.Version, info.Rootless)

	const isolated, normal = "llama-toolchest-live-isolated", "llama-toolchest-live-normal"
	const server, client = "llama-toolchest-live-server", "llama-toolchest-live-client"
	cleanup := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		for _, name := range []string{server, client} {
			c.Remove(ctx, name, true)
		}
		for _, name := range []string{isolated, normal} {
			if err := c.doJSON(ctx, http.MethodDelete, "/networks/"+name, nil, nil, nil); err != nil && !IsNotFound(err) {
				t.Errorf("remove network %s: %v", name, err)
			}
		}
	}
	cleanup()
	t.Cleanup(cleanup)
	for range 2 {
		subnets, err := c.EnsureInternalNetwork(ctx, isolated, hostAccess)
		if err != nil || len(subnets) == 0 {
			t.Fatalf("subnets %v, %v", subnets, err)
		}
	}
	if err := c.EnsureNetwork(ctx, normal); err != nil {
		t.Fatal(err)
	}
	if _, err := c.EnsureInternalNetwork(ctx, normal, hostAccess); err == nil || !strings.Contains(err.Error(), "has internet access") {
		t.Errorf("a network with internet: %v", err)
	}
	var netInfo struct {
		IPAM struct {
			Config []struct{ Subnet, Gateway string }
		}
	}
	if err := c.doJSON(ctx, http.MethodGet, "/networks/"+isolated, nil, nil, &netInfo); err != nil {
		t.Fatal(err)
	}

	// A program of the host that listens on every address.
	host, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	go func() {
		for {
			conn, err := host.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(host.Addr().String())

	// probe prints "<name>: yes" when the command works.
	probe := func(name, command string) string {
		return fmt.Sprintf("if %s >/dev/null 2>&1; then echo '%s: yes'; else echo '%s: no'; fi\n", command, name, name)
	}
	// Port 80: some home networks refuse 443 of public name servers.
	internet := probe("connects to 1.1.1.1", "nc -w 4 1.1.1.1 80 </dev/null") + probe("finds example.com", "timeout 6 nslookup example.com")
	hostProbes := ""
	gateway := ""
	for _, cfg := range netInfo.IPAM.Config {
		prefix, err := netip.ParsePrefix(cfg.Subnet)
		if err != nil || !prefix.Addr().Is4() {
			continue
		}
		// A network without an address of the host names none; it would be
		// the first one.
		gateway = cmp.Or(cfg.Gateway, prefix.Masked().Addr().Next().String())
		hostProbes += probe("reaches the host at its address on the network", "nc -w 3 "+gateway+" "+port+" </dev/null")
	}
	t.Logf("network %+v, address of the host there %s", netInfo.IPAM.Config, gateway)
	if out, err := net.Dial("udp", "1.1.1.1:53"); err == nil { // sends nothing; it only picks the address
		lan := out.LocalAddr().(*net.UDPAddr).IP.String()
		out.Close()
		hostProbes += probe("reaches the host at its LAN address", "nc -w 3 "+lan+" "+port+" </dev/null")
	}
	run := func(spec CreateSpec) {
		t.Helper()
		spec.Image, spec.Init, spec.StopTimeout = image, true, 1
		spec.Labels = map[string]string{"llama-toolchest.livetest": "1"}
		id, err := c.Create(ctx, spec)
		if err == nil {
			err = c.Start(ctx, id)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	// output waits for the line "ready" of a container.
	output := func(name string) string {
		t.Helper()
		logs, err := c.Logs(ctx, name, true, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for l := range logs {
			if l == "ready" {
				break
			}
			out = append(out, l)
		}
		return strings.Join(out, "\n")
	}
	run(CreateSpec{Name: server, NetworkMode: isolated, WorkingDir: "/etc", ShmSizeBytes: 128 << 20,
		Entrypoint: []string{"sh", "-c", "mkdir /www && echo hello >/www/index.html && httpd -p 8080 -h /www\n" +
			"echo folder $(pwd), shm $(df -k /dev/shm | awk 'NR==2 {print $2}')\n" + internet + hostProbes + "echo ready; sleep 60"}})
	got := output(server)
	t.Logf("isolated container:\n%s", got)
	wants := []string{"folder /etc, shm 131072", "connects to 1.1.1.1: no", "finds example.com: no", "reaches the host at its LAN address: no"}
	if !hostAccess && ver.SupportsIsolatedGateway {
		wants = append(wants, "reaches the host at its address on the network: no")
	}
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("isolated container: %q is missing", want)
		}
	}

	// The client joins the isolated network while it runs, as toolchest does.
	run(CreateSpec{Name: client, NetworkMode: normal, Entrypoint: []string{"sh", "-c",
		"i=0; until wget -q -T 2 -O- http://" + server + ":8080/ 2>/dev/null || [ $i -ge 20 ]; do i=$((i+1)); sleep 0.5; done\n" +
			internet + hostProbes + "echo ready; sleep 60"}})
	for range 2 {
		if err := c.ConnectNetwork(ctx, isolated, client); err != nil {
			t.Fatal(err)
		}
	}
	got = output(client)
	t.Logf("container on both networks:\n%s", got)
	for _, want := range []string{"hello", "connects to 1.1.1.1: yes", "finds example.com: yes"} {
		if !strings.Contains(got, want) {
			t.Errorf("container on both networks: %q is missing", want)
		}
	}

	name, tag := splitRef(image)
	images, err := c.ListImages(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("images of %s: %+v", name, images)
	inspect, err := c.InspectImage(ctx, image)
	if err != nil || !slices.ContainsFunc(images, func(i LocalImage) bool {
		return i.ID == inspect.ID && i.Size > 0 && slices.Contains(i.Tags, tag)
	}) {
		t.Errorf("ListImages does not have %s with ID %s (%v)", image, inspect.ID, err)
	}
}
