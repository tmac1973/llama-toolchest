package api

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

const (
	rad2130 = "stilldeadcode/radiance:2.13.0"
	rad2140 = "stilldeadcode/radiance:2.14.0"
	ktq19   = "ktq-2.14.0-r0.7.19"
	ktq18   = "ktq-2.14.0-r0.7.18"
	ktq14   = "ktq-2.13.0-r0.7.14"
)

// fakeKTQ is radiance-ktq's site with three builds.
type fakeKTQ struct {
	mu sync.Mutex
	// down makes every answer an error, and badSum the SHA-256 wrong.
	down, badSum bool
	// odd is a tag whose manifest has a layout that toolchest does not know.
	odd string
	// size is the archive's size in the manifest, 0 for the real one.
	size    int64
	archive []byte
	// got counts the archives that were sent.
	got int
	// hold, when set, stops an archive in its middle until it is closed.
	hold chan struct{}
}

func (f *fakeKTQ) set(change func(*fakeKTQ)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

func (f *fakeKTQ) sent() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.got
}

func ktqArchiveName(tag string) string { return "radiance-" + tag + "-linux-x86_64-gfx1201.tar.gz" }

func (f *fakeKTQ) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	down, badSum, archive, hold, odd := f.down, f.badSum, f.archive, f.hold, f.odd
	size := f.size
	if size == 0 {
		size = int64(len(archive))
	}
	f.mu.Unlock()
	if down {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == "/api/v1/repos/ktquant/radiance-ktq/releases" {
		var list []string
		for _, tag := range []string{ktq14, ktq18, ktq19} {
			list = append(list, fmt.Sprintf(`{"tag_name":%q,"published_at":"2026-12-31T10:43:03Z","assets":[{"name":%q,"size":%d}]}`, tag, ktqArchiveName(tag), size))
		}
		fmt.Fprintf(w, "[%s]", strings.Join(list, ","))
		return
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/ktquant/radiance-ktq/releases/download/")
	tag, file, _ := strings.Cut(rest, "/")
	b, known := radiance.ParseKTQTag(tag)
	switch {
	case !ok || !known || (tag != ktq14 && tag != ktq18 && tag != ktq19):
		http.NotFound(w, r)
	case file == "plugin-manifest.json":
		if odd == tag {
			fmt.Fprintf(w, `{"schema_version":1,"version":%q,"radiance_version":%q,"bundles":[]}`, tag, b.RadianceVersion)
			return
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(archive))
		if badSum {
			sum = strings.Repeat("0", 64)
		}
		fmt.Fprintf(w, `{"schema_version":1,"version":%q,"radiance_version":%q,"assets":[{"filename":%q,"os":"linux","arch":"x86_64",
			"gpu_targets":["gfx1201","gfx1200","gfx12-generic"],"size_bytes":%d,"sha256":%q}]}`, tag, b.RadianceVersion, ktqArchiveName(tag), size, sum)
	case file == ktqArchiveName(tag):
		f.set(func(f *fakeKTQ) { f.got++ })
		if hold != nil && r.Header.Get("Range") == "" {
			w.Header().Set("Content-Length", fmt.Sprint(len(archive)))
			w.Write(archive[:len(archive)/2])
			w.(http.Flusher).Flush()
			select {
			case <-hold:
			case <-r.Context().Done():
				return
			}
			w.Write(archive[len(archive)/2:])
			return
		}
		http.ServeContent(w, r, file, time.Time{}, bytes.NewReader(archive))
	default:
		http.NotFound(w, r)
	}
}

// ktqServer is a radianceUIServer with fakeKTQ as radiance-ktq's site, and
// the images 2.13.0 and 2.14.0.
func ktqServer(t *testing.T) (*Server, *radiancetest.FakeEngine, *fakeKTQ) {
	t.Helper()
	s, eng, _ := radianceUIServer(t)
	eng.Images[rad2130], eng.Images[rad2140] = true, true
	site := &fakeKTQ{archive: radiancetest.PluginArchive(t,
		tar.Header{Name: "radiance-ktq/LICENSE", Mode: 0o600}, tar.Header{Name: "radiance-ktq/architectures/ktq.so", Mode: 0o600})}
	srv := httptest.NewServer(site)
	s.ktq = radiance.KTQClient{Site: srv.URL}
	newKTQDownloader(s)
	t.Cleanup(func() {
		testutil.Eventually(t, s.downloader.Idle, "the downloads did not end")
		srv.Close()
	})
	return s, eng, site
}

// newKTQDownloader gives the server a downloader that knows nothing of
// earlier downloads, as after a restart.
func newKTQDownloader(s *Server) {
	cfg := s.cfgCopy()
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, cfg.ModelsPath(), "")
	s.registerKTQSource()
}

