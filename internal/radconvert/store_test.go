package radconvert

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestStoreRoundTripAndReadOnly(t *testing.T) {
	dir := t.TempDir()
	s := LoadStore(dir)
	if r := s.ReadOnlyReason(); r != "" {
		t.Fatalf("ReadOnlyReason = %q", r)
	}

	job := Job{
		ID:                   "job-1",
		Name:                 "Gemma4 IQ4R",
		Image:                "stilldeadcode/radiance:2.4.1",
		Source:               SourceSpec{Kind: SourceHFRepo, Repo: "google/gemma-4-31b-it"},
		Target:               TargetSpec{TP: 1, VRAMPerGPUMiB: 32768, TargetContextTokens: 65536, KVCacheDType: "i8"},
		PlannedHostPoolMiB:   16384,
		RecipeText:           "blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16\n",
		OutputSlug:           "gemma4-31b",
		OutputFilename:       "gemma4-31b-iq4r.rad",
		SuspendedRadianceIDs: []string{"main-tp4"},
		ServeHints:           &ServeHints{DraftMethod: "dflash2", Notes: []string{"keep bf16 norms"}},
		KLD:                  &KLDReport{MeanKLD: 0.018, Top1Agreement: 0.964, ScoredPositions: 16384},
		Publish:              &PublishRecord{RepoID: "me/gemma4-rad", Private: true, PublishedAt: time.Now().UTC()},
		Status:               JobStatusCompleted,
		CreatedAt:            time.Now().UTC(),
	}
	if err := s.AddJob(job); err != nil {
		t.Fatalf("AddJob: %v", err)
	}
	if err := s.AddJob(job); !errors.Is(err, ErrIDTaken) {
		t.Fatalf("duplicate AddJob err = %v, want ErrIDTaken", err)
	}

	cal := CalibrationRecord{
		ID:              "cal-1",
		Name:            "Gemma4 starter",
		SourceKey:       "google--gemma-4-31b-it",
		LayersCompleted: []LayerRange{{0, 24}, {24, 48}},
		DirPath:         CalibDir(dir, "cal-1"),
		Complete:        true,
		CreatedAt:       time.Now().UTC(),
	}
	if err := s.UpsertCalibration(cal); err != nil {
		t.Fatalf("UpsertCalibration: %v", err)
	}

	writeFile(t, gramPath(cal.DirPath, "blk.0.attn_q"), "data")

	// Reload from disk and verify round-trip.
	s2 := LoadStore(dir)
	got, err := s2.Job("job-1")
	if err != nil {
		t.Fatalf("reload Job: %v", err)
	}
	if got.PlannedHostPoolMiB != 16384 || len(got.SuspendedRadianceIDs) != 1 || got.KLD == nil || got.ServeHints == nil || got.Publish == nil {
		t.Errorf("reloaded job lost fields: %+v", got)
	}
	gotCal, err := s2.Calibration("cal-1")
	if err != nil || len(gotCal.LayersCompleted) != 2 {
		t.Errorf("reloaded calibration = %+v, %v", gotCal, err)
	}

	// Newer schema triggers read-only mode cleanly.
	os.WriteFile(StorePath(dir), []byte(`{"schema_version":999,"jobs":[]}`), 0o600)
	sRO := LoadStore(dir)
	if sRO.ReadOnlyReason() == "" {
		t.Errorf("expected non-empty ReadOnlyReason for newer schema")
	}
}

func TestStoreListsNewestFirst(t *testing.T) {
	s := LoadStore(t.TempDir())
	start := time.Now().UTC()
	for i, id := range []string{"b", "c", "a"} {
		at := start.Add(time.Duration(i) * time.Minute)
		if err := errors.Join(
			s.AddJob(Job{ID: id, CreatedAt: at}),
			s.UpsertCalibration(CalibrationRecord{ID: id, CreatedAt: at}),
			s.AddCorpus(CorpusEntry{ID: id, CreatedAt: at}),
		); err != nil {
			t.Fatal(err)
		}
	}
	var jobs, calibrations, corpora string
	for _, j := range s.Jobs() {
		jobs += j.ID
	}
	for _, c := range s.Calibrations() {
		calibrations += c.ID
	}
	for _, c := range s.Corpora() {
		corpora += c.ID
	}
	if jobs != "acb" || calibrations != "acb" || corpora != "acb" {
		t.Errorf("jobs %s, calibrations %s, corpora %s; want acb", jobs, calibrations, corpora)
	}
}
