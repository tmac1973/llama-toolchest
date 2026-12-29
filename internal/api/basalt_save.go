package api

import (
	"cmp"
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/basalt"
	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// Saves of Basalt instances. Basalt itself checks the config, in the image
// that will run it, before anything is stored: so an instance in the store
// is one that Basalt accepted.

// The phases of a basaltSaveJob, in order. A save ends with
// basaltSaveDone or basaltSaveFailed.
const (
	basaltSaveImage  = "image"
	basaltSaveCheck  = "check"
	basaltSaveApply  = "apply"
	basaltSaveDone   = "done"
	basaltSaveFailed = "failed"
)

// basaltSaveJob is a save in progress. mu guards it while the save runs.
type basaltSaveJob struct {
	mu sync.Mutex
	// Phase is what the save does now.
	Phase string
	// Line is the image pull's last line.
	Line string
	// Err is why the save failed. The stored instance is then as before.
	Err error
	// Saved is set at the end of a save that did not fail.
	Saved basaltSaved
	done  time.Time
	// Asked is the instance as the dialog sent it, and OriginalID the name
	// of the stored one, "" for a new instance. A failed save shows the
	// dialog again with them.
	Asked      basalt.Instance
	OriginalID string
	// ImageOnly is set for an update and a roll back: of Asked, only the
	// image counts. The rest is as the store has it when the pull is done.
	ImageOnly bool
}

// basaltSaved is the result of a save.
type basaltSaved struct {
	Inst basalt.Instance
	// Message says how the change was applied. NotStarted is set when an
	// instance that ran did not start again; Message has the reason.
	Message    string
	NotStarted bool
}

// ended is when the save ended, the zero time while it runs.
func (j *basaltSaveJob) ended() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.done
}

func (j *basaltSaveJob) update(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
}

func (j *basaltSaveJob) setPhase(phase string) {
	j.update(func() { j.Phase = phase })
}

// runBasaltSave adds the instance that the job asks for, or changes the
// stored instance old to it, and runs to the end of the save. old is the
// zero value for a new instance.
func (s *Server) runBasaltSave(job *basaltSaveJob, old basalt.Instance) {
	saved, err := s.saveBasalt(job, job.Asked, old)
	job.update(func() {
		job.done = time.Now()
		if err != nil {
			job.Phase, job.Err = basaltSaveFailed, err
			return
		}
		job.Phase, job.Saved = basaltSaveDone, saved
	})
}

// followBasaltSave runs a save in the background, and answers the page
// with its progress.
func (s *Server) followBasaltSave(w http.ResponseWriter, job *basaltSaveJob, old basalt.Instance) {
	token := s.basaltSaves.add(job)
	go s.runBasaltSave(job, old)
	s.renderBasaltSave(w, token, job)
}

// answerBasaltSave runs a save to its end, and answers with the instance
// as JSON.
func (s *Server) answerBasaltSave(w http.ResponseWriter, r *http.Request, job *basaltSaveJob, old basalt.Instance) {
	s.runBasaltSave(job, old)
	if job.Err != nil {
		writeInstanceError(w, r, job.Err)
		return
	}
	view := s.basaltInstanceView(job.Saved.Inst)
	view.Message = job.Saved.Message
	code := http.StatusOK
	if old.ID == "" {
		code = http.StatusCreated
	}
	respondJSONStatus(w, code, view)
}

// saveBasalt is runBasaltSave without the end of the job. It does not
// stop when the client goes away: an image pull would start again.
func (s *Server) saveBasalt(job *basaltSaveJob, asked, old basalt.Instance) (basaltSaved, error) {
	fail := func(err error) (basaltSaved, error) { return basaltSaved{}, err }
	ctx := context.Background()
	inst, err := s.completeBasalt(asked, old)
	if err != nil {
		return fail(err)
	}
	p, err := s.basaltEngine.placement(ctx)
	if err != nil {
		return fail(err)
	}
	job.setPhase(basaltSaveImage)
	err = containerapi.EnsureImage(ctx, s.engine, inst.Image, func(line string) {
		job.update(func() { job.Line = line })
	})
	if err != nil {
		return fail(err)
	}

	job.setPhase(basaltSaveCheck)
	s.basaltEngine.mu.Lock()
	defer s.basaltEngine.mu.Unlock()
	// The pull can take minutes, so look again at all that can have
	// changed since.
	if old.ID != "" {
		if old, err = s.basalt.Instance(old.ID); err != nil {
			return fail(err)
		}
	}
	if job.ImageOnly {
		image := asked.Image
		asked = old
		asked.Image = image
		job.update(func() { job.Asked = asked })
	}
	if inst, err = s.completeBasalt(asked, old); err != nil {
		return fail(err)
	}
	if err := basalt.Check(ctx, s.engine, inst, p, nil); err != nil {
		return fail(err)
	}
	job.setPhase(basaltSaveApply)
	return s.applyBasalt(ctx, inst, old)
}

