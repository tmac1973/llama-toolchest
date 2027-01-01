package huggingface

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/filehash"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// joinedHub serves the parts of a file, and a downloader that gets them.
type joinedHub struct {
	d     *Downloader
	srv   *httptest.Server
	store *filehash.Store
	data  string
	root  string
	final string
	parts []Part
	whole string

	mu   sync.Mutex
	body map[string]string
	// got are the requests, "<part> <Range>".
	got []string
	// noRanges sends the whole part for every request. stall names a part
	// that stops after half of what was asked for, until release is closed.
	noRanges bool
	stall    string
	release  chan struct{}
}

// newJoinedHub has the parts "part one|", "part two|" and "end" of m.rad.
func newJoinedHub(t *testing.T) *joinedHub {
	t.Helper()
	h := &joinedHub{body: map[string]string{}, data: t.TempDir(), root: t.TempDir(), release: make(chan struct{})}
	for i, body := range []string{"part one|", "part two|", "end"} {
		name := fmt.Sprintf("m.rad.part-%02d", i)
		h.body[name] = body
		h.whole += body
		h.parts = append(h.parts, Part{Name: name, Size: int64(len(body)), SHA256: sha(body)})
	}
	h.srv = httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(h.srv.Close)
	t.Cleanup(h.open)
	h.final = FilePath(h.root, "o/r", "m.rad")
	if err := os.MkdirAll(filepath.Dir(h.final), 0o755); err != nil {
		t.Fatal(err)
	}
	h.store = filehash.Open(filepath.Join(h.data, "hashes.json"))
	h.d = h.downloader()
	return h
}

// downloader is a new downloader with the same folders, as after a restart.
func (h *joinedHub) downloader() *Downloader {
	d := NewDownloader(h.data, h.root, "")
	d.SetHashStore(h.store)
	d.RegisterProvider("fake", Provider{URL: func(_, file string) string { return h.srv.URL + "/" + file }})
	return d
}

func (h *joinedHub) open() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stall != "" {
		h.stall = ""
		close(h.release)
	}
}

func (h *joinedHub) serve(w http.ResponseWriter, r *http.Request) {
	name := path.Base(r.URL.Path)
	h.mu.Lock()
	h.got = append(h.got, strings.TrimSpace(name+" "+r.Header.Get("Range")))
	body, ok := h.body[name]
	noRanges, stall := h.noRanges, h.stall == name
	h.mu.Unlock()
	switch {
	case !ok:
		http.NotFound(w, r)
	case stall:
		w.Header().Set("Content-Length", fmt.Sprint(len(body)))
		w.Write([]byte(body[:len(body)/2]))
		w.(http.Flusher).Flush()
		select {
		case <-h.release:
		case <-r.Context().Done():
		}
	case noRanges:
		w.Write([]byte(body))
	default:
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader([]byte(body)))
	}
}

// requests returns the requests since the last call.
func (h *joinedHub) requests() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	got := strings.Join(h.got, ", ")
	h.got = nil
	return got
}

func (h *joinedHub) start(t *testing.T) string {
	t.Helper()
	id, err := h.d.StartJoined("fake", "o/r", "", "m.rad", h.root, h.parts, func(string, int64) {}, "")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// run downloads the file and returns the last status.
func (h *joinedHub) run(t *testing.T) DownloadStatus {
	t.Helper()
	id := h.start(t)
	testutil.Eventually(t, func() bool { return !h.d.Running(id) }, "the download did not end")
	st, _ := h.d.Status(id)
	return st
}

func (h *joinedHub) put(t *testing.T, file, body string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// read is a file's content, "-" when it is not there.
func (h *joinedHub) read(file string) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return "-"
	}
	return string(b)
}

