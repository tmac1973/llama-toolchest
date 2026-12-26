package radconvert

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// stopWithin fails the test when Stop does not return.
func stopWithin(t *testing.T, r *Runner) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.Stop()
	}()
	select {
	case <-done:
	case <-time.After(testutil.EventuallyTimeout):
		t.Fatal("Stop did not return")
	}
}

func TestStopInterruptsTheActiveJobAndKeepsTheQueue(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(keepRunning)
	g.Start()
	a := g.enqueue(g.gpuJob())
	b := g.enqueue(g.job())
	g.waitContainer(a.ID)

	stopWithin(t, g.Runner)

	if got := g.saved(b.ID); got.Status != JobStatusQueued || !got.StartedAt.IsZero() {
		t.Errorf("the queued job is %s (%s), want it untouched", got.Status, got.Error)
	}
	got := g.saved(a.ID)
	if got.Status != JobStatusFailed || got.Error != interruptedError {
		t.Errorf("the active job is %s (%s), want it interrupted", got.Status, got.Error)
	}
	if st := stage(t, got, StageConvert); st.Status != StageFailed || st.Message != interruptedStage {
		t.Errorf("stage = %+v", st)
	}
	if g.eng.Containers() != 0 {
		t.Errorf("%d containers left", g.eng.Containers())
	}
	// Toolchest ends before a restart would, so the record must stay.
	if len(g.coord.restored) != 0 || !slices.Equal(got.SuspendedRadianceIDs, []string{"main-tp4"}) {
		t.Errorf("restored = %v, on record = %v; want main-tp4 only on record", g.coord.restored, got.SuspendedRadianceIDs)
	}

	// The next start of toolchest.
	g.store = LoadStore(g.dataDir)
	g.setOnStart(g.writeResults)
	g.newRunner(g.eng, nil)
	if err := g.RecoverOnStartup(context.Background()); err != nil {
		t.Fatalf("RecoverOnStartup: %v", err)
	}
	if !slices.Equal(g.coord.restored, []string{"main-tp4"}) || len(g.saved(a.ID).SuspendedRadianceIDs) != 0 {
		t.Errorf("restored = %v, on record = %v", g.coord.restored, g.saved(a.ID).SuspendedRadianceIDs)
	}
	g.Start()
	g.waitFor(b.ID, JobStatusCompleted)
	if _, err := g.Resume(a.ID); err != nil {
		t.Fatalf("Resume: %v", err)
	}
	g.waitFor(a.ID, JobStatusCompleted)
}

func TestStartAfterStopDoesNothing(t *testing.T) {
	g := newRunnerRig(t)
	stopWithin(t, g.Runner)
	g.Start()
	if g.started {
		t.Error("the worker runs after Stop")
	}
	stopWithin(t, g.Runner)
}

