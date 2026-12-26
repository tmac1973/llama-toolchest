package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// ensureHeldCheckpoint runs EnsureCheckpoint for org/m in the background, and
// returns once the download of config.json is held.
func ensureHeldCheckpoint(t *testing.T, s *Server, ctx context.Context, fake *radDownloadFake) (wait func() error) {
	t.Helper()
	fake.mu.Lock()
	fake.hold["org/m/config.json"] = true
	fake.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := (&radConvertFetcher{s: s, poll: 5 * time.Millisecond}).EnsureCheckpoint(ctx, "org/m", nil)
		done <- err
	}()
	testutil.Eventually(t, func() bool {
		return fake.count("org/m/config.json") > 0 &&
			s.radianceDownloadView(radianceTarget{Repo: "org/m"}).State == "downloading"
	}, "the download does not start")
	return func() error {
		t.Helper()
		select {
		case err := <-done:
			return err
		case <-time.After(30 * time.Second):
			t.Fatal("EnsureCheckpoint does not return")
			return nil
		}
	}
}

func checkpointServer(t *testing.T, files ...modelsource.RepoFile) (*Server, *radDownloadFake) {
	t.Helper()
	s, _, _ := radianceServer(t)
	return s, fakeHub(t, s, map[string][]modelsource.RepoFile{"org/m": files})
}

var (
	checkpointConfig  = modelsource.RepoFile{Path: "config.json", Size: 20}
	checkpointWeights = modelsource.RepoFile{Path: "model.safetensors", Size: 40}
)

func TestRadConvertFetchesTheCheckpoint(t *testing.T) {
	s, fake := checkpointServer(t, checkpointConfig, checkpointWeights)
	f := &radConvertFetcher{s: s, poll: 5 * time.Millisecond}
	var log []string
	logf := func(line string) { log = append(log, line) }
	want := filepath.Join(s.radModelsDir(), "org--m")
	for _, step := range []string{"download complete", "already present"} {
		dir, err := f.EnsureCheckpoint(context.Background(), "org/m", logf)
		if err != nil || dir != want {
			t.Fatalf("EnsureCheckpoint = %q, %v", dir, err)
		}
		if !strings.Contains(log[len(log)-1], step) {
			t.Errorf("last log line %q, want %q", log[len(log)-1], step)
		}
	}
	if n := fake.count("org/m/model.safetensors"); n != 1 {
		t.Errorf("the weights were fetched %d times", n)
	}
}

func TestRadConvertFetchRefusals(t *testing.T) {
	s, _ := checkpointServer(t, checkpointConfig, checkpointWeights)
	f := &radConvertFetcher{s: s, poll: 5 * time.Millisecond}
	for repo, want := range map[string]string{"../m": "not a Hugging Face repo", "org/gone": "start checkpoint download"} {
		if _, err := f.EnsureCheckpoint(context.Background(), repo, nil); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", repo, err)
		}
	}
}

// A file that cannot be written ends the download with the reason.
func TestRadConvertFetchFails(t *testing.T) {
	s, _ := checkpointServer(t, checkpointConfig, checkpointWeights)
	// A folder is where the file must go.
	if err := os.MkdirAll(filepath.Join(s.radModelsDir(), "org--m", "model.safetensors", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := (&radConvertFetcher{s: s, poll: 5 * time.Millisecond}).EnsureCheckpoint(context.Background(), "org/m", nil)
	if err == nil || !strings.Contains(err.Error(), "org/m failed") {
		t.Errorf("err = %v", err)
	}
}

func TestRadConvertFetchStoppedByTheUser(t *testing.T) {
	s, fake := checkpointServer(t, checkpointConfig, checkpointWeights)
	wait := ensureHeldCheckpoint(t, s, context.Background(), fake)
	dl, _ := s.radianceDLs.get("org--m")
	for _, id := range slices.DeleteFunc(slices.Clone(dl.IDs), func(id string) bool { return id == "" }) {
		s.downloader.Cancel(id)
	}
	if err := wait(); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Errorf("err = %v", err)
	}
}

func TestRadConvertFetchCanceledJob(t *testing.T) {
	s, fake := checkpointServer(t, checkpointConfig, checkpointWeights)
	ctx, cancel := context.WithCancel(context.Background())
	wait := ensureHeldCheckpoint(t, s, ctx, fake)
	cancel()
	if err := wait(); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// The user deletes the model while it downloads.
func TestRadConvertFetchVanishedDownload(t *testing.T) {
	s, fake := checkpointServer(t, checkpointConfig, checkpointWeights)
	wait := ensureHeldCheckpoint(t, s, context.Background(), fake)
	s.radianceDLs.drop("org--m")
	if err := wait(); err == nil || !strings.Contains(err.Error(), "did not complete") {
		t.Errorf("err = %v", err)
	}
}

// All files arrive, but the repo has no config.json: this waited for ever.
func TestRadConvertFetchNotACheckpoint(t *testing.T) {
	s, _ := checkpointServer(t, checkpointWeights)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := (&radConvertFetcher{s: s, poll: 5 * time.Millisecond}).EnsureCheckpoint(ctx, "org/m", nil)
	if err == nil || !strings.Contains(err.Error(), "no config.json") {
		t.Errorf("err = %v", err)
	}
}
