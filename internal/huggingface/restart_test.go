package huggingface

import (
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// Any shard of a split GGUF starts the whole set, so a second shard of a
// set that is downloading must join that download, not start another one
// that writes the same .part files.
func TestStartShardsOfOneSetShareOneDownload(t *testing.T) {
	srv := stallingServer(t, 1<<20)
	d := NewDownloader(t.TempDir(), t.TempDir(), "")
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})

	const (
		first  = "UD-Q4_K_XL/Model-UD-Q4_K_XL-00001-of-00002.gguf"
		second = "UD-Q4_K_XL/Model-UD-Q4_K_XL-00002-of-00002.gguf"
	)
	id2, err := d.Start(t.Context(), "fake", "org/Model-GGUF", second, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Cancel(id2) })
	id1, err := d.Start(t.Context(), "fake", "org/Model-GGUF", first, 0)
	if err == nil {
		t.Error("Start of shard 1 while shard 2 of the same set downloads: no error")
	}
	if id1 != id2 {
		t.Errorf("shard IDs differ: %q and %q", id1, id2)
	}
	if n := len(d.ListActive()); n != 1 {
		t.Errorf("active downloads = %d, want 1", n)
	}
	if st, _ := d.Status(id2); st.Filename != first {
		t.Errorf("status filename = %q, want the first shard %q", st.Filename, first)
	}
}

// A download restarted inside the linger time of its last attempt gets a
// new entry under the same ID. The old attempt's cleanup must not remove
// it, or the running download drops out of the list and cannot be
// cancelled.
func TestRestartSurvivesOldCleanup(t *testing.T) {
	srv := stallingServer(t, 1<<20)
	d := NewDownloader(t.TempDir(), t.TempDir(), "")
	// The first attempt's cleanup waits until the restart is in place,
	// then runs, and the test is told when it has run.
	restarted := make(chan struct{})
	cleaned := make(chan struct{}, 4)
	d.lingerHook = func(cleanup func()) {
		<-restarted
		cleanup()
		cleaned <- struct{}{}
	}
	d.RegisterProvider("fake", Provider{URL: func(string, string) string { return srv.URL }})

	id, err := d.Start(t.Context(), "fake", "org/Model-GGUF", "model.gguf", 0)
	if err != nil {
		t.Fatal(err)
	}
	testutil.Eventually(t, func() bool {
		st, _ := d.Status(id)
		return st.BytesDownloaded > 0
	}, "first attempt never started")
	if err := d.Cancel(id); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Start(t.Context(), "fake", "org/Model-GGUF", "model.gguf", 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Cancel(id) })

	close(restarted)
	select {
	case <-cleaned:
	case <-time.After(testutil.EventuallyTimeout):
		t.Fatal("the first attempt's cleanup never ran")
	}
	st, ok := d.Status(id)
	if !ok || st.Status != "downloading" {
		t.Fatalf("restarted download after the old cleanup: ok=%v status=%q, want downloading", ok, st.Status)
	}
	if err := d.Cancel(id); err != nil {
		t.Errorf("Cancel of the restarted download: %v", err)
	}
}