func ktqState(t *testing.T, s *Server, tag string) ktqBuildJSON {
	t.Helper()
	rec := radianceAPI(s, "GET", "/api/radiance/plugins/status?tag="+tag, "")
	var v ktqBuildJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("status: %d %s", rec.Code, rec.Body)
	}
	return v
}

func waitKTQState(t *testing.T, s *Server, tag, want string) ktqBuildJSON {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return ktqState(t, s, tag).State == want },
		func() string { return fmt.Sprintf("%+v, want %s", ktqState(t, s, tag), want) })
	return ktqState(t, s, tag)
}

// waitKTQPart waits until a part of the archive is on the disk.
func waitKTQPart(t *testing.T, s *Server, tag string) {
	t.Helper()
	part := filepath.Join(s.ktqArchiveDir(), "ktquant--radiance-ktq", ktqArchiveName(tag)+".part")
	testutil.Eventually(t, func() bool { info, err := os.Stat(part); return err == nil && info.Size() > 0 }, "no part of the archive")
}

// ktqSiteDown stops the site, and waits until the server knows it.
func ktqSiteDown(t *testing.T, s *Server, site *fakeKTQ) {
	t.Helper()
	site.set(func(f *fakeKTQ) { f.down = true })
	testutil.Eventually(t, func() bool {
		s.ktqBuilds.mu.Lock()
		s.ktqBuilds.aged = time.Hour
		s.ktqBuilds.mu.Unlock()
		_, err := s.ktqBuildList(context.Background(), time.Minute)
		return err != nil
	}, "the list of builds is still read")
}

func postKTQ(s *Server, tag string) *httptest.ResponseRecorder {
	return radianceAPI(s, "POST", "/api/radiance/plugins/download", fmt.Sprintf(`{"tag":%q}`, tag))
}

