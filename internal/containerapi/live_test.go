//go:build live

package containerapi

// Live checks against a real engine, run by hand on a test machine:
//
//	go test -c -tags live -o containerapi.live ./internal/containerapi
//	LIVE_IMAGE=stilldeadcode/radiance:2.4.1 LIVE_VOLUME=llama-toolchest-data \
//	  LIVE_SECCOMP=seccomp-radiance.json ./containerapi.live -test.run Live -test.v
//
// TestLiveLimits needs only LIVE_LIMITS_IMAGE, a local image with a shell.
//
// The image must be local already; the volume must hold a "config"
// folder (as toolchest's data volume does).

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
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
echo pids: $(cat /sys/fs/cgroup/pids.max)`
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
	limits := []string{"root: read-only", "tmp: writable", "tmp: in RAM", "CapEff:\t0000000000000000", "pids: 1000"}
	free := run(base)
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
