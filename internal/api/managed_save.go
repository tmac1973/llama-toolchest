package api

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/managed"
)

// Saves of a managed engine's instances. The engine itself checks an
// instance, in the image that will run it, before anything is stored: so an
// instance in the store is one that the engine accepted.

// The phases of a managedSave, in order. A save ends with managedSaveDone
// or managedSaveFailed.
const (
	managedSaveImage = "image"
	managedSaveCheck = "check"
	// managedSavePrepare is only in the saves of an engine that makes files
	// from a model.
	managedSavePrepare = "prepare"
	managedSaveApply   = "apply"
	managedSaveDone    = "done"
	managedSaveFailed  = "failed"
)

// managedOutputLines is how many lines of its output a save keeps.
const managedOutputLines = 2000

const (
	// managedTagsWait is how long a dialog waits for the list of the
	// published versions, and managedUpdateWait how long an update does.
	managedTagsWait   = 3 * time.Second
	managedUpdateWait = 15 * time.Second
)

// managedSave is a save in progress. mu guards it while the save runs.
type managedSave[I any] struct {
	mu sync.Mutex
	// Phase is what the save does now.
	Phase string
	// Line is the last line of the image pull or of the engine's own work,
	// and Output has all of them.
	Line   string
	Output []string
	// Err is why the save failed. The stored instance is then as before.
	Err error
	// Saved is set at the end of a save that did not fail.
	Saved managedSaved[I]
	done  time.Time
	// Asked is the instance as the dialog sent it, and OriginalID the name
	// of the stored one, "" for a new instance. A failed save shows the
	// dialog again with them.
	Asked      I
	OriginalID string
	// ImageOnly is set for an update and a roll back: of Asked, only the
	// image counts. The rest is as the store has it when the pull is done.
	ImageOnly bool
	// Note is what the user should know during the engine's own work, "" for
	// nothing.
	Note string
}

// managedSaved is the result of a save.
type managedSaved[I any] struct {
	Inst I
	// Message says how the change was applied. Stay keeps the dialog open
	// with it: the user must read that the instance did not start again, for
	// example.
	Message string
	Stay    bool
}

// ended is when the save ended, the zero time while it runs.
func (j *managedSave[I]) ended() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

func (j *managedSave[I]) update(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
}

func (j *managedSave[I]) setPhase(phase string) {
	j.update(func() { j.Phase = phase })
}

func (j *managedSave[I]) setLine(line string) {
	j.update(func() {
		j.Line = line
		j.Output = append(j.Output, line)
		j.Output = j.Output[max(0, len(j.Output)-managedOutputLines):]
	})
}

// --- the save ---

// runSave adds the instance that the job asks for, or changes the stored
// instance old to it, and runs to the end of the save. old is the zero
// value for a new instance.
func (e *managedEngine[I]) runSave(job *managedSave[I], old I) {
	save := e.save
	if e.kind.Save != nil {
		save = e.kind.Save
	}
	saved, err := save(job, job.Asked, old)
	job.update(func() {
		job.done = time.Now()
		if err != nil {
			job.Phase, job.Err = managedSaveFailed, err
			return
		}
		job.Phase, job.Saved = managedSaveDone, saved
	})
}

// save is runSave without the end of the job. It does not stop when the
// client goes away: an image pull would start again.
func (e *managedEngine[I]) save(job *managedSave[I], asked, old I) (managedSaved[I], error) {
	fail := func(err error) (managedSaved[I], error) { return managedSaved[I]{}, err }
	ctx := context.Background()
	inst, err := e.complete(asked, old)
	if err != nil {
		return fail(err)
	}
	p, err := e.placement(ctx)
	if err != nil {
		return fail(err)
	}
	job.setPhase(managedSaveImage)
	if err := containerapi.EnsureImage(ctx, e.s.engine, e.kind.View(inst).Image, job.setLine); err != nil {
		return fail(err)
	}

	job.setPhase(managedSaveCheck)
	e.mu.Lock()
	defer e.mu.Unlock()
	// The pull can take minutes, so look again at all that can have
	// changed since.
	if old, err = e.storedAgain(old); err != nil {
		return fail(err)
	}
	if job.ImageOnly {
		asked = e.withImage(old, e.kind.View(asked).Image)
		job.update(func() { job.Asked = asked })
	}
	if inst, err = e.complete(asked, old); err != nil {
		return fail(err)
	}
	if err := e.kind.Prepare(ctx, inst, p); err != nil {
		return fail(err)
	}
	job.setPhase(managedSaveApply)
	return e.apply(ctx, inst, old)
}