func TestRecoverOnStartupLeavesTheActiveJob(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(keepRunning)
	g.Start()
	job := g.enqueue(g.gpuJob())
	g.waitContainer(job.ID)
	if err := g.RecoverOnStartup(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := g.saved(job.ID); got.Status != JobStatusRunning || g.eng.Containers() != 1 || len(got.SuspendedRadianceIDs) != 1 {
		t.Errorf("job %s with %d containers, paused %v; want it untouched", got.Status, g.eng.Containers(), got.SuspendedRadianceIDs)
	}
}

// serverFields are the fields of a Job that Enqueue sets itself.
var serverFields = []string{
	"ID", "OutputRelPath", "OutputSizeBytes", "SuspendedRadianceIDs", "Status", "CurrentStage",
	"Stages", "KLD", "Error", "CreatedAt", "StartedAt", "FinishedAt", "Publish",
}

func TestEnqueueKeepsOnlyWhatAClientMayChoose(t *testing.T) {
	g := newRunnerRig(t)
	g.checkpoint("org--draft", `{"num_hidden_layers":1,"hidden_size":256}`)
	if err := g.store.UpsertCalibration(CalibrationRecord{ID: "cal-1", Complete: true}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"corpus-1", "corpus-2"} {
		if err := g.store.AddCorpus(CorpusEntry{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	then := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	sent := Job{
		ID: "..", Name: "n", Image: testImage,
		Source:             SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--m"},
		DraftSource:        &SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: "org--draft"},
		ExtraSetFlags:      []string{"a=b"},
		Target:             TargetSpec{TP: 2},
		PlannedHostPoolMiB: 1, RecipeName: "r", RecipeText: "blk.*.w rtn codes=i4\n", StripCalib: true,
		ReuseRADPath: "local--x/x.rad", OutputSlug: "demo", OutputFilename: "demo.rad",
		OutputRelPath: "../secret", OutputSizeBytes: 1,
		CalibrationID: "cal-1", CorpusID: "corpus-1", KLDCorpusID: "corpus-2", CalibLayersOverride: "chunk=1",
		RunCalibration: true, RunKLD: true, UseGPUConvert: true, GPUs: []int{0},
		PauseConflictingRadiance: true, KeepGPUsOnFailure: true, SuspendedRadianceIDs: []string{"main"},
		Status: JobStatusCompleted, CurrentStage: "x", Stages: []JobStage{{Name: "x"}},
		KLD: &KLDReport{ReportRelPath: "../../secret"}, ServeHints: &ServeHints{Notes: []string{"n"}},
		Error: "x", CreatedAt: then, StartedAt: then, FinishedAt: then, Publish: &PublishRecord{RepoID: "x/y"},
	}
	got := g.enqueue(sent)
	if !strings.HasPrefix(got.ID, "conv-") || got.Status != JobStatusQueued || got.CreatedAt.Equal(then) || len(got.Stages) < 2 {
		t.Errorf("job = %+v", got)
	}
	stored := g.saved(got.ID)
	in, out := reflect.ValueOf(sent), reflect.ValueOf(stored)
	for i := range in.NumField() {
		name := in.Type().Field(i).Name
		if in.Field(i).IsZero() {
			t.Errorf("the test does not set Job.%s; is it the client's or the server's?", name)
		}
		kept := reflect.DeepEqual(in.Field(i).Interface(), out.Field(i).Interface())
		if server := slices.Contains(serverFields, name); server == kept {
			t.Errorf("Job.%s: from the server = %v, but the client's value was kept = %v", name, server, kept)
		}
	}
}

func TestEnqueueAndPatchRefuseBadInput(t *testing.T) {
	g := newRunnerRig(t)
	local := func(path string) SourceSpec { return SourceSpec{Kind: SourceLocalCheckpoint, LocalPath: path} }
	hf := func(path string) SourceSpec { return SourceSpec{Kind: SourceHFRepo, Repo: "org/x", LocalPath: path} }
	outside := []string{".", "..", "../data", "/etc", "org--m/..", "org--m/../..", "./"}

	refused := func(what, want string, change func(*Job)) {
		t.Helper()
		job := g.gpuJob()
		change(&job)
		if _, err := g.Enqueue(job); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one with %q", what, err, want)
		}
	}
	for _, path := range outside {
		refused("source "+path, "is not inside", func(j *Job) { j.Source = local(path) })
		refused("HF source "+path, "is not inside", func(j *Job) { j.Source = hf(path) })
		refused("draft "+path, "is not inside", func(j *Job) { s := local(path); j.DraftSource = &s })
		refused("reuse "+path, "is not inside", func(j *Job) { j.ReuseRADPath = path })
	}
	refused("unknown calibration", `calibration "nope" does not exist`, func(j *Job) { j.CalibrationID = "nope" })
	refused("unknown corpus", `corpus "nope" does not exist`, func(j *Job) { j.CorpusID = "nope" })
	refused("unknown score text", `corpus "nope" does not exist`, func(j *Job) { j.KLDCorpusID = "nope" })
	refused("layers out of range", "out of bounds (0..2)", func(j *Job) { j.RunCalibration, j.CalibLayersOverride = true, "0:99" })
	refused("layers of a model that is not here", "chunk size", func(j *Job) {
		j.Source, j.RunCalibration, j.CalibLayersOverride = hf(""), true, "chunk=x"
	})
	if jobs := g.store.Jobs(); len(jobs) != 0 {
		t.Fatalf("%d jobs were saved", len(jobs))
	}

	// A built-in corpus is not in the store, and a model that is not here yet
	// can have any number of layers.
	ok := g.gpuJob()
	ok.CorpusID, ok.Source, ok.RunCalibration, ok.CalibLayersOverride = StarterCorpusID, hf(""), true, "0:99"
	job := g.enqueue(ok)
	if err := g.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range outside {
		src := local(path)
		if _, err := g.UpdateJobForResume(job.ID, JobPatch{DraftSource: &src}); err == nil || !strings.Contains(err.Error(), "is not inside") {
			t.Errorf("patch with draft %s: err = %v", path, err)
		}
	}
	bad := "5:2"
	if _, err := g.UpdateJobForResume(job.ID, JobPatch{CalibLayersOverride: &bad}); err == nil {
		t.Error("a bad layer range was accepted in a patch")
	}
	if got := g.saved(job.ID); got.DraftSource != nil || got.CalibLayersOverride != "0:99" {
		t.Errorf("a refused patch changed the job: %+v", got)
	}
}

func TestStoredPathsOutsideTheModelsFolderAreRefusedToo(t *testing.T) {
	g := newRunnerRig(t)
	secret := filepath.Join(g.modelsDir, "secret")
	writeFile(t, filepath.Join(secret, "config.json"), `{}`)
	keep := filepath.Join(g.modelsDir, "rad", "org--m", "config.json")
	for name, change := range map[string]func(*Job){
		"source": func(j *Job) { j.Source.LocalPath = "../secret" },
		"reuse":  func(j *Job) { j.ReuseRADPath = "../secret/x.rad" },
		// Its staging folder would be the rad folder.
		"..": func(j *Job) { j.ID, j.ReuseRADPath = "..", "../secret/x.rad" },
	} {
		job := g.job()
		job.ID, job.Status, job.Stages = name, JobStatusQueued, buildInitialStages(job)
		change(&job)
		if err := g.store.AddJob(job); err != nil {
			t.Fatal(err)
		}
	}
	g.Start()
	for _, id := range []string{"source", "reuse", ".."} {
		if got := g.waitFor(id, JobStatusFailed); !strings.Contains(got.Error, "is not inside") {
			t.Errorf("job %s: %s", id, got.Error)
		}
		if err := g.Delete(id); err != nil {
			t.Errorf("Delete %s: %v", id, err)
		}
	}
	if !exists(keep) {
		t.Fatal("the rad folder was deleted")
	}
	if specs, _ := g.specs(); len(specs) != 0 {
		t.Errorf("%d containers started", len(specs))
	}
}

func TestCancel(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(keepRunning)
	g.Start()
	job := g.gpuJob()
	job.KeepGPUsOnFailure = true
	active := g.enqueue(job)
	queued := g.enqueue(g.job())
	g.waitContainer(active.ID)

	if err := g.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	if got := g.saved(queued.ID); got.Status != JobStatusCanceled || got.Error != "Canceled by user" || got.FinishedAt.IsZero() {
		t.Errorf("canceled queued job = %+v", got)
	}
	if err := g.CancelWithReason(active.ID, "Radiance was turned off"); err != nil {
		t.Fatal(err)
	}
	got := g.waitFor(active.ID, JobStatusCanceled)
	if got.Error != "Radiance was turned off" || stage(t, got, StageConvert).Message != "Radiance was turned off" {
		t.Errorf("canceled active job = %+v", got)
	}
	g.waitIdle()
	// A cancel is no failure, so the GPUs are not kept for a retry.
	if g.eng.Containers() != 0 || !slices.Equal(g.coord.restored, []string{"main-tp4"}) {
		t.Errorf("%d containers left, restored = %v", g.eng.Containers(), g.coord.restored)
	}
	if err := g.Cancel(active.ID); err == nil || !strings.Contains(err.Error(), "not active or queued") {
		t.Errorf("second cancel: %v", err)
	}
	if err := g.Cancel("nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel of an unknown job: %v", err)
	}
}

// CancelAll leaves nothing that the worker could go on with.
func TestCancelAll(t *testing.T) {
	g := newRunnerRig(t)
	g.setOnStart(keepRunning)
	g.Start()
	jobs := []Job{g.enqueue(g.job()), g.enqueue(g.job()), g.enqueue(g.job())}
	g.waitContainer(jobs[0].ID)

	if err := g.CancelAll("Radiance is off"); err != nil {
		t.Fatal(err)
	}
	for _, job := range jobs {
		if got := g.waitFor(job.ID, JobStatusCanceled); got.Error != "Radiance is off" {
			t.Errorf("job %s says %q", job.ID, got.Error)
		}
	}
	g.waitIdle()
	if specs, _ := g.specs(); len(specs) != 1 || g.eng.Containers() != 0 {
		t.Errorf("%d containers started, %d left; want only that of the first job, and none left", len(specs), g.eng.Containers())
	}
	if err := g.CancelAll("again"); err != nil {
		t.Errorf("without a job to cancel: %v", err)
	}
	if got := g.saved(jobs[0].ID); got.Error != "Radiance is off" {
		t.Errorf("the ended job now says %q", got.Error)
	}
}

func TestJobThatCannotBeSavedFailsVisibly(t *testing.T) {
	g := newRunnerRig(t)
	job := g.enqueue(g.job())
	repair := g.breakSaves()
	g.Start()
	if got := g.waitFor(job.ID, JobStatusFailed); !strings.Contains(got.Error, "could not be saved") {
		t.Errorf("error = %q", got.Error)
	}
	g.waitIdle()
	repair()
	if specs, _ := g.specs(); len(specs) != 0 {
		t.Errorf("%d containers started", len(specs))
	}
	if err := g.Delete(job.ID); err != nil {
		t.Errorf("Delete: %v", err)
	}
}

func TestReadOnlyStoreDoesNotRunJobs(t *testing.T) {
	g := newRunnerRig(t)
	job := g.job()
	job.ID, job.Status = "conv-new", JobStatusQueued
	raw, err := json.Marshal(storeFile{SchemaVersion: SchemaVersion + 1, Jobs: []Job{job},
		Calibrations: []CalibrationRecord{{ID: "cal-1", DirPath: CalibDir(g.dataDir, "cal-1")}},
		Corpora:      []CorpusEntry{{ID: "corpus-1", Path: filepath.Join(CorporaDir(g.dataDir), "corpus-1.jsonl")}},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, StorePath(g.dataDir), string(raw))
	calib := filepath.Join(CalibDir(g.dataDir, "cal-1"), "blk.0.gram")
	corpus := filepath.Join(CorporaDir(g.dataDir), "corpus-1.jsonl")
	writeFile(t, calib, "x")
	writeFile(t, corpus, "x")
	g.store = LoadStore(g.dataDir)
	g.newRunner(g.eng, nil)

	g.Start()
	if got := g.waitFor(job.ID, JobStatusFailed); !strings.Contains(got.Error, "could not be saved") {
		t.Errorf("error = %q", got.Error)
	}
	g.waitIdle()
	if specs, _ := g.specs(); len(specs) != 0 {
		t.Errorf("%d containers started", len(specs))
	}

	// What the store cannot forget keeps its files.
	for what, err := range map[string]error{
		"job": g.Delete(job.ID), "calibration": g.DeleteCalibration("cal-1"), "corpus": g.DeleteCorpus("corpus-1"),
	} {
		if !errors.Is(err, jsonstore.ErrReadOnly) {
			t.Errorf("delete of a %s: %v", what, err)
		}
	}
	if !exists(calib) || !exists(corpus) || !exists(JobLogPath(g.dataDir, job.ID)) {
		t.Error("files were deleted")
	}
	if now, err := os.ReadFile(StorePath(g.dataDir)); err != nil || string(now) != string(raw) {
		t.Errorf("the store file changed: %s, %v", now, err)
	}
}

func TestRestoreIsOnRecordUntilItWorks(t *testing.T) {
	g := newRunnerRig(t)
	paused := []string{"main", "other"}
	job := g.job()
	job.ID, job.Status, job.SuspendedRadianceIDs = "conv-1", JobStatusFailed, paused
	if err := g.store.AddJob(job); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	g.coord.setReleaseErr(errors.New("no GPU"))
	for what, err := range map[string]error{
		"RecoverOnStartup": g.RecoverOnStartup(ctx),
		"RestoreJobGPUs":   g.RestoreJobGPUs(ctx, job.ID),
		"RestoreInstance":  g.RestoreInstance(ctx, "main"),
		"Delete":           g.Delete(job.ID),
	} {
		if err == nil || !strings.Contains(err.Error(), "no GPU") {
			t.Errorf("%s hides the error: %v", what, err)
		}
	}
	if got := g.saved(job.ID).SuspendedRadianceIDs; !slices.Equal(got, paused) {
		t.Fatalf("on record = %v, want %v", got, paused)
	}

	g.coord.setReleaseErr(nil)
	if err := g.RestoreInstance(ctx, "main"); err != nil {
		t.Fatal(err)
	}
	if got := g.saved(job.ID).SuspendedRadianceIDs; !slices.Equal(got, []string{"other"}) {
		t.Errorf("on record = %v, want [other]", got)
	}
	if err := g.RestoreJobGPUs(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if got := g.saved(job.ID).SuspendedRadianceIDs; len(got) != 0 || !slices.Equal(g.coord.restored, paused) {
		t.Errorf("on record = %v, restored = %v", got, g.coord.restored)
	}
	if err := g.RestoreJobGPUs(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("restore of an unknown job: %v", err)
	}
}

func TestDeleteJob(t *testing.T) {
	g := newRunnerRig(t)
	job := g.enqueue(g.job())
	if err := g.Delete(job.ID); err == nil || !strings.Contains(err.Error(), "cancel it first") {
		t.Errorf("delete of a queued job: %v", err)
	}
	g.setOnStart(keepRunning)
	g.Start()
	g.waitContainer(job.ID)
	if err := g.Delete(job.ID); err == nil || !strings.Contains(err.Error(), "cancel it first") {
		t.Errorf("delete of a running job: %v", err)
	}
	if err := g.Cancel(job.ID); err != nil {
		t.Fatal(err)
	}
	g.waitFor(job.ID, JobStatusCanceled)
	g.waitIdle()

	staged := filepath.Join(StagingDir(g.modelsDir, job.ID), "left.rad")
	writeFile(t, staged, "x")
	if !exists(JobLogPath(g.dataDir, job.ID)) {
		t.Fatal("the job has no log file")
	}
	if err := g.Delete(job.ID); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Dir(staged)) || exists(JobLogPath(g.dataDir, job.ID)) {
		t.Error("the files of the job are still there")
	}
	if err := g.Delete(job.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete: %v", err)
	}
	if !exists(filepath.Join(g.modelsDir, "rad", "org--m", "config.json")) {
		t.Error("the checkpoint was deleted")
	}
}

func TestDeleteCalibrationAndCorpusInUse(t *testing.T) {
	g := newRunnerRig(t)
	corpus, err := SaveCustomCorpus(g.dataDir, g.store, "corpus-1", "c", CorpusCustom, []byte(`{"prompt":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	rec := CalibrationRecord{ID: "cal-1", Complete: true, DirPath: CalibDir(g.dataDir, "cal-1"), KLDRefDir: KLDDir(g.dataDir, "cal-1-ref")}
	writeFile(t, filepath.Join(rec.DirPath, "blk.0.gram"), "x")
	writeFile(t, filepath.Join(rec.KLDRefDir, "ref"), "x")
	if err := g.store.UpsertCalibration(rec); err != nil {
		t.Fatal(err)
	}
	job := g.job()
	job.CalibrationID, job.CorpusID = rec.ID, corpus.ID
	queued := g.enqueue(job)

	if err := g.DeleteCalibration(rec.ID); err == nil || !strings.Contains(err.Error(), "in use by queued job "+queued.ID) {
		t.Errorf("delete of a calibration in use: %v", err)
	}
	if err := g.DeleteCorpus(corpus.ID); err == nil || !strings.Contains(err.Error(), "in use by queued job "+queued.ID) {
		t.Errorf("delete of a corpus in use: %v", err)
	}
	if !exists(rec.DirPath) || !exists(rec.KLDRefDir) || !exists(corpus.Path) {
		t.Fatal("files in use were deleted")
	}
	for _, id := range []string{GeneralCorpusID, ScoreCorpusID, StarterCorpusID} {
		if err := g.DeleteCorpus(id); err == nil {
			t.Errorf("the built-in corpus %s was deleted", id)
		}
	}
	job.CorpusID, job.KLDCorpusID = "", corpus.ID
	scores := g.enqueue(job)
	if err := g.Cancel(queued.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.DeleteCorpus(corpus.ID); err == nil || !strings.Contains(err.Error(), "in use by queued job "+scores.ID) {
		t.Errorf("delete of a score text in use: %v", err)
	}

	if err := g.Cancel(scores.ID); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(g.DeleteCalibration(rec.ID), g.DeleteCorpus(corpus.ID)); err != nil {
		t.Fatal(err)
	}
	if exists(rec.DirPath) || exists(rec.KLDRefDir) || exists(corpus.Path) {
		t.Error("the files are still there")
	}
	if err := g.DeleteCalibration(rec.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete of a calibration: %v", err)
	}
	if err := g.DeleteCorpus(corpus.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete of a corpus: %v", err)
	}
}