// completeBasalt returns the instance asked for with what the user does
// not set: from the stored instance old, the lock (only lock and unlock
// change it), the image, the API key and the port when asked has none, and
// the image before this one. It refuses what cannot be saved, apart from the config,
// which Basalt checks.
func (s *Server) completeBasalt(asked, old basalt.Instance) (basalt.Instance, error) {
	fail := func(err error) (basalt.Instance, error) { return basalt.Instance{}, err }
	editing := old.ID != ""
	inst := asked
	inst.ID = cmp.Or(strings.TrimSpace(asked.ID), old.ID)
	inst.Image = cmp.Or(strings.TrimSpace(asked.Image), old.Image, basalt.DefaultImage)
	inst.Locked, inst.PrevImage = old.Locked, old.PrevImage
	if editing && inst.Image != old.Image {
		inst.PrevImage = old.Image
	}
	inst.APIKey = cmp.Or(asked.APIKey, old.APIKey)
	inst.Port = old.Port
	if err := s.basaltEngine.givePort(&inst, portText(asked.Port), old.ID); err != nil {
		return fail(err)
	}
	if err := basalt.Validate(inst); err != nil {
		return fail(err)
	}
	if inst.ID != old.ID {
		if _, err := s.basalt.Instance(inst.ID); err == nil {
			return fail(conflictf("A Basalt instance named %q exists already.", inst.ID))
		}
		dir := basalt.Dir(s.cfgCopy().DataDir, inst.ID)
		if _, err := os.Lstat(dir); err == nil && editing {
			return fail(conflictf("The folder %s exists already. Use another name, or delete the folder.", dir))
		}
	}
	for _, m := range inst.Models {
		if what := s.modelNameOwner(m.Name, basaltKey(old.ID)); what != "" {
			return fail(conflictf("The model name %q is already %s. Use another name.", m.Name, what))
		}
	}
	if _, err := s.basaltEngine.gpus([]int{inst.GPU}); err != nil {
		return fail(err)
	}
	// An instance that holds its GPU takes the new one at once.
	if active := editing && s.basaltActive(old.ID); inst.GPU != old.GPU && (active || inst.Locked) {
		if err := s.basaltEngine.checkFree([]int{inst.GPU}, old.ID, active); err != nil {
			return fail(err)
		}
	}
	return inst, nil
}

// applyBasalt stores an instance that Basalt accepted, and starts a
// running one again when it needs the change. The caller has the
// engine's lock.
func (s *Server) applyBasalt(ctx context.Context, inst, old basalt.Instance) (basaltSaved, error) {
	if old.ID == "" {
		saved, err := s.basalt.Add(inst)
		return basaltSaved{Inst: saved, Message: "Saved."}, err
	}
	var saved basalt.Instance
	var err error
	restart := s.basaltActive(old.ID) && basalt.NeedsRestart(old, inst)
	if inst.ID != old.ID {
		saved, err = s.renameBasalt(ctx, inst, old, restart)
	} else {
		saved, err = s.basalt.Update(inst)
	}
	if err != nil {
		return basaltSaved{}, err
	}
	s.endpointProber.ForgetModels(basaltKey(saved.ID), nil, basaltChangedModels(old, saved))
	if !restart {
		return basaltSaved{Inst: saved, Message: "Saved."}, nil
	}
	err = s.basaltMgr.Stop(saved.ID) // a renamed one is stopped already
	if err == nil {
		err = s.basaltEngine.startLocked(ctx, saved.ID)
	}
	if err != nil {
		slog.Warn("a Basalt instance did not start again after a change", "instance", saved.ID, "error", err)
		return basaltSaved{Inst: saved, Message: "Saved, but the instance did not start again: " + err.Error(), NotStarted: true}, nil
	}
	return basaltSaved{Inst: saved, Message: "Saved. The instance starts again with the change."}, nil
}

// renameBasalt gives the instance old the name and the settings of inst,
// and its folder the new name. active says that old runs: it is stopped
// for the change, and starts again under its old name when the change
// fails.
func (s *Server) renameBasalt(ctx context.Context, inst, old basalt.Instance, active bool) (basalt.Instance, error) {
	dataDir := s.cfgCopy().DataDir
	if active {
		if err := s.basaltMgr.Stop(old.ID); err != nil {
			return basalt.Instance{}, err
		}
	}
	err := basalt.MoveDir(dataDir, old.ID, inst.ID)
	var saved basalt.Instance
	if err == nil {
		if saved, err = s.basalt.Rename(old.ID, inst); err != nil {
			if undo := basalt.MoveDir(dataDir, inst.ID, old.ID); undo != nil {
				slog.Warn("a Basalt instance's folder keeps its new name after a failed rename", "instance", old.ID, "error", undo)
			}
		}
	}
	if err != nil {
		if active {
			if start := s.basaltEngine.startLocked(ctx, old.ID); start != nil {
				slog.Warn("a Basalt instance did not start again after a failed rename", "instance", old.ID, "error", start)
			}
		}
		return basalt.Instance{}, err
	}
	stopped := s.wholeUse.stoppedByUser(basaltKey(old.ID))
	s.forgetBasalt(old.ID)
	s.wholeUse.setUserStopped(basaltKey(saved.ID), stopped)
	return saved, nil
}

// basaltChangedModels names the models of old that are gone from now or
// have other settings there; all of them when the image or a setting for
// all models changed. The prober drops what it remembers of them, so a
// stopped instance does not list a context it no longer has.
func basaltChangedModels(old, now basalt.Instance) []string {
	all := old.Image != now.Image || old.ExtraJSON != now.ExtraJSON
	kept := map[basalt.ModelEntry]bool{}
	for _, m := range now.Models {
		kept[m] = true
	}
	var names []string
	for _, m := range old.Models {
		if all || !kept[m] {
			names = append(names, m.Name)
		}
	}
	return names
}
