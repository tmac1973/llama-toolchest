package api

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/presets"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// rangeHub sends the files of Hugging Face repos, by "owner/name/file".
type rangeHub struct {
	mu    sync.Mutex
	files map[string][]byte
	// noRanges sends whole files only, and refuse is a status for all.
	noRanges bool
	refuse   int
	// got are the Range headers of the requests, auth the last token.
	got  []string
	auth string
	// hold, when set, stops each answer until it is closed.
	hold chan struct{}
}

func (f *rangeHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.got = append(f.got, r.Header.Get("Range"))
	f.auth = r.Header.Get("Authorization")
	body, ok := f.files[strings.Replace(strings.TrimPrefix(r.URL.Path, "/"), "/resolve/main/", "/", 1)]
	noRanges, refuse, hold := f.noRanges, f.refuse, f.hold
	f.mu.Unlock()
	if hold != nil {
		<-hold
	}
	switch {
	case refuse != 0:
		w.WriteHeader(refuse)
	case !ok:
		http.NotFound(w, r)
	case noRanges:
		w.Write(body)
	default:
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
	}
}

// requests returns the ranges asked for since the last call.
func (f *rangeHub) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.got
	f.got = nil
	return got
}

// bigRadFile is a RadFile laid out as most real ones: between the
// quantisation and the architecture are megabytes of other strings. The
// strings start at stringsAt.
func bigRadFile(arch, quant string, stringsAt int) []byte {
	const archAt = 3 << 20
	out := make([]byte, stringsAt+archAt)
	copy(out, radiancetest.RadFile("", "")[:248])
	copy(out[stringsAt+1:], quant)
	out = append(append(out, arch...), 0)
	for off, v := range map[int]int{16: archAt, 32: 1, 56: stringsAt, 64: len(out) - stringsAt} {
		binary.LittleEndian.PutUint64(out[off:], uint64(v))
	}
	return out
}

// needsServer is radianceServer with files in the repo o/r, on a fake
// Hugging Face, and with images of Radiance that serve qwen4 at iq8r and
// quokka without a quantisation.
func needsServer(t *testing.T, files map[string][]byte) (*Server, *radiancetest.FakeEngine, *rangeHub) {
	t.Helper()
	s, eng, _ := radianceServer(t)
	eng.PluginsLogs = radiancetest.PluginLines("qwen4 @ iq8r, qwen4 @ fp8", "quokka @ (unquantised)")
	eng.Images[rad2130], eng.Images[rad2140] = true, true
	hub := &rangeHub{files: map[string][]byte{}}
	var list []modelsource.RepoFile
	for name, body := range files {
		hub.files["o/r/"+name] = body
		list = append(list, modelsource.RepoFile{Path: name, Size: int64(len(body)), SHA256: "sum of " + name})
	}
	s.hfRepoFake = &hfFake{files: map[string][]modelsource.RepoFile{"o/r": list}}
	srv := httptest.NewServer(hub)
	t.Cleanup(srv.Close)
	s.presets = presets.NewFetcher(t.TempDir(), "")
	s.presets.HFBase = srv.URL
	return s, eng, hub
}

func needsPath(file string) string {
	return "/api/radiance/models/needs?repo=o/r&file=" + url.QueryEscape(file)
}

func getNeed(t *testing.T, s *Server, file string) radianceNeedView {
	t.Helper()
	rec := radianceAPI(s, "GET", needsPath(file), "")
	var v radianceNeedView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", file, rec.Code, rec.Body)
	}
	return v
}

// needNote is what the file list shows beside a file.
func needNote(t *testing.T, s *Server, file string) string {
	t.Helper()
	rec := radianceHTMX(s, "GET", needsPath(file), nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", file, rec.Code, rec.Body)
	}
	return strings.TrimSpace(rec.Body.String())
}