// storedAgain is the instance old as the store has it now. A new instance has
// none.
func (e *managedEngine[I]) storedAgain(old I) (I, error) {
	if id := e.kind.View(old).ID; id != "" {
		return e.kind.Store().Instance(id)
	}
	return old, nil
}

// withImage is inst with another image.
func (e *managedEngine[I]) withImage(inst I, image string) I {
	v := e.kind.View(inst)
	v.Image = image
	e.kind.Set(&inst, v)
	return inst
}

// complete returns the instance asked for with what the user does not set:
// from the stored instance old, the lock (only lock and unlock change it),
// the image, the API key and the port when asked has none, and the image
// before this one. It refuses what cannot be saved, apart from what only
// the engine knows (managedKind.Prepare).
func (e *managedEngine[I]) complete(asked, old I) (I, error) {
	fail := func(err error) (I, error) {
		var none I
		return none, err
	}
	a, o := e.kind.View(asked), e.kind.View(old)
	editing := o.ID != ""
	v := a
	v.ID = cmp.Or(strings.TrimSpace(a.ID), o.ID)
	v.Image = cmp.Or(strings.TrimSpace(a.Image), o.Image, e.kind.DefaultImage(asked))
	v.Locked, v.PrevImage = o.Locked, o.PrevImage
	if editing && v.Image != o.Image {
		v.PrevImage = o.Image
	}
	v.APIKey = cmp.Or(a.APIKey, o.APIKey)
	v.Port = o.Port
	inst := asked
	e.kind.Set(&inst, v)
	if err := e.givePort(&inst, portText(a.Port), o.ID); err != nil {
		return fail(err)
	}
	if err := e.kind.Validate(inst); err != nil {
		return fail(err)
	}
	if v.ID != o.ID {
		if _, err := e.kind.Store().Instance(v.ID); err == nil {
			return fail(conflictf("A %s instance named %q exists already.", e.kind.Name, v.ID))
		}
		dir := e.kind.Folders.Dir(e.s.cfgCopy().DataDir, v.ID)
		if _, err := os.Lstat(dir); err == nil && editing {
			return fail(conflictf("The folder %s exists already. Use another name, or delete the folder.", dir))
		}
	}
	for _, name := range v.Models {
		if what := e.s.modelNameOwner(name, e.key(o.ID)); what != "" {
			return fail(conflictf("The model name %q is already %s. Use another name.", name, what))
		}
	}
	if _, err := e.gpus(v); err != nil {
		return fail(err)
	}
	// An instance that holds its GPUs takes the new ones at once.
	if active := editing && e.active(o.ID); !slices.Equal(v.GPUs, o.GPUs) && (active || v.Locked) {
		if err := e.checkFree(v.GPUs, o.ID, active); err != nil {
			return fail(err)
		}
	}
	return inst, nil
}

// apply stores an instance that the engine accepted, and starts a running
// one again when it needs the change. The caller has mu.
func (e *managedEngine[I]) apply(ctx context.Context, inst, old I) (managedSaved[I], error) {
	oldID := e.kind.View(old).ID
	if oldID == "" {
		saved, err := e.kind.Store().Add(inst)
		return managedSaved[I]{Inst: saved, Message: "Saved."}, err
	}
	var saved I
	var err error
	restart := e.active(oldID) && e.kind.NeedsRestart(old, inst)
	if e.kind.View(inst).ID != oldID {
		saved, err = e.rename(ctx, inst, oldID, restart)
	} else {
		saved, err = e.kind.Store().Update(inst)
	}
	if err != nil {
		return managedSaved[I]{}, err
	}
	id := e.kind.View(saved).ID
	e.s.endpointProber.ForgetModels(e.key(id), nil, e.kind.ChangedModels(old, saved))
	if !restart {
		return managedSaved[I]{Inst: saved, Message: "Saved."}, nil
	}
	return e.savedAndRestarted(ctx, saved), nil
}