// files are what is in the model's folder.
func (h *joinedHub) files(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(h.final))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// The parts end as one file with nothing beside it, and their hashes are
// known without another read.
func TestStartJoined(t *testing.T) {
	h := newJoinedHub(t)
	var gotPath string
	var gotSize int64
	id, err := h.d.StartJoined("fake", "o/r", "", "m.rad", h.root, h.parts, func(p string, n int64) { gotPath, gotSize = p, n }, "")
	if err != nil || id != StartToID("o/r", "m.rad") {
		t.Fatalf("StartJoined = %q, %v", id, err)
	}
	testutil.Eventually(t, func() bool { return !h.d.Running(id) }, "the download did not end")
	if st, _ := h.d.Status(id); st.Status != "complete" || st.BytesDownloaded != int64(len(h.whole)) {
		t.Errorf("status %+v", st)
	}
	if gotPath != h.final || gotSize != int64(len(h.whole)) {
		t.Errorf("onDone got %q, %d", gotPath, gotSize)
	}
	if got := h.read(h.final); got != h.whole {
		t.Errorf("file = %q, want %q", got, h.whole)
	}
	if got := h.files(t); !slices.Equal(got, []string{"m.rad"}) {
		t.Errorf("the folder has %q", got)
	}
	if got := h.requests(); got != "m.rad.part-00, m.rad.part-01, m.rad.part-02" {
		t.Errorf("requests: %s", got)
	}
	if sums, ok := h.store.LookupParts(h.final, []int64{9, 9, 3}); !ok || sums[2] != sha("end") {
		t.Errorf("recorded hashes %q, %v", sums, ok)
	}
	// Once it is there, it is not fetched again.
	if st := h.run(t); st.Status != "complete" || h.requests() != "" {
		t.Errorf("a second download: %+v", st)
	}
	if _, err := h.d.StartJoined("fake", "o/r", "", "m.rad", h.root, nil, nil, ""); err == nil {
		t.Error("no parts: no error")
	}
}

// A download goes on from what is on the disk, and reads that first: a part
// that is not the repository's, and what comes after it, is fetched again.
func TestJoinedGoesOn(t *testing.T) {
	for name, tc := range map[string]struct{ there, requests string }{
		"in the first part":   {"part", "m.rad.part-00 bytes=4-, m.rad.part-01, m.rad.part-02"},
		"in a later part":     {"part one|part", "m.rad.part-01 bytes=4-, m.rad.part-02"},
		"between two parts":   {"part one|", "m.rad.part-01, m.rad.part-02"},
		"all there":           {"part one|part two|end", ""},
		"more than all":       {"part one|part two|end of something else", ""},
		"a wrong first part":  {"Part one|part two|e", "m.rad.part-00, m.rad.part-01, m.rad.part-02"},
		"a wrong later part":  {"part one|Part two|e", "m.rad.part-01, m.rad.part-02"},
		"a wrong last part":   {"part one|part two|END", "m.rad.part-02"},
		"nothing in the file": {"", "m.rad.part-00, m.rad.part-01, m.rad.part-02"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newJoinedHub(t)
			h.put(t, h.final+".part", tc.there)
			if st := h.run(t); st.Status != "complete" {
				t.Fatalf("status %+v", st)
			}
			if got := h.read(h.final); got != h.whole {
				t.Errorf("file = %q, want %q", got, h.whole)
			}
			if got := h.requests(); got != tc.requests {
				t.Errorf("requests: %s, want %s", got, tc.requests)
			}
			if got := h.files(t); !slices.Equal(got, []string{"m.rad"}) {
				t.Errorf("the folder has %q", got)
			}
		})
	}
}

// An unfinished part that is not the start of the repository's part shows
// when the part is complete. Only that part is then fetched again.
func TestJoinedWrongStartOfPart(t *testing.T) {
	h := newJoinedHub(t)
	h.put(t, h.final+".part", "part one|PART")
	if st := h.run(t); st.Status != "failed" || !strings.Contains(st.Error, "m.rad.part-01 does not match the repository's checksum") {
		t.Fatalf("status %+v", st)
	}
	if got := h.read(h.final + ".part"); got != "part one|" {
		t.Errorf("left on the disk: %q", got)
	}
	h.requests()
	if st := h.run(t); st.Status != "complete" || h.read(h.final) != h.whole || h.requests() != "m.rad.part-01, m.rad.part-02" {
		t.Errorf("the next attempt: %+v, %q", st, h.read(h.final))
	}
}

// A part that is not what the repository lists fails the download. The file
// does not get its final name, and the parts before it stay.
func TestJoinedRefusesWrongPart(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"other content": {"part 222|", "m.rad.part-01 does not match the repository's checksum"},
		"too short":     {"part", "m.rad.part-01 is 4 bytes, but the repository lists 9"},
		"too long":      {"part two|and more", "m.rad.part-01 is larger than the 9 bytes"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newJoinedHub(t)
			h.body["m.rad.part-01"] = tc.body
			if st := h.run(t); st.Status != "failed" || !strings.Contains(st.Error, tc.want) || !strings.Contains(st.Error, "the parts before it were kept") {
				t.Errorf("status %+v, want %q", st, tc.want)
			}
			if got := h.read(h.final); got != "-" {
				t.Errorf("the final file is there: %q", got)
			}
			if got := h.read(h.final + ".part"); got != "part one|" {
				t.Errorf("left on the disk: %q", got)
			}
		})
	}
}

