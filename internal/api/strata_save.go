package api

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/evaluate"
	"github.com/tmac1973/llama-toolchest/internal/strata"
)

// A save of a Strata instance. Strata looks at the model files, and then
// makes files from them, in the image that will run the instance. The new
// files are in new folders, so nothing stops for this work, which can take
// minutes. The instance gets them only at the end.

// saveStrata is managedEngine.save for Strata.
func (s *Server) saveStrata(job *managedSave[strata.Instance], asked, old strata.Instance) (saved managedSaved[strata.Instance], err error) {
	fail := func(err error) (managedSaved[strata.Instance], error) { return managedSaved[strata.Instance]{}, err }
	e, ctx := s.strataEngine, context.Background()
	work, err := s.beginStrataWork(cmp.Or(strings.TrimSpace(asked.ID), old.ID), old.ID)
	if err != nil {
		return fail(err)
	}
	defer work.end()
	// The save before this one can have ended after old was read.
	if old, err = e.storedAgain(old); err != nil {
		return fail(err)
	}
	work.leaves = old.Model.Prepared
	if job.ImageOnly {
		asked = e.withImage(old, asked.Image)
	}
	asked.Model.Prepared = old.Model.Prepared
	cfg := s.cfgCopy()
	asked.Model.Files = strata.CompleteFiles(cfg.ModelsPath(), asked.Model.Files)
	work.uses(asked.Model.Files)
	inst, err := e.complete(asked, old)
	if err != nil {
		return fail(err)
	}
	made := false
	if s.strataNeedsFiles(old, inst) {
		if made, err = s.makeStrataFiles(ctx, job, work, old, &inst); err != nil {
			return fail(err)
		}
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	saved, err = func() (managedSaved[strata.Instance], error) {
		// The work can take minutes, so look again at all that can have
		// changed since: the lock, the names and the ports of others.
		if old, err = e.storedAgain(old); err != nil {
			return fail(err)
		}
		asked.Model, asked.Image = inst.Model, inst.Image
		if inst, err = e.complete(asked, old); err != nil {
			return fail(err)
		}
		job.setPhase(managedSaveApply)
		if made {
			return s.applyStrataFiles(ctx, inst, old)
		}
		return e.apply(ctx, inst, old)
	}()
	if !made {
		return saved, err
	}
	if err != nil {
		return saved, errors.Join(err, strata.Discard(cfg.DataDir, cfg.ModelsPath(), work.id))
	}
	// Only the run config says for certain what Strata turned on.
	if !saved.Stay {
		var notes []string
		if on, known := s.strataDraft(saved.Inst); known && !on && !saved.Inst.Model.NoDraft {
			notes = append(notes, strataNoDraft(saved.Inst.Model))
		}
		if on, err := strata.ImageState(strata.Folders.Dir(cfg.DataDir, saved.Inst.ID)); err == nil && !on && saved.Inst.Model.ReadsImages() {
			notes = append(notes, "Strata cannot use the image file of this model, so the model does not read images.")
		}
		if len(notes) > 0 {
			saved.Message += " " + strings.Join(notes, " ")
			saved.Stay = true
		}
	}
	return saved, nil
}

// strataNoDraft says why a model runs without a draft model when the user
// wants one.
func strataNoDraft(m strata.Model) string {
	if m.HasDraftFile() {
		return "Strata leaves the draft model off on this GPU, probably because the GPU has too little VRAM for it. So it writes more slowly."
	}
	return "Strata found no draft model for this file, so it writes more slowly."
}

// strataDraft reports whether the draft model is on in the run config of an
// instance. known is false when there is no config.
func (s *Server) strataDraft(inst strata.Instance) (on, known bool) {
	on, err := strata.DraftState(strata.Folders.Dir(s.cfgCopy().DataDir, inst.ID))
	return on, err == nil
}

// strataNeedsFiles reports whether a change from old to now has to make the
// instance's files. A save that changes nothing makes missing files again,
// and so does one after which the instance has to start.
func (s *Server) strataNeedsFiles(old, now strata.Instance) bool {
	if old.ID == "" || strata.NeedsPrepare(old, now) {
		return true
	}
	storeOnly := old.Model.Name != now.Model.Name || old.AutoStart != now.AutoStart || old.IdleStopMin != now.IdleStopMin
	if storeOnly && !s.strataEngine.kind.NeedsRestart(old, now) {
		return false
	}
	cfg := s.cfgCopy()
	return strata.CheckFiles(old, cfg.DataDir, cfg.ModelsPath()) != nil
}

// makeStrataFiles gets the image, lets Strata look at the model files, and
// makes the instance's new folder and its prepared files. inst then has what
// Strata said about the model. made is false when that shows that the files
// of old are right.
func (s *Server) makeStrataFiles(ctx context.Context, job *managedSave[strata.Instance], work *strataWork, old strata.Instance, inst *strata.Instance) (made bool, err error) {
	e := s.strataEngine
	p, err := e.placement(ctx)
	if err != nil {
		return false, err
	}
	if err := s.checkStrataAccess(*inst, p); err != nil {
		return false, err
	}
	gpus, err := e.gpus(e.kind.View(*inst))
	if err != nil {
		return false, err
	}
	job.setPhase(managedSaveImage)
	if err := containerapi.EnsureImage(ctx, s.engine, inst.Image, job.setLine); err != nil {
		return false, err
	}

	job.setPhase(managedSaveCheck)
	found, err := s.strataLibrary.scanner.Scan(ctx, s.engine, p, inst.Image, []strata.Group{inst.Model.Files})
	// The image can be the first one on this machine.
	s.scanStrataLibrary()
	if err != nil {
		return false, err
	}
	model, build, err := strata.ChooseBuild(found[0], inst.Model)
	if err != nil {
		return false, err
	}
	work.uses(model.Files)
	if inst.Model = model; !s.strataNeedsFiles(old, *inst) {
		return false, nil
	}

	job.setPhase(managedSavePrepare)
	key, err := strata.PreparedKey(p.ModelsDir, inst.Model)
	if err != nil {
		return false, err
	}
	unlock := s.strataFiles.lockKey(key, func() { job.setLine("Another instance prepares the same model. This one waits for it.") })
	defer unlock()
	inst.Model.Prepared, err = strata.Prepare(ctx, s.engine, *inst, p, strata.PrepareOptions{
		GPUs: gpus, OnLine: job.setLine, Claim: work.claim,
		RAMLocked: slices.ContainsFunc(e.views(), func(v managedView) bool { return e.active(v.ID) }),
		NeedSpace: func() error {
			job.update(func() { job.Note = s.strataNewFilesNote(build.NeedBytes(), old.Model.Prepared) })
			return s.checkSpace(build.NeedBytes(), "preparation of the model")
		},
	})
	return err == nil, err
}

// strataNewFilesNote says that Strata makes a new prepared folder, which can
// be large. before is the folder that the instance has.
func (s *Server) strataNewFilesNote(size int64, before string) string {
	note := "Strata makes new prepared files now."
	if size > 0 {
		note = "Strata makes new prepared files now, about " + evaluate.FormatBytes(size) + "."
	}
	cfg := s.cfgCopy()
	if strata.PreparedBytes(cfg.ModelsPath(), before) > 0 {
		note += " The old ones go at the end, when no instance uses them."
	}
	return note
}

// applyStrataFiles puts the new folder of an instance in place and stores the
// instance. One that runs starts again with it. When something fails, the
// instance is as before. The caller has the engine's mu.
func (s *Server) applyStrataFiles(ctx context.Context, inst, old strata.Instance) (managedSaved[strata.Instance], error) {
	e, dataDir := s.strataEngine, s.cfgCopy().DataDir
	restart := old.ID != "" && e.active(old.ID)
	if restart {
		if err := e.stop(old.ID); err != nil {
			return managedSaved[strata.Instance]{}, err
		}
	}
	saved, err := s.storeStrata(dataDir, inst, old)
	if err != nil {
		if restart {
			e.startOld(ctx, old.ID)
		}
		return managedSaved[strata.Instance]{}, err
	}
	if old.ID != "" && old.ID != saved.ID {
		if err := strata.Folders.RemoveDir(dataDir, old.ID); err != nil {
			slog.Warn("remove the folder of a Strata instance's old name", "instance", old.ID, "error", err)
		}
		e.renamed(old.ID, saved.ID)
	}
	e.s.endpointProber.ForgetEndpoint(e.key(saved.ID))
	if restart {
		return e.savedAndRestarted(ctx, saved), nil
	}
	return managedSaved[strata.Instance]{Inst: saved, Message: "Saved."}, nil
}

// storeStrata changes the folder and the store together.
func (s *Server) storeStrata(dataDir string, inst, old strata.Instance) (saved strata.Instance, err error) {
	if err := strata.Commit(dataDir, inst.ID); err != nil {
		return saved, err
	}
	switch old.ID {
	case "":
		saved, err = s.strata.Add(inst)
	case inst.ID:
		saved, err = s.strata.Update(inst)
	default:
		saved, err = s.strata.Rename(old.ID, inst)
	}
	if err != nil {
		return saved, errors.Join(err, strata.Undo(dataDir, inst.ID))
	}
	if err := strata.DropOld(dataDir, inst.ID); err != nil {
		slog.Warn("remove the old folder of a Strata instance", "instance", inst.ID, "error", err)
	}
	return saved, nil
}

// --- the prepared files ---

// strataFiles is who uses which folder of prepared files. Instances with the
// same model share one, and a save uses one for minutes before an instance
// names it.
type strataFiles struct {
	// mu covers the rest, and each delete of such a folder.
	mu sync.Mutex
	// claims counts the saves that use a folder, by its name.
	claims map[string]int
	// loose are the folders that a save uses and no instance names: new
	// ones, and those that their last instance left. The last save that uses
	// one deletes it, unless an instance names it then.
	loose map[string]bool
	// saving are the instances with a save in progress, by ID, and models are
	// the model files that each save uses.
	saving map[string]bool
	models map[*strataWork][]strata.File
	// making are the keys of the files that a save makes now. The channel is
	// closed at the end.
	making map[string]chan struct{}
}

// lockKey waits until no other save makes the files with the key, so that two
// instances of a new model make them once. waits runs when it has to wait.
func (f *strataFiles) lockKey(key string, waits func()) (unlock func()) {
	for {
		f.mu.Lock()
		busy, ok := f.making[key]
		if !ok {
			if f.making == nil {
				f.making = map[string]chan struct{}{}
			}
			done := make(chan struct{})
			f.making[key] = done
			f.mu.Unlock()
			return func() {
				f.mu.Lock()
				defer f.mu.Unlock()
				delete(f.making, key)
				close(done)
			}
		}
		f.mu.Unlock()
		waits()
		<-busy
	}
}

// strataWork is what one save uses until its end.
type strataWork struct {
	s *Server
	// id is the instance's name after the save, and oldID the one before.
	id, oldID string
	// leaves is the prepared folder that the instance had.
	leaves string
	claims []string
}

// beginStrataWork starts a save. An instance has one save at a time, because
// its new folder has the instance's name.
func (s *Server) beginStrataWork(id, oldID string) (*strataWork, error) {
	f := &s.strataFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range []string{id, oldID} {
		if f.saving[id] {
			return nil, conflictf("Another change of the Strata instance %s is still in progress. Wait until it ends.", id)
		}
	}
	if f.saving == nil {
		f.saving, f.claims, f.loose = map[string]bool{}, map[string]int{}, map[string]bool{}
		f.models = map[*strataWork][]strata.File{}
	}
	w := &strataWork{s: s, id: id, oldID: oldID}
	for _, id := range w.ids() {
		f.saving[id] = true
	}
	return w, nil
}

// ids are the names that no other save may use. A name that is missing is
// refused later.
func (w *strataWork) ids() []string {
	return slices.DeleteFunc([]string{w.id, w.oldID}, func(id string) bool { return id == "" })
}

// uses keeps model files until the end of the save.
func (w *strataWork) uses(files []strata.File) {
	f := &w.s.strataFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	f.models[w] = files
}

// claim keeps a prepared folder until the end of the save.
func (w *strataWork) claim(name string) {
	f := &w.s.strataFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	w.claims = append(w.claims, name)
	f.claims[name]++
	cfg := w.s.cfgCopy()
	dir, err := strata.PreparedDir(cfg.ModelsPath(), name)
	if err == nil {
		_, err = os.Lstat(dir)
	}
	if err != nil {
		f.loose[name] = true // the save makes it now
	}
}

// end gives back what the save used, and deletes the prepared folders that
// nothing uses any more.
func (w *strataWork) end() {
	f := &w.s.strataFiles
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range w.ids() {
		delete(f.saving, id)
	}
	delete(f.models, w)
	names := []string{w.leaves}
	for _, name := range w.claims {
		if f.claims[name]--; f.claims[name] == 0 {
			delete(f.claims, name)
		}
		if f.loose[name] {
			names = append(names, name)
		}
	}
	for _, name := range names {
		w.s.dropPreparedLocked(name)
	}
}

// dropPrepared deletes a prepared folder that its last instance left, and
// returns how many bytes that frees.
func (s *Server) dropPrepared(name string) (freed int64) {
	s.strataFiles.mu.Lock()
	defer s.strataFiles.mu.Unlock()
	return s.dropPreparedLocked(name)
}

func (s *Server) dropPreparedLocked(name string) (freed int64) {
	f := &s.strataFiles
	named := slices.ContainsFunc(s.strata.Instances(), func(inst strata.Instance) bool { return inst.Model.Prepared == name })
	switch {
	case name == "":
		return 0
	case !named && f.claims[name] > 0:
		f.loose[name] = true
		return 0
	}
	delete(f.loose, name)
	if named {
		return 0
	}
	cfg := s.cfgCopy()
	freed, err := strata.RemovePrepared(cfg.ModelsPath(), name, nil)
	if err != nil {
		slog.Warn("remove the prepared files of a Strata model", "folder", name, "error", err)
	}
	if freed > 0 {
		slog.Info("removed the prepared files of a Strata model", "folder", name, "bytes", freed)
	}
	return freed
}