// savedAndRestarted starts the stored instance again with its change, for the
// end of a save. The caller has mu.
func (e *managedEngine[I]) savedAndRestarted(ctx context.Context, inst I) managedSaved[I] {
	id := e.kind.View(inst).ID
	err := e.stop(id) // some are stopped already, such as a renamed one
	if err == nil {
		err = e.startLocked(ctx, id)
	}
	if err != nil {
		slog.Warn("a "+e.kind.Name+" instance did not start again after a change", "instance", id, "error", err)
		return managedSaved[I]{Inst: inst, Message: "Saved, but the instance did not start again: " + err.Error(), Stay: true}
	}
	return managedSaved[I]{Inst: inst, Message: "Saved. The instance starts again with the change."}
}

// startOld starts the instance id again after a change that failed. The
// caller has mu.
func (e *managedEngine[I]) startOld(ctx context.Context, id string) {
	if err := e.startLocked(ctx, id); err != nil {
		slog.Warn("a "+e.kind.Name+" instance did not start again after a change that failed", "instance", id, "error", err)
	}
}

// rename gives the instance oldID the name and the settings of inst, and
// its folder the new name. active says that it runs: it is stopped for the
// change, and starts again under its old name when the change fails.
func (e *managedEngine[I]) rename(ctx context.Context, inst I, oldID string, active bool) (saved I, err error) {
	dataDir, newID := e.s.cfgCopy().DataDir, e.kind.View(inst).ID
	if active {
		if err := e.stop(oldID); err != nil {
			return saved, err
		}
	}
	err = e.kind.Folders.MoveDir(dataDir, oldID, newID)
	if err == nil {
		if saved, err = e.kind.Store().Rename(oldID, inst); err != nil {
			if undo := e.kind.Folders.MoveDir(dataDir, newID, oldID); undo != nil {
				slog.Warn("a "+e.kind.Name+" instance's folder keeps its new name after a failed rename", "instance", oldID, "error", undo)
			}
		}
	}
	if err != nil {
		if active {
			e.startOld(ctx, oldID)
		}
		return saved, err
	}
	e.renamed(oldID, newID)
	return saved, nil
}

// renamed gives what toolchest keeps outside the store of the instance oldID
// to its new name.
func (e *managedEngine[I]) renamed(oldID, newID string) {
	stopped := e.s.wholeUse.stoppedByUser(e.key(oldID))
	e.forget(oldID)
	e.s.wholeUse.setUserStopped(e.key(newID), stopped)
}

// forget drops what toolchest keeps outside the store of an instance that is
// deleted or has another name now.
func (e *managedEngine[I]) forget(id string) {
	e.procs.Forget(id)
	e.s.endpointProber.ForgetEndpoint(e.key(id))
	e.s.wholeUse.setUserStopped(e.key(id), false)
}

// --- updates of the image ---

// versions lists the published versions of releases, the newest first. It
// waits at most wait for a new list, when the one it has is old.
func (e *managedEngine[I]) versions(releases managed.Releases, wait time.Duration) ([]string, error) {
	tags, err := e.tags.get(context.Background(), wait, func(ctx context.Context) ([]string, error) {
		read := e.test.tags
		if read == nil {
			read = containerapi.GHCRTags
		}
		return read(ctx, strings.TrimPrefix(releases.Repo, "ghcr.io/"))
	})
	return releases.Versions(tags), err
}

// hasReleases refuses an instance whose image is not a release: toolchest
// does not know what is newer than that.
func (e *managedEngine[I]) hasReleases(inst I) error {
	if v := e.kind.View(inst); e.kind.Releases(inst).ImageVersion(v.Image) == "" {
		return conflictf("%s uses the image %s, which toolchest cannot update. Edit the instance to choose another image.", e.name(v.ID), v.Image)
	}
	return nil
}

// newerImage is the newest image for the instance, or why there is none to
// update to. code is the HTTP status of the refusal.
func (e *managedEngine[I]) newerImage(inst I) (image string, code int, err error) {
	v, releases := e.kind.View(inst), e.kind.Releases(inst)
	if err := e.hasReleases(inst); err != nil {
		return "", http.StatusConflict, err
	}
	versions, err := e.versions(releases, managedUpdateWait)
	if err != nil {
		return "", http.StatusBadGateway, fmt.Errorf("the published versions of %s could not be read: %w", e.kind.Name, err)
	}
	version := releases.NewerVersion(v.Image, versions)
	if version == "" {
		return "", http.StatusConflict, conflictf("%s has the newest image already.", e.name(v.ID))
	}
	return releases.Image(version), 0, nil
}

