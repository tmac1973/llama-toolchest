package api

import (
	"cmp"
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"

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
	// Saved is the stored instance, and Message says how the change was
	// applied. Set at the end.
	Saved   basalt.Instance
	Message string
}

func (j *basaltSaveJob) update(f func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	f()
}

func (j *basaltSaveJob) setPhase(phase string) {
	j.update(func() { j.Phase = phase })
}

// runBasaltSave adds the instance asked for, or changes the stored
// instance old to it, and runs to the end of the save. old is the zero
// value for a new instance.
func (s *Server) runBasaltSave(job *basaltSaveJob, asked, old basalt.Instance) {
	saved, message, err := s.saveBasalt(job, asked, old)
	job.update(func() {
		if err != nil {
			job.Phase, job.Err = basaltSaveFailed, err
			return
		}
		job.Phase, job.Saved, job.Message = basaltSaveDone, saved, message
	})
}

// saveBasalt is runBasaltSave without the end of the job. It does not
// stop when the client goes away: an image pull would start again.
func (s *Server) saveBasalt(job *basaltSaveJob, asked, old basalt.Instance) (saved basalt.Instance, message string, err error) {
	fail := func(err error) (basalt.Instance, string, error) { return basalt.Instance{}, "", err }
	ctx := context.Background()
	inst, err := s.completeBasalt(asked, old)
	if err != nil {
		return fail(err)
	}
	p, err := s.basaltPlacement(ctx)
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
	s.basaltMu.Lock()
	defer s.basaltMu.Unlock()
	// The pull can take minutes, so look again at all that can have
	// changed since.
	if old.ID != "" {
		if old, err = s.basalt.Instance(old.ID); err != nil {
			return fail(err)
		}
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
	if err := s.basaltPort(&inst, portText(asked.Port), old.ID); err != nil {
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
	if _, err := s.basaltGPU(inst.GPU); err != nil {
		return fail(err)
	}
	// An instance that holds its GPU takes the new one at once.
	if active := editing && s.basaltActive(old.ID); inst.GPU != old.GPU && (active || inst.Locked) {
		if err := s.checkBasaltGPUFree(inst.GPU, old.ID, active); err != nil {
			return fail(err)
		}
	}
	return inst, nil
}

// applyBasalt stores an instance that Basalt accepted, and starts a
// running one again when it needs the change. The caller has basaltMu.
func (s *Server) applyBasalt(ctx context.Context, inst, old basalt.Instance) (saved basalt.Instance, message string, err error) {
	if old.ID == "" {
		saved, err = s.basalt.Add(inst)
		return saved, "Saved.", err
	}
	restart := s.basaltActive(old.ID) && basalt.NeedsRestart(old, inst)
	if inst.ID != old.ID {
		saved, err = s.renameBasalt(ctx, inst, old, restart)
	} else {
		saved, err = s.basalt.Update(inst)
	}
	if err != nil {
		return saved, "", err
	}
	s.endpointProber.ForgetModels(basaltKey(saved.ID), nil, basaltChangedModels(old, saved))
	if !restart {
		return saved, "Saved.", nil
	}
	err = s.basaltMgr.Stop(saved.ID) // a renamed one is stopped already
	if err == nil {
		err = s.startBasaltLocked(ctx, saved.ID)
	}
	if err != nil {
		slog.Warn("a Basalt instance did not start again after a change", "instance", saved.ID, "error", err)
		return saved, "Saved, but the instance did not start again: " + err.Error(), nil
	}
	return saved, "Saved. The instance starts again with the change.", nil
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
			if start := s.startBasaltLocked(ctx, old.ID); start != nil {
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