func TestRadianceModelNeeds(t *testing.T) {
	for name, tc := range map[string]struct {
		file []byte
		want radianceNeedView
		note string // in the page, "" for an empty one
	}{
		"served":      {radiancetest.RadFile("qwen4", "iq8r"), radianceNeedView{"qwen4", "iq8r", "yes", "", 0, ""}, ""},
		"unquantised": {radiancetest.RadFile("quokka", ""), radianceNeedView{"quokka", "", "yes", "", 0, ""}, ""},
		"ktq":         {radiancetest.RadFile("qwen4", "ktq"), radianceNeedView{"qwen4", "ktq", "no", "radiance-ktq", 0, ""}, ">needs radiance-ktq<"},
		"exl3":        {radiancetest.RadFile("glm", "exl3"), radianceNeedView{"glm", "exl3", "no", "radiance-ktq", 0, ""}, ">needs radiance-ktq<"},
		"no plugin":   {radiancetest.RadFile("quokka", "w8a8_fwht128"), radianceNeedView{"quokka", "w8a8_fwht128", "no", "", 0, ""}, ">needs a plugin for quokka at w8a8_fwht128<"},
		// The table does not say all about these.
		"fp8":        {radiancetest.RadFile("qwen4", "fp8_e4m3"), radianceNeedView{"qwen4", "fp8_e4m3", "unknown", "", 0, ""}, ""},
		"sidecar":    {radiancetest.RadFile("qwen4", "sidecar"), radianceNeedView{"qwen4", "sidecar", "unknown", "", 0, ""}, ""},
		"drafter":    {radiancetest.RadFile("qwen4", "drafter"), radianceNeedView{"qwen4", "drafter", "unknown", "", 0, ""}, ""},
		"no header":  {[]byte("this is no .rad file"), radianceNeedView{"", "", "unknown", "", 0, ""}, ""},
		"empty file": {nil, radianceNeedView{"", "", "unknown", "", 0, ""}, ""},
		"format 1":   {radiancetest.RadFileVersion(1), radianceNeedView{"", "", "unknown", "", 1, ""}, ">format 1: Radiance 2 does not load it<"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, _ := needsServer(t, map[string][]byte{"m.rad": tc.file})
			note := needNote(t, s, "m.rad")
			if (tc.note == "") != (note == "") || !strings.Contains(note, tc.note) {
				t.Errorf("note %q, want %q", note, tc.note)
			}
			if got := getNeed(t, s, "m.rad"); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

// A read takes few and small requests, with the token, and a second ask none
// at all.
func TestRadianceModelNeedsRequests(t *testing.T) {
	s, _, hub := needsServer(t, map[string][]byte{
		"near.rad":      append(radiancetest.RadFile("qwen4", "ktq"), make([]byte, 1<<20)...),
		"a b/big#1.rad": bigRadFile("qwen4", "ktq", 248),
		"far.rad":       bigRadFile("qwen4", "ktq", 8<<20),
	})
	s.cfg.HFToken = "hf_test"
	for file, want := range map[string][]string{
		"near.rad":      {"bytes=0-16383"},
		"a b/big#1.rad": {"bytes=0-16383", "bytes=3145976-"},
		"far.rad":       {"bytes=0-16383", "bytes=8388609-8404992", "bytes=11534336-"},
	} {
		first := getNeed(t, s, file)
		got := hub.requests()
		if first.Arch != "qwen4" || first.Quant != "ktq" || !slices.EqualFunc(got, want, strings.HasPrefix) {
			t.Errorf("%s: %+v with the requests %q, want %q", file, first, got, want)
		}
		if hub.auth != "Bearer hf_test" {
			t.Errorf("%s: the token is %q", file, hub.auth)
		}
		if again := getNeed(t, s, file); again != first || len(hub.requests()) != 0 {
			t.Errorf("%s: a second read: %+v", file, again)
		}
	}
}

// The note about the format says what the header has and what to do. The
// answer is kept, as it is for a file that toolchest can read.
func TestRadianceModelNeedsFormat(t *testing.T) {
	s, eng, hub := needsServer(t, map[string][]byte{"old.rad": radiancetest.RadFileVersion(1), "new.rad": radiancetest.RadFileVersion(3), "m.rad": radiancetest.RadFile("qwen4", "iq8r")})
	wantTexts(t, needNote(t, s, "old.rad"), []string{"The header of this file has format version 1. Radiance 2 reads only version 2. Look for a newer file of this model."}, nil)
	wantTexts(t, needNote(t, s, "new.rad"), []string{"format 3: Radiance 2 does not load it", "This file may need a newer Radiance."}, []string{"Look for a newer file"})
	if n := len(hub.requests()); n != 2 {
		t.Errorf("%d requests for two headers", n)
	}
	body := radianceAPI(s, "GET", needsPath("old.rad"), "").Body.String()
	wantTexts(t, body, []string{`"format_version":1`, `"served":"unknown"`}, nil)
	if got := hub.requests(); len(got) != 0 || len(eng.PluginsRuns) != 0 {
		t.Errorf("a second ask: requests %q, rad-info %+v", got, eng.PluginsRuns)
	}
	wantTexts(t, radianceAPI(s, "GET", needsPath("m.rad"), "").Body.String(), []string{`"arch":"qwen4"`}, []string{"format_version"})
}

// A repo with many files does not ask Hugging Face for all at once.
func TestRadianceModelNeedsAtOnce(t *testing.T) {
	files := map[string][]byte{}
	for i := range radianceNeedReads + 3 {
		files[fmt.Sprintf("m%d.rad", i)] = radiancetest.RadFile("qwen4", "ktq")
	}
	s, _, hub := needsServer(t, files)
	hub.hold = make(chan struct{})
	asked := func() int {
		hub.mu.Lock()
		defer hub.mu.Unlock()
		return len(hub.got)
	}
	var wg sync.WaitGroup
	for file := range files {
		wg.Go(func() { radianceHTMX(s, "GET", needsPath(file), nil) })
	}
	testutil.Eventually(t, func() bool { return asked() >= radianceNeedReads }, "the reads did not start")
	time.Sleep(50 * time.Millisecond) // for one too many
	if n := asked(); n != radianceNeedReads {
		t.Errorf("%d reads at once, want %d", n, radianceNeedReads)
	}
	close(hub.hold)
	wg.Wait()
	if n := asked(); n != len(files) {
		t.Errorf("%d reads, want %d", n, len(files))
	}
}

// A host that refuses, or that sends no parts, leaves the need unknown. That
// is not kept.
func TestRadianceModelNeedsUnread(t *testing.T) {
	s, _, hub := needsServer(t, map[string][]byte{"far.rad": bigRadFile("quokka", "ktq", 248)})
	for name, change := range map[string]func(){
		"refused":   func() { hub.noRanges, hub.refuse = false, http.StatusUnauthorized },
		"no ranges": func() { hub.noRanges, hub.refuse = true, 0 },
	} {
		change()
		if note := needNote(t, s, "far.rad"); note != "" {
			t.Errorf("%s: the page shows %q", name, note)
		}
		if got := getNeed(t, s, "far.rad"); got != (radianceNeedView{Served: "unknown"}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
	hub.noRanges, hub.refuse = false, 0
	if got := getNeed(t, s, "far.rad"); got.Plugins != "radiance-ktq" {
		t.Errorf("after the host answers again: %+v", got)
	}
}

// The image that counts is the stock one with the highest version.
func TestRadianceModelNeedsImage(t *testing.T) {
	const rad290, latest, fork = "stilldeadcode/radiance:2.9.0", "stilldeadcode/radiance:latest", "someone/radiance:9.0.0"
	s, eng, _ := needsServer(t, map[string][]byte{"m.rad": radiancetest.RadFile("qwen4", "iq8r")})
	eng.Images[rad290], eng.Images[latest], eng.Images[fork] = true, true, true
	if got := getNeed(t, s, "m.rad"); got.Served != "yes" {
		t.Errorf("%+v", got)
	}
	if len(eng.PluginsRuns) != 1 || eng.PluginsRuns[0].Image != rad2140 {
		t.Errorf("rad-info ran in %+v, want %s once", eng.PluginsRuns, rad2140)
	}
	getNeed(t, s, "m.rad")
	if len(eng.PluginsRuns) != 1 {
		t.Errorf("rad-info ran %d times, want once", len(eng.PluginsRuns))
	}

	for _, ref := range []string{rad2130, rad2140, rad290} {
		delete(eng.Images, ref)
	}
	if got := getNeed(t, s, "m.rad"); got.Served != "unknown" || got.Arch != "qwen4" {
		t.Errorf("without a version on the disk: %+v", got)
	}
	// An image that does not list its plugins.
	eng.Images[rad290], eng.PluginsLogs = true, nil
	if got := getNeed(t, s, "m.rad"); got.Served != "unknown" {
		t.Errorf("without a table: %+v", got)
	}
	s.engine, s.radianceMgr = nil, radiance.NewManager(nil)
	if got := getNeed(t, s, "m.rad"); got.Served != "unknown" {
		t.Errorf("without an engine: %+v", got)
	}
}

// The note of a file that needs radiance-ktq does not wait for the image.
func TestRadianceModelNeedsKTQWithoutImage(t *testing.T) {
	s, eng, _ := needsServer(t, map[string][]byte{"m.rad": radiancetest.RadFile("qwen4", "ktq")})
	wantTexts(t, needNote(t, s, "m.rad"), []string{"needs radiance-ktq", "Choose or download the set under Advanced, Plugins"}, nil)
	if len(eng.PluginsRuns) != 0 {
		t.Errorf("rad-info ran: %+v", eng.PluginsRuns)
	}
}

func TestRadianceModelNeedsBadRequest(t *testing.T) {
	s, _, hub := needsServer(t, map[string][]byte{"m.rad": radiancetest.RadFile("qwen4", "ktq")})
	for path, want := range map[string]int{
		needsPath("other.rad"): http.StatusNotFound,
		needsPath(""):          http.StatusNotFound,
		"/api/radiance/models/needs?repo=o&file=m.rad":         http.StatusBadRequest,
		"/api/radiance/models/needs?repo=../r&file=../etc.rad": http.StatusBadRequest,
	} {
		if rec := radianceAPI(s, "GET", path, ""); rec.Code != want {
			t.Errorf("%s: %d %s, want %d", path, rec.Code, rec.Body, want)
		}
	}
	s.cfg.RadianceEnabled = false
	if rec := radianceAPI(s, "GET", needsPath("m.rad"), ""); rec.Code != http.StatusNotFound {
		t.Errorf("with Radiance off: %d", rec.Code)
	}
	if got := hub.requests(); len(got) != 0 {
		t.Errorf("requests: %q", got)
	}
}

// Each .rad file of the list asks for its note, and the JSON list is as it was.
func TestRadianceRepoFilesAskNeeds(t *testing.T) {
	s, _, hub := needsServer(t, map[string][]byte{"a&b 1.rad": radiancetest.RadFile("qwen4", "ktq"), "README.md": nil})
	page := radianceHTMX(s, "GET", "/api/radiance/models/repo?repo=o/r", nil).Body.String()
	wantTexts(t, page, []string{`hx-get="/api/radiance/models/needs?repo=o%2Fr&file=a%26b&#43;1.rad" hx-trigger="load"`}, []string{"README.md"})
	if n := strings.Count(page, "/needs?"); n != 1 {
		t.Errorf("%d notes asked for, want 1", n)
	}
	if got := hub.requests(); len(got) != 0 {
		t.Errorf("the list waits for the headers: %q", got)
	}
	body := radianceAPI(s, "GET", "/api/radiance/models/repo?repo=o/r", "").Body.String()
	wantTexts(t, body, []string{`"a\u0026b 1.rad"`}, []string{"needs", "plugins"})
}