// changeImage moves an instance to the newest version of its image, or with
// rollback to the image it had before.
func (e *managedEngine[I]) changeImage(w http.ResponseWriter, r *http.Request, old I, rollback bool) {
	v := e.kind.View(old)
	image := v.PrevImage
	if rollback && image == "" {
		writeInstanceError(w, r, conflictf("%s has no image to go back to.", e.name(v.ID)))
		return
	}
	if !rollback {
		newer, code, err := e.newerImage(old)
		if err != nil {
			answerError(w, r, code, err)
			return
		}
		image = newer
	}
	e.moveTo(w, r, old, image)
}

// moveTo gives an instance another image. It is a save that changes nothing
// else: the image is pulled and checked before anything stops. The page
// follows the save in the dialog, which shows a refusal with the settings to
// change. Without htmx it runs to the end, as an edit does.
func (e *managedEngine[I]) moveTo(w http.ResponseWriter, r *http.Request, old I, image string) {
	asked := e.withImage(old, image)
	if _, err := e.complete(asked, old); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	job := &managedSave[I]{Phase: managedSaveImage, Asked: asked, OriginalID: e.kind.View(old).ID, ImageOnly: true}
	if e.forPage(r) {
		e.followSave(w, job, old)
		return
	}
	e.answerSave(w, r, job, old)
}

// --- requests ---

// apiReady refuses a request while the engine is off.
func (e *managedEngine[I]) apiReady(w http.ResponseWriter, r *http.Request) bool {
	if e == nil { // only in a Server that NewServer did not make
		http.Error(w, "this engine is not set up", http.StatusInternalServerError)
		return false
	}
	if !e.enabled() {
		writeInstanceError(w, r, conflictf("%s.", e.kind.off()))
		return false
	}
	return true
}

// forPage reports whether a request comes from the engine's page, which gets
// HTML. An engine without one answers with JSON only.
func (e *managedEngine[I]) forPage(r *http.Request) bool {
	return isHTMX(r) && e.kind.Section != nil
}

// requested is the instance {id} of a request. When there is none, or the
// engine is off, it writes the answer and ok is false.
func (e *managedEngine[I]) requested(w http.ResponseWriter, r *http.Request) (inst I, ok bool) {
	if !e.apiReady(w, r) {
		return inst, false
	}
	inst, err := e.kind.Store().Instance(chi.URLParam(r, "id"))
	if err != nil {
		writeInstanceError(w, r, err)
		return inst, false
	}
	return inst, true
}

// handleAdd adds an instance from a JSON body, after an image pull when it
// is needed and the engine's own check. A new instance gets a random API
// key unless the body has one. The dialog's form goes through SaveForm
// instead, in the background.
func (e *managedEngine[I]) handleAdd(w http.ResponseWriter, r *http.Request) {
	if e.apiReady(w, r) {
		var none I
		e.handleSave(w, r, none)
	}
}

// handleEdit replaces an instance from a JSON body, in the same way as an
// add. Without an image, a key or a port it keeps the stored one, and
// another ID renames it. A running instance starts again when the change
// needs it.
func (e *managedEngine[I]) handleEdit(w http.ResponseWriter, r *http.Request) {
	if old, ok := e.requested(w, r); ok {
		e.handleSave(w, r, old)
	}
}

func (e *managedEngine[I]) handleSave(w http.ResponseWriter, r *http.Request, old I) {
	if e.forPage(r) {
		e.kind.SaveForm(w, r, old)
		return
	}
	var inst I
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&inst); err != nil {
		writeInstanceError(w, r, fmt.Errorf("read the instance: %w", err))
		return
	}
	e.answerSave(w, r, &managedSave[I]{Asked: inst}, old)
}

// followSave runs a save in the background, and answers the page with its
// progress.
func (e *managedEngine[I]) followSave(w http.ResponseWriter, job *managedSave[I], old I) {
	token := e.saves.add(job)
	go e.runSave(job, old)
	e.renderSave(w, token, job)
}

// answerSave runs a save to its end, and answers with the instance as JSON.
func (e *managedEngine[I]) answerSave(w http.ResponseWriter, r *http.Request, job *managedSave[I], old I) {
	e.runSave(job, old)
	if job.Err != nil {
		writeInstanceError(w, r, job.Err)
		return
	}
	code := http.StatusOK
	if e.kind.View(old).ID == "" {
		code = http.StatusCreated
	}
	respondJSONStatus(w, code, e.json(job.Saved.Inst, job.Saved.Message))
}