// A part that is gone from the repository fails the download too.
func TestJoinedPartGone(t *testing.T) {
	h := newJoinedHub(t)
	delete(h.body, "m.rad.part-02")
	if st := h.run(t); st.Status != "failed" || h.read(h.final) != "-" || h.read(h.final+".part") != "part one|part two|" {
		t.Errorf("status %+v, final %q, unfinished %q", st, h.read(h.final), h.read(h.final+".part"))
	}
}

// A host without a SHA-256 for a part has only its size checked. A host that
// sends whole files only makes a part start again, not the whole file.
func TestJoinedOtherHosts(t *testing.T) {
	h := newJoinedHub(t)
	h.noRanges = true
	h.parts[1].SHA256 = ""
	h.put(t, h.final+".part", "part one|PA")
	if st := h.run(t); st.Status != "complete" || h.read(h.final) != h.whole {
		t.Errorf("status %+v, file %q", st, h.read(h.final))
	}
	if got := h.requests(); got != "m.rad.part-01 bytes=2-, m.rad.part-02" {
		t.Errorf("requests: %s", got)
	}
	if _, ok := h.store.LookupParts(h.final, []int64{9, 9, 3}); ok {
		t.Error("hashes are recorded, and one is not known")
	}
}

// A restart in the middle of a part goes on from there. Until the end, the
// model has only its unfinished name.
func TestJoinedAfterRestart(t *testing.T) {
	h := newJoinedHub(t)
	h.stall = "m.rad.part-01"
	id := h.start(t)
	testutil.Eventually(t, func() bool { return h.read(h.final+".part") == "part one|part" }, "half of the second part did not arrive")
	if got := h.files(t); !slices.Equal(got, []string{"m.rad.part"}) {
		t.Errorf("the folder has %q", got)
	}
	if st, _ := h.d.Status(id); st.TotalBytes != int64(len(h.whole)) || st.BytesDownloaded != 9 || st.Filename != "m.rad [2/3]" {
		t.Errorf("status %+v", st)
	}

	// The list on the disk is that of a toolchest that was killed.
	recs := h.downloader().Interrupted()
	if len(recs) != 1 || recs[0].ID != id || !slices.Equal(recs[0].Parts, h.parts) || recs[0].ExpectedBytes != int64(len(h.whole)) {
		t.Fatalf("interrupted: %+v", recs)
	}
	if err := h.d.Cancel(id); err != nil {
		t.Fatal(err)
	}
	h.open()
	h.requests()
	h.d = h.downloader()
	recs[0].Owners = []string{"o"}
	done := make(chan string, 1)
	if got, err := h.d.Resume(recs[0], []FileDoneFunc{func(p string, _ int64) { done <- p }}); err != nil || got != id {
		t.Fatalf("Resume = %q, %v", got, err)
	}
	if p := <-done; p != h.final || h.read(h.final) != h.whole {
		t.Errorf("%s: %q", p, h.read(h.final))
	}
	if got := h.requests(); got != "m.rad.part-01 bytes=4-, m.rad.part-02" {
		t.Errorf("requests: %s", got)
	}
}

// An update keeps the old file until the new one is complete, and goes on
// after a restart only when a SHA-256 checks each part.
func TestJoinedUpdate(t *testing.T) {
	h := newJoinedHub(t)
	h.put(t, h.final, "the old file")
	h.put(t, h.final+".part", "")
	h.body["m.rad.part-02"] = "END"
	if st := h.run(t); st.Status != "failed" || h.read(h.final) != "the old file" {
		t.Errorf("status %+v, file %q", st, h.read(h.final))
	}
	h.body["m.rad.part-02"] = "end"
	h.requests()

	resume := func(parts []Part) string {
		rec := Interrupted{ID: StartToID("o/r", "m.rad"), Source: "fake", ModelID: "o/r", Filename: "m.rad",
			ExpectedBytes: 21, IDPrefix: "gen--", DestRoot: h.root, Owners: []string{"o"}, Parts: parts}
		done := make(chan struct{})
		if _, err := h.d.Resume(rec, []FileDoneFunc{func(string, int64) { close(done) }}); err != nil {
			t.Fatal(err)
		}
		<-done
		return h.requests()
	}
	if got := resume(h.parts); got != "m.rad.part-02" || h.read(h.final) != h.whole {
		t.Errorf("requests: %s; file %q", got, h.read(h.final))
	}
	testutil.Eventually(t, h.d.Idle, "the download did not end")

	h.put(t, h.final+".part", "part one|")
	unchecked := slices.Clone(h.parts)
	unchecked[0].SHA256 = ""
	if got := resume(unchecked); got != "m.rad.part-00, m.rad.part-01, m.rad.part-02" {
		t.Errorf("without a hash, requests: %s", got)
	}
}
