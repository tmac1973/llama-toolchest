package api

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// steadyDownload downloads the same files some times, and reads their state
// all the time while the files come in. A page asks for the state only as
// long as it is "downloading", so there must be no other one before "done".
// remove deletes the files after each time.
func steadyDownload(t *testing.T, s *Server, remove, start func() error, state func() string) {
	t.Helper()
	for round := range 30 {
		if got := state(); got != downloadMissing {
			t.Fatalf("round %d: %q without the files, want %q", round, got, downloadMissing)
		}
		if err := start(); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(testutil.EventuallyTimeout)
		for got := state(); got != downloadDone; got = state() {
			if got != downloadRunning {
				t.Fatalf("round %d: %q during the download, want %q", round, got, downloadRunning)
			}
			if time.Now().After(deadline) {
				t.Fatalf("round %d: the download did not end", round)
			}
		}
		testutil.Eventually(t, s.downloader.Idle, "the downloads did not end")
		if err := remove(); err != nil {
			t.Fatal(err)
		}
	}
}

// removeAll deletes a folder, for steadyDownload.
func removeAll(dir string) func() error { return func() error { return os.RemoveAll(dir) } }

func TestStrataDownloadStateIsSteady(t *testing.T) {
	community := strataTarget{Repo: "fan/tune", Files: []string{"glimmer/glimmer.gguf", "q/qwen.gguf", "unknown/unknown.gguf",
		"mmproj-A-Q8.gguf", "mmproj-A-BF16.gguf", "extra/draft-mtp-Q4.gguf", "split/m-00001-of-00002.gguf"}}
	for name, c := range map[string]struct {
		rig    func(*testing.T) (*strataRig, *radDownloadFake)
		target strataTarget
	}{
		"files of a repo": {strataRepoRig, community},
		"tested build":    {strataModelRig, strataTarget{Build: "big"}},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := c.rig(t)
			steadyDownload(t, r.Server, removeAll(r.strataModelsDir()),
				func() error { return r.startStrataDownload(t.Context(), c.target) },
				func() string { return r.strataDownloadView(c.target, nil).State })
		})
	}
}

func TestBasaltDownloadStateIsSteady(t *testing.T) {
	r, _ := basaltModelRig(t)
	for name, file := range map[string]string{"one file": "ds-IQ1.basalt", "in parts": "full/ds-01.basalt"} {
		t.Run(name, func(t *testing.T) {
			target := basaltTarget{Repo: "acme/ds", File: file}
			steadyDownload(t, r.Server, removeAll(r.basaltModelsDir()),
				func() error { return r.startBasaltDownload(t.Context(), target) },
				func() string { return r.basaltPackView(basaltPack{basaltTarget: target}).State })
			// The list of the Models page has the same state, and no pack that
			// is not complete and does not download either.
			steadyDownload(t, r.Server, removeAll(r.basaltModelsDir()),
				func() error { return r.startBasaltDownload(t.Context(), target) },
				func() string {
					rows := r.basaltFileRows()
					switch {
					case len(rows) == 0:
						return downloadMissing
					case rows[0].Download != nil:
						return rows[0].Download.State
					case rows[0].Unfinished:
						return downloadUnfinished
					}
					return downloadDone
				})
		})
	}
}

func TestRadianceDownloadStateIsSteady(t *testing.T) {
	s, _ := radianceModelServer(t)
	target := radianceTarget{Repo: radCkptRepo}
	steadyDownload(t, s, removeAll(s.radModelsDir()),
		func() error { return s.startRadianceDownload(t.Context(), target) },
		func() string { return s.radianceDownloadView(target).State })
}

// setState is the state of a model set that the store has or not.
func setState(stored, complete, downloading bool) string {
	switch {
	case !stored:
		return downloadMissing
	case complete:
		return downloadDone
	case downloading:
		return downloadRunning
	}
	return downloadUnfinished
}

func TestGenSetDownloadStateIsSteady(t *testing.T) {
	s := genServer(t)
	const id = "flux2-klein-4b"
	steadyDownload(t, s,
		func() error { return errors.Join(s.gen.DeleteModelSet(id), os.RemoveAll(generation.ModelsDir(s.cfg))) },
		func() error {
			addFakeSizedSet(t, s, id)
			set, err := s.gen.ModelSet(id)
			return errors.Join(err, s.startSetDownloads(set))
		},
		func() string {
			for _, row := range s.genModelsView(s.gen).Sets {
				return setState(true, row.Complete, row.Downloading)
			}
			return setState(false, false, false)
		})
}

func TestForkSetDownloadStateIsSteady(t *testing.T) {
	s, _ := forkServer(t)
	f := testFork()
	steadyDownload(t, s,
		func() error {
			_, err := s.deleteForkSet(s.forks, f.ID, f.Sets[0].ID)
			return err
		},
		func() error {
			_, err := s.startForkSetDownload(s.forks, f, f.Sets[0])
			return err
		},
		func() string {
			row := s.forkModelsView(s.forks).Rows[0]
			return setState(row.Stored, row.Complete, row.Downloading)
		})
}