// handleSaveStatus answers a save's progress. A failed one shows the dialog
// again, with what was typed and the reason.
func (e *managedEngine[I]) handleSaveStatus(w http.ResponseWriter, r *http.Request) {
	token := chi.URLParam(r, "token")
	job, ok := e.saves.get(token)
	if !ok {
		http.Error(w, "This save is no longer known. Open the dialog again.", http.StatusNotFound)
		return
	}
	e.renderSave(w, token, job)
}

// handleDelete removes a stopped instance and its folder.
func (e *managedEngine[I]) handleDelete(w http.ResponseWriter, r *http.Request) {
	if !e.apiReady(w, r) {
		return
	}
	inst, err := e.remove(chi.URLParam(r, "id"))
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	var answer any
	if e.kind.Deleted != nil {
		answer = e.kind.Deleted(inst)
	}
	switch {
	case e.forPage(r):
		e.changed(w, r)
	case answer != nil:
		respondJSON(w, answer)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// remove deletes a stopped instance and its folder, and returns it as it was.
func (e *managedEngine[I]) remove(id string) (inst I, err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.active(id) {
		return inst, conflictf("%s is running; stop it first.", e.name(id))
	}
	if inst, err = e.kind.Store().Instance(id); err != nil {
		return inst, err
	}
	if err := e.kind.Store().Delete(id); err != nil {
		return inst, err
	}
	if err := e.kind.Folders.RemoveDir(e.s.cfgCopy().DataDir, id); err != nil {
		slog.Warn("remove a "+e.kind.Name+" instance's folder", "instance", id, "error", err)
	}
	e.forget(id)
	return inst, nil
}

// handleAction starts, stops, restarts, locks, unlocks, updates or rolls
// back an instance, or loads one of its models. A start answers 202 once
// its checks pass; the pull and the container's start go on in the
// background, and the status says how they went.
func (e *managedEngine[I]) handleAction(w http.ResponseWriter, r *http.Request) {
	inst, ok := e.requested(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	action := chi.URLParam(r, "action")
	code := http.StatusOK
	var err error
	switch {
	case action == "start", action == "restart":
		code = http.StatusAccepted
		// The first start joins toolchest's container to a network, and
		// Docker before 28 then drops this very connection.
		err = e.startAgain(context.WithoutCancel(r.Context()), id, action == "restart")
	case action == "stop":
		// A request does not wake an instance stopped here.
		e.s.wholeUse.setUserStopped(e.key(id), true)
		err = e.stop(id)
	case action == "load" && e.kind.Load != nil:
		if err := e.kind.Load(id, r.FormValue("model")); err != nil {
			writeInstanceError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	case action == "lock", action == "unlock":
		err = e.lock(id, action == "lock")
	case action == "update", action == "rollback":
		e.changeImage(w, r, inst, action == "rollback")
		return
	default:
		http.Error(w, "unknown action "+action, http.StatusNotFound)
		return
	}
	if err != nil {
		writeInstanceError(w, r, err)
		return
	}
	if e.forPage(r) {
		e.changed(w, r)
		return
	}
	if inst, err = e.kind.Store().Instance(id); err != nil {
		writeInstanceError(w, r, err)
		return
	}
	respondJSONStatus(w, code, e.json(inst, ""))
}

// startAgain starts an instance for the user, with stop after a stop of the
// run it has.
func (e *managedEngine[I]) startAgain(ctx context.Context, id string, stop bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if stop {
		if err := e.stop(id); err != nil {
			return err
		}
	}
	if err := e.startLocked(ctx, id); err != nil {
		return err
	}
	e.s.wholeUse.setUserStopped(e.key(id), false)
	return nil
}

// lock locks or unlocks an instance. A locked one keeps its GPUs reserved
// while it is stopped, so a stopped one has to find them free. A running
// one holds them already.
func (e *managedEngine[I]) lock(id string, lock bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	inst, err := e.kind.Store().Instance(id)
	if err != nil {
		return err
	}
	v := e.kind.View(inst)
	if lock && !e.active(id) {
		if err := e.checkFree(v.GPUs, id, false); err != nil {
			return err
		}
	}
	v.Locked = lock
	e.kind.Set(&inst, v)
	_, err = e.kind.Store().Update(inst)
	return err
}

func (e *managedEngine[I]) handleLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := e.requested(w, r); ok {
		streamInstanceLogs(w, r, e.procs)
	}
}
