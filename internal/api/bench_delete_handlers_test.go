package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
)

// bdhServer returns a test server whose benchmark store holds the given
// runs (with no job, so they belong to the Ad-Hoc job).
func bdhServer(t *testing.T, ids ...string) *Server {
	t.Helper()
	s, _ := bjhServer(t)
	for _, id := range ids {
		r := perfRun(id)
		r.JobID = ""
		s.bench.Save(r)
	}
	return s
}

// bdhMakeUnwritable stops the store's next save: atomicfile writes a
// temporary file next to benchmarks.json, which a read-only folder
// refuses. The store must have saved once, so the folder exists.
func bdhMakeUnwritable(t *testing.T, dataDir string) {
	t.Helper()
	dir := filepath.Join(dataDir, "config")
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if f, err := os.CreateTemp(dir, "probe"); err == nil {
		f.Close()
		os.Remove(f.Name())
		t.Skip("folder is still writable (running as root?)")
	}
}

func bdhRunIDs(s *Server) []string {
	var ids []string
	for _, r := range s.bench.List() {
		ids = append(ids, r.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestDeleteBenchmarkHandler(t *testing.T) {
	t.Run("deletes the run", func(t *testing.T) {
		s := bdhServer(t, "r1", "r2")
		rec := httptest.NewRecorder()
		s.handleDeleteBenchmark(rec, bjhRequest(http.MethodDelete, "/api/benchmarks/r1", "", "r1"))
		if rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, want 204: %s", rec.Code, rec.Body.String())
		}
		if got := bdhRunIDs(s); !slices.Equal(got, []string{"r2"}) {
			t.Errorf("runs left = %v, want [r2]", got)
		}
	})
	t.Run("unknown run is 404", func(t *testing.T) {
		s := bdhServer(t, "r1")
		rec := httptest.NewRecorder()
		s.handleDeleteBenchmark(rec, bjhRequest(http.MethodDelete, "/x", "", "gone"))
		if rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("read-only store is 409", func(t *testing.T) {
		s := bdhServer(t)
		s.bench = bjhReadOnlyStore(t)
		rec := httptest.NewRecorder()
		s.handleDeleteBenchmark(rec, bjhRequest(http.MethodDelete, "/x", "", "r1"))
		if rec.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("failed save is 500 and keeps the run", func(t *testing.T) {
		dir := t.TempDir()
		s := bdhServer(t)
		s.bench = benchmark.NewStore(dir, nil)
		s.bench.Save(perfRun("r1"))
		bdhMakeUnwritable(t, dir)
		rec := httptest.NewRecorder()
		s.handleDeleteBenchmark(rec, bjhRequest(http.MethodDelete, "/x", "", "r1"))
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500: %s", rec.Code, rec.Body.String())
		}
		if _, err := s.bench.Get("r1"); err != nil {
			t.Errorf("the run is gone although the save failed: %v", err)
		}
	})
}

func TestBatchDeleteBenchmarksHandler(t *testing.T) {
	batch := func(s *Server, query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleBatchDeleteBenchmarks(rec, httptest.NewRequest(http.MethodDelete, "/api/benchmarks/batch"+query, nil))
		return rec
	}

	t.Run("missing ids is 400", func(t *testing.T) {
		s := bdhServer(t, "r1")
		for _, q := range []string{"", "?ids="} {
			if rec := batch(s, q); rec.Code != http.StatusBadRequest {
				t.Errorf("%q: status %d, want 400", q, rec.Code)
			}
		}
	})
	t.Run("skips runs that are already gone", func(t *testing.T) {
		s := bdhServer(t, "r1", "r2", "r3")
		rec := batch(s, "?ids=r1,gone,%20r3%20,,")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		if got := bdhRunIDs(s); !slices.Equal(got, []string{"r2"}) {
			t.Errorf("runs left = %v, want [r2]", got)
		}
	})
	t.Run("read-only store is 409", func(t *testing.T) {
		s := bdhServer(t)
		s.bench = bjhReadOnlyStore(t)
		if rec := batch(s, "?ids=r1"); rec.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("failed save is 500", func(t *testing.T) {
		dir := t.TempDir()
		s := bdhServer(t)
		s.bench = benchmark.NewStore(dir, nil)
		s.bench.Save(perfRun("r1"))
		s.bench.Save(perfRun("r2"))
		bdhMakeUnwritable(t, dir)
		if rec := batch(s, "?ids=r1,r2"); rec.Code != http.StatusInternalServerError {
			t.Fatalf("status %d, want 500: %s", rec.Code, rec.Body.String())
		}
		if got := bdhRunIDs(s); !slices.Equal(got, []string{"r1", "r2"}) {
			t.Errorf("runs left = %v, want both: the save failed", got)
		}
	})
}

func TestCompareBenchmarksHandler(t *testing.T) {
	compare := func(s *Server, query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleCompareBenchmarks(rec, httptest.NewRequest(http.MethodGet, "/api/benchmarks/compare"+query, nil))
		return rec
	}

	t.Run("missing ids is 400", func(t *testing.T) {
		s := bdhServer(t, "r1", "r2")
		if rec := compare(s, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("status %d, want 400", rec.Code)
		}
	})
	t.Run("fewer than two runs found is 400", func(t *testing.T) {
		s := bdhServer(t, "r1")
		rec := compare(s, "?ids=r1,gone")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "at least 2") {
			t.Errorf("body %q does not say why", rec.Body.String())
		}
	})
	t.Run("lists runs that are gone", func(t *testing.T) {
		s := bdhServer(t, "r1", "r2")
		rec := compare(s, "?ids=r1,gone,r2,,")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var got benchmark.ComparisonData
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("response is not JSON: %v\n%s", err, rec.Body.String())
		}
		if len(got.Runs) != 2 {
			t.Errorf("compared %d runs, want 2", len(got.Runs))
		}
		if !slices.Equal(got.MissingRunIDs, []string{"gone"}) {
			t.Errorf("MissingRunIDs = %v, want [gone]", got.MissingRunIDs)
		}
	})
}

// handleDeleteJob refuses the running job, the Ad-Hoc job and a bad runs
// value, and deletes anything else with the runs choice given.
func TestDeleteJobHandler(t *testing.T) {
	del := func(s *Server, id, query string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.handleDeleteJob(rec, bjhRequest(http.MethodDelete, "/api/benchmark-jobs/"+id+query, "", id))
		return rec
	}
	withRuns := func(t *testing.T) *Server {
		t.Helper()
		s, _ := bjhServer(t, benchmark.BenchmarkJob{ID: "job-a", Name: "a", Status: benchmark.JobStatusCompleted})
		r := perfRun("run-a")
		r.JobID = "job-a"
		s.bench.Save(r)
		return s
	}

	t.Run("running job is 409", func(t *testing.T) {
		s, _ := bjhServer(t)
		id := bjhStartBusyJob(t, s)
		rec := del(s, id, "")
		if rec.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409: %s", rec.Code, rec.Body.String())
		}
		if _, err := s.bench.GetJob(id); err != nil {
			t.Errorf("the running job was deleted: %v", err)
		}
	})
	t.Run("adhoc job is 400", func(t *testing.T) {
		s := withRuns(t)
		loose := perfRun("loose")
		loose.JobID = "" // a run with no job creates the Ad-Hoc job
		s.bench.Save(loose)
		rec := del(s, benchmark.AdhocJobID, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
		}
		if _, err := s.bench.GetJob(benchmark.AdhocJobID); err != nil {
			t.Errorf("the Ad-Hoc job was deleted: %v", err)
		}
	})
	t.Run("bad runs value is 400", func(t *testing.T) {
		s := withRuns(t)
		rec := del(s, "job-a", "?runs=shred")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d, want 400: %s", rec.Code, rec.Body.String())
		}
		if _, err := s.bench.GetJob("job-a"); err != nil {
			t.Errorf("a refused delete removed the job: %v", err)
		}
	})
	t.Run("unknown job is 404", func(t *testing.T) {
		s := withRuns(t)
		if rec := del(s, "gone", ""); rec.Code != http.StatusNotFound {
			t.Fatalf("status %d, want 404: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("read-only store is 409", func(t *testing.T) {
		s := withRuns(t)
		s.bench = bjhReadOnlyStore(t)
		if rec := del(s, "job-a", ""); rec.Code != http.StatusConflict {
			t.Fatalf("status %d, want 409: %s", rec.Code, rec.Body.String())
		}
	})
	t.Run("cascade deletes the runs", func(t *testing.T) {
		s := withRuns(t)
		if rec := del(s, "job-a", ""); rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, want 204: %s", rec.Code, rec.Body.String())
		}
		if _, err := s.bench.GetJob("job-a"); err == nil {
			t.Error("the job is still there")
		}
		if _, err := s.bench.Get("run-a"); err == nil {
			t.Error("the job's run is still there after a cascade delete")
		}
	})
	t.Run("orphan moves the runs to Ad-Hoc", func(t *testing.T) {
		s := withRuns(t)
		if rec := del(s, "job-a", "?runs=orphan"); rec.Code != http.StatusNoContent {
			t.Fatalf("status %d, want 204: %s", rec.Code, rec.Body.String())
		}
		r, err := s.bench.Get("run-a")
		if err != nil {
			t.Fatalf("the run was deleted with an orphan delete: %v", err)
		}
		if r.JobID != benchmark.AdhocJobID {
			t.Errorf("run job = %q, want %q", r.JobID, benchmark.AdhocJobID)
		}
	})
}
