package huggingface

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// A running download is in the list on disk with what it was started
// with, so a new downloader (after a restart) can read it back. Once it
// is paused, the list is empty, so a paused download stays paused.
func TestRunningListKeepsRunningDownload(t *testing.T) {
	const size = 1 << 20
	srv := stallingServer(t, size)
	data, gen := t.TempDir(), t.TempDir()
	d := NewDownloader(data, t.TempDir(), "")
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})

	final := FilePath(gen, "org/repo", "big.safetensors")
	d.ExpectSize(final, size)
	d.ExpectSHA256(final, "abc")
	id, err := d.StartToAt("fake", "org/repo", "rev1", "big.safetensors", gen, size, func(string, int64) {}, `{"kind":"gen-set","set":"s1"}`)
	if err != nil {
		t.Fatal(err)
	}
	// A second owner of the same file joins the download and the list.
	if _, err := d.StartToAt("fake", "org/repo", "rev1", "big.safetensors", gen, size, func(string, int64) {}, `{"kind":"gen-set","set":"s2"}`); err == nil {
		t.Fatal("second start: no 'already in progress' error")
	}

	got := NewDownloader(data, t.TempDir(), "").Interrupted()
	if len(got) != 1 {
		t.Fatalf("Interrupted = %d downloads, want 1", len(got))
	}
	rec := got[0]
	if rec.ID != id || rec.Source != "fake" || rec.ModelID != "org/repo" || rec.Revision != "rev1" ||
		rec.Filename != "big.safetensors" || rec.ExpectedBytes != size || rec.IDPrefix != "gen--" || rec.DestRoot != gen {
		t.Errorf("record = %+v", rec)
	}
	if len(rec.Owners) != 2 || rec.Owners[0] != `{"kind":"gen-set","set":"s1"}` || rec.Owners[1] != `{"kind":"gen-set","set":"s2"}` {
		t.Errorf("owners = %q", rec.Owners)
	}
	if len(rec.Files) != 1 || rec.Files[0] != (InterruptedFile{Path: final, Size: size, SHA256: "abc"}) {
		t.Errorf("files = %+v", rec.Files)
	}

	if err := d.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if got := NewDownloader(data, t.TempDir(), "").Interrupted(); len(got) != 0 {
		t.Errorf("after a pause, Interrupted = %+v, want none", got)
	}
	if _, err := os.Stat(filepath.Join(data, runningFileName)); !os.IsNotExist(err) {
		t.Errorf("the list file is still there after the last download ended: %v", err)
	}
}

// A download that completes leaves the list too.
func TestRunningListDropsCompleteDownload(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("hello"))
	}))
	defer srv.Close()
	data, models := t.TempDir(), t.TempDir()
	d := NewDownloader(data, models, "")
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})
	done := make(chan struct{})
	d.SetOnComplete(func(string, string, string, string, int64) { close(done) })
	if _, err := d.Start(t.Context(), "fake", "org/m", "m.gguf", 5); err != nil {
		t.Fatal(err)
	}
	<-done
	testutil.Eventually(t, func() bool { return len(NewDownloader(data, models, "").Interrupted()) == 0 },
		"the complete download stays in the list")
}

// Resume continues an interrupted download from its .part file and calls
// the owner's callback made again.
func TestResumeContinuesFromPart(t *testing.T) {
	const whole = "0123456789"
	var ranges []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ranges = append(ranges, r.Header.Get("Range"))
		if r.Header.Get("Range") == "bytes=4-" {
			w.Header().Set("Content-Range", "bytes 4-9/10")
			w.WriteHeader(http.StatusPartialContent)
			w.Write([]byte(whole[4:]))
			return
		}
		w.Write([]byte(whole))
	}))
	defer srv.Close()
	data, gen := t.TempDir(), t.TempDir()
	d := NewDownloader(data, t.TempDir(), "")
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})
	final := FilePath(gen, "org/m", "m.safetensors")
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final+".part", []byte(whole[:4]), 0o644); err != nil {
		t.Fatal(err)
	}

	got := make(chan string, 1)
	rec := Interrupted{ID: "gen--org--m--m.safetensors", Source: "fake", ModelID: "org/m", Filename: "m.safetensors",
		ExpectedBytes: 10, IDPrefix: "gen--", DestRoot: gen, Owners: []string{"o1"},
		Files: []InterruptedFile{{Path: final, Size: 10}}}
	id, err := d.Resume(rec, []FileDoneFunc{func(p string, _ int64) { got <- p }})
	if err != nil || id != rec.ID {
		t.Fatalf("Resume = %q, %v", id, err)
	}
	if p := <-got; p != final {
		t.Errorf("onDone path = %q, want %q", p, final)
	}
	b, _ := os.ReadFile(final)
	if string(b) != whole {
		t.Errorf("file = %q, want %q", b, whole)
	}
	if len(ranges) == 0 || ranges[len(ranges)-1] != "bytes=4-" {
		t.Errorf("requests had Range %q, want the last one bytes=4-", ranges)
	}
}

// An update's .part with no SHA-256 to check it starts again, as Update
// does: only a checked result may replace the old file from a resumed
// part.
func TestResumeStartsUncheckedUpdateAgain(t *testing.T) {
	var rng string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng = r.Header.Get("Range")
		w.Write([]byte("new contents"))
	}))
	defer srv.Close()
	data, models := t.TempDir(), t.TempDir()
	d := NewDownloader(data, models, "")
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})
	done := make(chan struct{})
	d.SetOnComplete(func(string, string, string, string, int64) { close(done) })
	final := filepath.Join(models, "org--m", "m.gguf")
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(final+".part", []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	rec := Interrupted{ID: "org--m--m.gguf", Source: "fake", ModelID: "org/m", Filename: "m.gguf", ExpectedBytes: 12}
	if _, err := d.Resume(rec, nil); err != nil {
		t.Fatal(err)
	}
	<-done
	if rng != "" {
		t.Errorf("Range = %q, want none (the unchecked part starts again)", rng)
	}
	if b, _ := os.ReadFile(final); string(b) != "new contents" {
		t.Errorf("file = %q", b)
	}
}

// Resume refuses a record whose owners and callbacks do not pair up.
func TestResumeOwnersMustMatchCallbacks(t *testing.T) {
	d := NewDownloader(t.TempDir(), t.TempDir(), "")
	if _, err := d.Resume(Interrupted{ID: "x", ModelID: "org/m", Filename: "m.gguf", Owners: []string{"a"}}, nil); err == nil {
		t.Error("Resume with one owner and no callback: no error")
	}
}

// A list from another version, or one that is not JSON, gives no
// downloads.
func TestInterruptedBadList(t *testing.T) {
	for _, body := range []string{"not json", `{"version": 99, "downloads": [{"id": "x"}]}`} {
		data := t.TempDir()
		if err := os.WriteFile(filepath.Join(data, runningFileName), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := NewDownloader(data, t.TempDir(), "").Interrupted(); len(got) != 0 {
			t.Errorf("%q: Interrupted = %+v, want none", body, got)
		}
	}
}
