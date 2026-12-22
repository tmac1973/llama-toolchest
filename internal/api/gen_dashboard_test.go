package api

import (
	"bytes"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// The web UI link uses the external URL's host and the port as seen from
// outside, which a container may publish elsewhere.
func TestGenWebUIURL(t *testing.T) {
	s := vramServer(t)
	s.cfg.ExternalURL = "https://compute2:3000"
	if got := s.genWebUIURL(8082); got != "https://compute2:8082" {
		t.Errorf("same ports: %q", got)
	}
	s.cfg.GenPublicPortStart = 9081
	if got := s.genWebUIURL(8082); got != "https://compute2:9082" {
		t.Errorf("published elsewhere: %q, want port 9082", got)
	}
	s.cfg.ExternalURL = "not a url"
	if got := s.genWebUIURL(8082); got != "" {
		t.Errorf("no host: %q", got)
	}
}

// In a container the link is only offered when setup.sh published the
// ports; otherwise it would lead nowhere.
func TestGenWebUIURLNeedsPublishedPortsInContainer(t *testing.T) {
	s := vramServer(t)
	s.cfg.ExternalURL = "https://compute2:3000"
	s.inContainerFn = func() bool { return true }
	s.cfg.GenPortsPublished = false
	if got := s.genWebUIURL(8082); got != "" {
		t.Errorf("unpublished ports: %q, want no link", got)
	}
	s.cfg.GenPortsPublished = true
	if got := s.genWebUIURL(8082); got != "https://compute2:8082" {
		t.Errorf("published ports: %q", got)
	}
}

// The table links a running instance's web UI and shows its GPU's jobs.
func TestInstanceTableWebUIAndJobs(t *testing.T) {
	s := vramServer(t)
	s.cfg.ExternalURL = "http://asmodean:3000"
	fb := newFakeBackend(t, 0)
	// The build in instanceServer's builds.json has no web UI.
	runFakeInstance(t, s, "ming", "ming-image", 0, fb)
	tk, _ := s.genQueue.Submit(0, "ming", generation.KindSD)
	defer tk.Done()
	s.genQueue.Submit(0, "ming", generation.KindSD)

	rows := s.genInstanceRows(s.gen)
	if len(rows) != 1 || rows[0].GPUJobsRunning != 1 || rows[0].GPUJobsWaiting != 1 {
		t.Fatalf("rows = %+v", rows)
	}
	if rows[0].WebUIURL != "" {
		t.Error("a web UI link for a build without one")
	}

	var buf bytes.Buffer
	rows[0].WebUIURL = "http://asmodean:8081"
	if err := s.pages["server.html"].ExecuteTemplate(&buf, "gen_instances_table", genInstancesData{Rows: rows}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Open web UI →", "skip the llama-toolchest queue", "1 running, 1 waiting"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("table lacks %q", want)
		}
	}
}