func ktqOfferHTML(t *testing.T, s *Server, tag string) string {
	t.Helper()
	rec := radianceHTMX(s, "GET", "/api/radiance/plugins/builds?image_tag="+url.QueryEscape(tag)+"&image_other=", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("offer: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestKTQDownload(t *testing.T) {
	s, _, site := ktqServer(t)
	rec := radianceHTMX(s, "POST", "/api/radiance/plugins/download", url.Values{"tag": {ktq19}})
	if rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	if v := waitKTQState(t, s, ktq19, downloadDone); v.Set != "radiance-"+ktq19 || v.Percent != 100 || v.RadianceVersion != "2.14.0" {
		t.Errorf("state %+v", v)
	}
	root := filepath.Join(s.cfg.ModelsPath(), "rad-plugins")
	if info, err := os.Stat(filepath.Join(root, "radiance-"+ktq19, "architectures", "ktq.so")); err != nil || info.Mode() != 0o644 {
		t.Errorf("plugin: %v %v", info, err)
	}
	left, _ := filepath.Glob(filepath.Join(root, ".download", "*", "*"))
	if len(left) != 0 {
		t.Errorf("left: %q", left)
	}

	// The dialog gets the set's name once it is there.
	rec = radianceHTMX(s, "GET", "/api/radiance/plugins/status?tag="+ktq19, nil)
	if h := rec.Header().Get("HX-Trigger"); h != `{"radiancePluginsReady":{"label":"radiance-ktq r0.7.19 (Radiance 2.14.0)","name":"radiance-ktq-2.14.0-r0.7.19"}}` {
		t.Errorf("event %s", h)
	}
	if body := rec.Body.String(); !strings.Contains(body, "Downloaded") || strings.Contains(body, "hx-trigger") {
		t.Errorf("done: %s", body)
	}
	if rec := postKTQ(s, ktq19); rec.Code != http.StatusOK || site.sent() != 1 {
		t.Errorf("again: %d %s, %d archives", rec.Code, rec.Body, site.sent())
	}
}

// What goes wrong leaves no set, says why, and can be tried again.
func TestKTQDownloadFails(t *testing.T) {
	noPlugins := radiancetest.PluginArchive(t, tar.Header{Name: "x/LICENSE", Mode: 0o600})
	for name, tc := range map[string]struct {
		breakIt func(*fakeKTQ)
		want    string
	}{
		"a wrong checksum":     {func(f *fakeKTQ) { f.badSum = true }, "does not match the repository's checksum"},
		"no plugins in it":     {func(f *fakeKTQ) { f.archive = noPlugins }, "The plugins could not be unpacked: the archive has no Radiance plugins"},
		"another size than it": {func(f *fakeKTQ) { f.size = 7 }, "but 7 bytes were expected"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, site := ktqServer(t)
			good := site.archive
			site.set(tc.breakIt)
			if rec := postKTQ(s, ktq19); rec.Code != http.StatusAccepted {
				t.Fatalf("download: %d %s", rec.Code, rec.Body)
			}
			if v := waitKTQState(t, s, ktq19, downloadFailed); !strings.Contains(v.Error, tc.want) {
				t.Errorf("error %q", v.Error)
			}
			if sets := radiance.ListPluginSets(s.cfg.ModelsPath()); len(sets) != 0 {
				t.Errorf("sets %+v", sets)
			}
			if body := ktqOfferHTML(t, s, "2.14.0"); !strings.Contains(body, "Failed: ") || !strings.Contains(body, ">Retry<") {
				t.Errorf("dialog: %s", body)
			}
			if name == "no plugins in it" {
				// Only toolchest knows of this one.
				testutil.Eventually(t, s.downloader.Idle, "the download did not end")
				newKTQDownloader(s)
				if v := ktqState(t, s, ktq19); v.State != downloadFailed || !strings.Contains(v.Error, tc.want) {
					t.Errorf("after the downloader forgot it: %+v", v)
				}
				// A new try that the user stops does not show the old reason.
				hold := make(chan struct{})
				defer close(hold)
				site.set(func(f *fakeKTQ) { f.archive, f.hold = good, hold })
				postKTQ(s, ktq19)
				waitKTQPart(t, s, ktq19)
				s.downloader.Cancel(huggingface.StartToID(radiance.KTQRepo, ktqArchiveName(ktq19)))
				if v := ktqState(t, s, ktq19); v.State != downloadUnfinished || v.Error != "" {
					t.Errorf("after a stop: %+v", v)
				}
			}
			site.set(func(f *fakeKTQ) { f.badSum, f.size, f.archive = false, 0, good })
			if rec := postKTQ(s, ktq19); rec.Code/100 != 2 {
				t.Fatalf("again: %d %s", rec.Code, rec.Body)
			}
			waitKTQState(t, s, ktq19, downloadDone)
		})
	}
}

// Nothing starts a second time while a build is on its way, also while it
// is unpacked.
func TestKTQDownloadOnce(t *testing.T) {
	s, _, site := ktqServer(t)
	unpacking, goOn, unpacked := make(chan struct{}), make(chan struct{}), 0
	s.ktqUnpackFn = func(archive, root, name string) error {
		unpacked++
		close(unpacking)
		<-goOn
		return radiance.UnpackPlugins(archive, root, name)
	}
	hold := make(chan struct{})
	site.set(func(f *fakeKTQ) { f.hold = hold })
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if rec := postKTQ(s, ktq19); rec.Code != http.StatusAccepted {
				t.Errorf("download: %d %s", rec.Code, rec.Body)
			}
		})
	}
	wg.Wait()
	waitKTQState(t, s, ktq19, downloadRunning)
	close(hold)
	<-unpacking
	for range 2 {
		rec := radianceHTMX(s, "POST", "/api/radiance/plugins/download", url.Values{"tag": {ktq19}})
		if body := rec.Body.String(); rec.Code != http.StatusOK || !strings.Contains(body, "Unpacking…") || !strings.Contains(body, `hx-trigger="every 2s"`) {
			t.Errorf("while it is unpacked: %d %s", rec.Code, body)
		}
	}
	if v := ktqState(t, s, ktq19); v.State != downloadUnpacking {
		t.Errorf("state %+v", v)
	}
	close(goOn)
	waitKTQState(t, s, ktq19, downloadDone)
	if unpacked != 1 || site.sent() != 1 {
		t.Errorf("%d downloads, %d times unpacked", site.sent(), unpacked)
	}
}

