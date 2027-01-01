package generation

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// SchemaVersion is the generation.json format this build reads and writes.
const SchemaVersion = 1

// Store errors that callers check for.
var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("ID already in use")
	ErrInUse    = errors.New("in use by an instance")
	ErrNoPort   = errors.New("no free port in the generation port range")
	ErrPortUsed = errors.New("already used by another instance")
)

type storeFile struct {
	SchemaVersion int        `json:"schema_version"`
	ModelSets     []ModelSet `json:"model_sets"`
	Instances     []Instance `json:"instances"`
}

// Store persists model sets and backend instances to
// <data>/config/generation.json. Nothing is written until the first change,
// so installs that never use generation backends gain no file.
type Store struct {
	f *jsonstore.File[storeFile]
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "generation.json")
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store {
	f := jsonstore.Open(StorePath(dataDir), "generation settings", SchemaVersion, storeFile{SchemaVersion: SchemaVersion})
	f.Fix(func(d *storeFile) {
		for i := range d.ModelSets {
			fixMaxFrames(&d.ModelSets[i])
		}
	})
	return &Store{f: f}
}

// ReadOnlyReason says why the store does not save: its file could not be
// read or parsed, or a newer version wrote it. "" when it saves.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

// fixMaxFrames lowers a catalog set's stored max frames to its catalog
// entry's when the entry's is lower now. A set keeps the copy it got at
// download, so without this a set downloaded before a limit was lowered
// would still accept requests that crash its backend. It raises only the
// 720p HunyuanVideo 1.5 sets stored with 69, their catalog limit from
// 2026-11-24 until it came to depend on the build (SetForBuild). Custom
// sets have no catalog entry and keep their own value.
func fixMaxFrames(m *ModelSet) {
	if m.CatalogID == "" || m.MaxFrames == 0 {
		return
	}
	e, ok := LookupCatalog(m.CatalogID)
	if !ok || e.MaxFrames == 0 {
		return
	}
	was69 := m.MaxFrames == 69 && strings.HasPrefix(e.Recipe, "hunyuan-video-15-") && e.MaxHeight == 720
	if e.MaxFrames < m.MaxFrames || was69 {
		m.MaxFrames = e.MaxFrames
	}
}

// Sets and instances go in and out of the store as deep copies: their
// slices must not share memory with the store's own, or a caller changing
// a set (a download recording a file's path) writes into data another
// goroutine is reading (a page being rendered).

func (m ModelSet) clone() ModelSet {
	m.Components = slices.Clone(m.Components)
	m.LaunchArgs = slices.Clone(m.LaunchArgs)
	m.Capabilities = slices.Clone(m.Capabilities)
	if m.StemTasks != nil {
		v := *m.StemTasks
		m.StemTasks = &v
	}
	return m
}

func (inst Instance) clone() Instance {
	inst.ExtraArgs = slices.Clone(inst.ExtraArgs)
	inst.MeasuredArgs = slices.Clone(inst.MeasuredArgs)
	inst.MeasurePoints = slices.Clone(inst.MeasurePoints)
	return inst
}

var (
	setList = jsonstore.List[ModelSet]{
		Name: "model set", ID: func(m ModelSet) string { return m.ID }, Clone: ModelSet.clone,
		NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
	instanceList = jsonstore.List[Instance]{
		Name: "instance", ID: func(inst Instance) string { return inst.ID }, Clone: Instance.clone,
		NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
)

// ModelSets returns a copy of all model sets.
func (s *Store) ModelSets() (out []ModelSet) {
	s.f.View(func(d *storeFile) { out = setList.All(d.ModelSets) })
	return out
}

// ModelSet returns the set with the given ID.
func (s *Store) ModelSet(id string) (m ModelSet, err error) {
	s.f.View(func(d *storeFile) { m, err = setList.Get(d.ModelSets, id) })
	return m, err
}

// AddModelSet stores a new set. Its ID must not be taken.
func (s *Store) AddModelSet(m ModelSet) error {
	return s.f.Update(func(d *storeFile) error { return setList.Add(&d.ModelSets, m) })
}

// UpdateModelSet replaces the stored set with the same ID.
func (s *Store) UpdateModelSet(m ModelSet) error {
	return s.f.Update(func(d *storeFile) error { return setList.Replace(&d.ModelSets, m) })
}

// DeleteModelSet removes a set. It is refused while an instance uses it.
func (s *Store) DeleteModelSet(id string) error {
	return s.f.Update(func(d *storeFile) error {
		if setList.Index(d.ModelSets, id) < 0 {
			return setList.NotFoundErr(id)
		}
		for _, inst := range d.Instances {
			if inst.ModelSetID == id {
				return fmt.Errorf("model set %q is used by instance %q: %w", id, inst.ID, ErrInUse)
			}
		}
		return setList.Delete(&d.ModelSets, id)
	})
}

// Instances returns a copy of all instances.
func (s *Store) Instances() (out []Instance) {
	s.f.View(func(d *storeFile) { out = instanceList.All(d.Instances) })
	return out
}

// Instance returns the instance with the given ID.
func (s *Store) Instance(id string) (inst Instance, err error) {
	s.f.View(func(d *storeFile) { inst, err = instanceList.Get(d.Instances, id) })
	return inst, err
}

// AddInstance stores a new instance. Its ID must not be taken and its
// model set must exist.
func (s *Store) AddInstance(inst Instance) error {
	return s.f.Update(func(d *storeFile) error {
		if instanceList.Index(d.Instances, inst.ID) >= 0 {
			return instanceList.TakenErr(inst.ID)
		}
		if setList.Index(d.ModelSets, inst.ModelSetID) < 0 {
			return setList.NotFoundErr(inst.ModelSetID)
		}
		return instanceList.Add(&d.Instances, inst)
	})
}

// UpdateInstance replaces the stored instance with the same ID.
func (s *Store) UpdateInstance(inst Instance) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Replace(&d.Instances, inst) })
}

// EditInstance changes the stored instance with this ID through fn, in one
// step, so that a change made meanwhile elsewhere is not overwritten.
func (s *Store) EditInstance(id string, fn func(*Instance)) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Edit(&d.Instances, id, fn) })
}

// DeleteInstance removes an instance.
func (s *Store) DeleteInstance(id string) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Delete(&d.Instances, id) })
}

// AssignPort returns the lowest port in [start, start+count) that no
// instance uses.
func (s *Store) AssignPort(start, count int) (int, error) {
	used := map[int]bool{}
	s.f.View(func(d *storeFile) {
		for _, inst := range d.Instances {
			used[inst.Port] = true
		}
	})
	for p := start; p < start+count; p++ {
		if !used[p] {
			return p, nil
		}
	}
	return 0, fmt.Errorf("%d–%d: %w", start, start+count-1, ErrNoPort)
}

// ModelsDir returns where generation model files are downloaded: a
// gen-models folder inside the LLM models directory, so they sit with the
// other model files (in a container, on the host's models mount). The LLM
// registry skips that folder, so it never takes them for language models.
// It is not created here; the downloader creates it when it is first
// needed.
func ModelsDir(cfg *config.Config) string {
	return filepath.Join(cfg.ModelsPath(), models.GenModelsDirName)
}