// A restart during the download: what was there is kept, and the build is
// a set at the end.
func TestKTQDownloadAfterRestart(t *testing.T) {
	s, _, site := ktqServer(t)
	hold := make(chan struct{})
	defer close(hold)
	site.set(func(f *fakeKTQ) { f.hold = hold })
	postKTQ(s, ktq19)
	waitKTQPart(t, s, ktq19)
	recs := s.downloader.Interrupted()
	if len(recs) != 1 {
		t.Fatalf("running downloads: %+v", recs)
	}

	// The user stops it: the rest can be downloaded later.
	if err := s.downloader.Cancel(recs[0].ID); err != nil {
		t.Fatal(err)
	}
	if v := ktqState(t, s, ktq19); v.State != downloadUnfinished || v.Percent == 0 {
		t.Errorf("after a stop: %+v", v)
	}
	testutil.Eventually(t, s.downloader.Idle, "the download did not end")

	s.ktqManifests.Delete(ktq19)
	newKTQDownloader(s)
	s.resumeInterruptedDownloads(recs)
	waitKTQState(t, s, ktq19, downloadDone)
	if site.sent() != 2 {
		t.Errorf("%d answers with the archive", site.sent())
	}

	// Not while Radiance is off.
	os.RemoveAll(radiance.PluginSetDir(s.cfg.ModelsPath(), "radiance-"+ktq19))
	s.cfg.RadianceEnabled = false
	s.resumeInterruptedDownloads(recs)
	if !s.downloader.Idle() || site.sent() != 2 {
		t.Error("the download started while Radiance is off")
	}
}

// The list of builds cannot be read while a download runs.
func TestKTQDownloadWithoutTheList(t *testing.T) {
	s, _, site := ktqServer(t)
	hold := make(chan struct{})
	site.set(func(f *fakeKTQ) { f.hold = hold })
	postKTQ(s, ktq19)
	waitKTQPart(t, s, ktq19)
	ktqSiteDown(t, s, site)
	if v := ktqState(t, s, ktq19); v.State != downloadRunning || v.SizeBytes != int64(len(site.archive)) {
		t.Errorf("state %+v", v)
	}
	close(hold)
	waitKTQState(t, s, ktq19, downloadDone)
}

func TestKTQOffer(t *testing.T) {
	const native = "Plugins are native code from a third party."
	s, eng, site := ktqServer(t)
	check := func(what, tag string, want, not []string) {
		t.Helper()
		body := ktqOfferHTML(t, s, tag)
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: no %q in\n%s", what, w, body)
			}
		}
		for _, n := range not {
			if strings.Contains(body, n) {
				t.Errorf("%s: %q in\n%s", what, n, body)
			}
		}
	}
	const newest, older = "radiance-ktq r0.7.19 for Radiance 2.14.0", "radiance-ktq r0.7.18 for Radiance 2.14.0"
	// A build whose manifest cannot be used does not hide the others.
	site.set(func(f *fakeKTQ) { f.odd = ktq19 })
	check("an unknown layout", "2.14.0", []string{newest, older, native}, []string{"could not be read"})
	if rec := postKTQ(s, ktq19); !strings.Contains(rec.Body.String(), "the manifest of "+ktq19+" cannot be used: it has no file for linux on x86_64") {
		t.Errorf("download of an unknown layout: %d %s", rec.Code, rec.Body)
	}
	site.set(func(f *fakeKTQ) { f.odd = "" })
	check("both builds", "2.14.0", []string{newest, older, "Other builds", native, `hx-post="/api/radiance/plugins/download"`, ktq19}, []string{"r0.7.14", "<details style=\"margin:0 0 0.25rem;\" open"})
	check("one build", "2.13.0", []string{"radiance-ktq r0.7.14 for Radiance 2.13.0", native}, []string{"Other builds", "r0.7.19"})
	eng.Images["stilldeadcode/radiance:2.15.0"] = true
	check("no build", "2.15.0", []string{"radiance-ktq has no build for Radiance 2.15.0. The newest one is for 2.14.0."}, []string{native, "hx-post"})
	check("no version", "latest", []string{"does not know the Radiance version of this image"}, []string{native, "hx-post"})
	check("no image yet", "other", nil, []string{"<"})

	var api struct {
		RadianceVersion string         `json:"radiance_version"`
		Builds          []ktqBuildJSON `json:"builds"`
		Note            string         `json:"note"`
	}
	getAPI := func() *httptest.ResponseRecorder {
		t.Helper()
		api.Builds, api.Note = nil, ""
		rec := radianceAPI(s, "GET", "/api/radiance/plugins/builds?image="+rad2140, "")
		json.Unmarshal(rec.Body.Bytes(), &api)
		return rec
	}
	getAPI()
	if api.RadianceVersion != "2.14.0" || len(api.Builds) != 2 || api.Builds[0].Tag != ktq19 || api.Builds[0].State != downloadMissing ||
		api.Builds[0].SizeBytes != int64(len(site.archive)) || api.Builds[0].Published == nil || api.Builds[1].Set != "radiance-"+ktq18 || api.Note != "" {
		t.Errorf("API: %+v", api)
	}

	// What is on the disk is not offered.
	radiancetest.WritePluginSet(t, s.cfg.ModelsPath(), "radiance-"+ktq19)
	check("newest on the disk", "2.14.0", []string{"Other builds", older, native}, []string{newest})
	radiancetest.WritePluginSet(t, s.cfg.ModelsPath(), "radiance-"+ktq18)
	check("both on the disk", "2.14.0", nil, []string{newest, older, "Other builds", native})

	// Other cards get nothing, also when the site is down.
	gpus := s.testGPUReadings
	s.testGPUReadings = func() []monitor.GPUInfo {
		return []monitor.GPUInfo{{Index: 0, Arch: "gfx1100"}, {Index: 1, Arch: "gfx1201", IsIGPU: true}}
	}
	check("RDNA3", "2.13.0", nil, []string{"<small", "radiance-ktq"})
	if rec := getAPI(); rec.Code != http.StatusOK || api.Note != ktqNoGPU || len(api.Builds) != 0 {
		t.Errorf("RDNA3: %d %s", rec.Code, rec.Body)
	}
	if rec := postKTQ(s, ktq14); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), ktqNoGPU) {
		t.Errorf("RDNA3 download: %d %s", rec.Code, rec.Body)
	}
	ktqSiteDown(t, s, site)
	check("RDNA3, site down", "2.13.0", nil, []string{"<small", "radiance-ktq"})
	s.testGPUReadings = gpus
	check("site down", "2.13.0", []string{"The list of radiance-ktq&#39;s builds could not be read: ", "answered HTTP 503"}, []string{native, "hx-post"})
	if rec := getAPI(); rec.Code != http.StatusBadGateway {
		t.Errorf("site down: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceHTMX(s, "GET", "/api/radiance/instances/form", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `hx-get="/api/radiance/plugins/builds"`) {
		t.Errorf("the dialog: %d", rec.Code)
	}
	if site.sent() != 0 {
		t.Errorf("%d downloads that nobody asked for", site.sent())
	}
}

func TestKTQRefusals(t *testing.T) {
	s, _, site := ktqServer(t)
	check := func(method, path, body string, code int, want string) {
		t.Helper()
		rec := radianceAPI(s, method, path, body)
		if rec.Code != code || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s %s %s: %d %s", method, path, body, rec.Code, rec.Body)
		}
	}
	const download, status = "/api/radiance/plugins/download", "/api/radiance/plugins/status?tag="
	check("POST", download, `{"tag":"ktq-2.14.0-r0.7.19/../x"}`, http.StatusBadRequest, "is not the tag of a radiance-ktq build")
	check("GET", status+"..%2Fx", "", http.StatusBadRequest, "is not the tag of a radiance-ktq build")
	check("GET", "/api/radiance/plugins/builds", "", http.StatusBadRequest, "name an image")
	check("POST", download, `{"tag":"ktq-9.9.9-r1"}`, http.StatusNotFound, "no such build")
	check("GET", status+"ktq-9.9.9-r1", "", http.StatusOK, `"state":"missing"`)

	// Another download takes the rest of the disk.
	hold := make(chan struct{})
	site.set(func(f *fakeKTQ) { f.hold = hold })
	if _, err := s.downloader.StartToAt(sourceKTQ, radiance.KTQRepo, ktq18, ktqArchiveName(ktq18), t.TempDir(), 1<<50, func(string, int64) {}, ""); err != nil {
		t.Fatal(err)
	}
	check("POST", download, `{"tag":"`+ktq19+`"}`, http.StatusInsufficientStorage, "Not enough disk space")
	close(hold)
	testutil.Eventually(t, s.downloader.Idle, "the other download did not end")

	site.set(func(f *fakeKTQ) { f.down = true })
	check("POST", download, `{"tag":"`+ktq19+`"}`, http.StatusBadGateway, "answered HTTP 503")
	s.cfg.RadianceEnabled = false
	check("POST", download, `{"tag":"`+ktq19+`"}`, http.StatusConflict, "off")
	check("GET", status+ktq19, "", http.StatusConflict, "off")
	check("GET", "/api/radiance/plugins/builds?image="+rad2140, "", http.StatusConflict, "off")
	if site.sent() > 1 || len(radiance.ListPluginSets(s.cfg.ModelsPath())) != 0 {
		t.Errorf("%d downloads", site.sent())
	}
}

func TestRadianceImageVersion(t *testing.T) {
	s, eng, _ := radianceUIServer(t)
	label := func(v string) map[string]string { return map[string]string{"org.opencontainers.image.version": v} }
	eng.Images["stilldeadcode/radiance:latest"], eng.Images["radiance:local"], eng.Images["radiance:odd"] = true, true, true
	eng.ImageLabels = map[string]map[string]string{"stilldeadcode/radiance:latest": label("2.14.0"), "radiance:local": label("2.13.0"), "radiance:odd": label("main")}
	for image, want := range map[string]string{
		"stilldeadcode/radiance:latest":           "2.14.0",
		"radiance:local":                          "2.13.0",
		"radiance:odd":                            "",
		"radiance:2.14.0":                         "", // not Docker Hub's, and not on the disk
		"stilldeadcode/radiance:2.12.1":           "2.12.1",
		"docker.io/stilldeadcode/radiance:2.12.1": "2.12.1",
		"stilldeadcode/radiance:edge":             "",
		"":                                        "",
	} {
		if got := s.radianceImageVersion(context.Background(), image); got != want {
			t.Errorf("%q: %q, want %q", image, got, want)
		}
	}
	s.engine, s.engineErr = nil, errors.New("none")
	if got := s.radianceImageVersion(context.Background(), rad2140); got != "2.14.0" {
		t.Errorf("without an engine: %q", got)
	}
}
