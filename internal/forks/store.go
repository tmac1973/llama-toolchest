package forks

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// SchemaVersion is the forks.json format this build reads and writes.
const SchemaVersion = 1

// Store errors that callers check for.
var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("ID already in use")
	ErrBadID    = errors.New("may only have lowercase letters, digits, '.', '_' and '-'")
)

type storeFile struct {
	SchemaVersion int        `json:"schema_version"`
	ModelSets     []ModelSet `json:"model_sets"`
	Instances     []Instance `json:"instances"`
}

// Store persists fork model sets and fork instances to
// <data>/config/forks.json. Nothing is written until the first change,
// so installs that never use forks gain no file.
type Store struct {
	f *jsonstore.File[storeFile]
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "forks.json")
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store {
	return &Store{f: jsonstore.Open(StorePath(dataDir), "fork settings", SchemaVersion, storeFile{SchemaVersion: SchemaVersion})}
}

// ReadOnlyReason says why the store does not save: its file could not be
// read or parsed, or a newer version wrote it. "" when it saves.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

// Instances go in and out of the store as deep copies, so a caller
// changing one never writes into memory another goroutine reads.
func (inst Instance) clone() Instance {
	inst.ExtraArgs = slices.Clone(inst.ExtraArgs)
	inst.ExtraEnv = slices.Clone(inst.ExtraEnv)
	inst.ExtraGPUs = slices.Clone(inst.ExtraGPUs)
	return inst
}

var (
	// A model set has no slices, so a plain copy is a deep one.
	setList = jsonstore.List[ModelSet]{
		Name: "model set for", ID: func(m ModelSet) string { return m.ForkID },
		Clone: func(m ModelSet) ModelSet { return m }, NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
	instanceList = jsonstore.List[Instance]{
		Name: "fork instance", ID: func(inst Instance) string { return inst.ID }, Clone: Instance.clone,
		NotFound: ErrNotFound, Taken: ErrIDTaken,
	}
)

// ModelSets returns a copy of all model sets.
func (s *Store) ModelSets() (out []ModelSet) {
	s.f.View(func(d *storeFile) { out = setList.All(d.ModelSets) })
	return out
}

// ModelSet returns the model set of a fork.
func (s *Store) ModelSet(forkID string) (m ModelSet, err error) {
	s.f.View(func(d *storeFile) { m, err = setList.Get(d.ModelSets, forkID) })
	return m, err
}

// PutModelSet stores a fork's model set, replacing the one it had.
func (s *Store) PutModelSet(m ModelSet) error {
	return s.f.Update(func(d *storeFile) error {
		setList.Put(&d.ModelSets, m)
		return nil
	})
}

// DeleteModelSet removes a fork's model set. The files are the caller's
// to delete.
func (s *Store) DeleteModelSet(forkID string) error {
	return s.f.Update(func(d *storeFile) error { return setList.Delete(&d.ModelSets, forkID) })
}

// Instances returns a copy of all fork instances.
func (s *Store) Instances() (out []Instance) {
	s.f.View(func(d *storeFile) { out = instanceList.All(d.Instances) })
	return out
}

// Instance returns the instance with the given ID.
func (s *Store) Instance(id string) (inst Instance, err error) {
	s.f.View(func(d *storeFile) { inst, err = instanceList.Get(d.Instances, id) })
	return inst, err
}

// AddInstance stores a new instance. Its ID must be valid and not taken.
func (s *Store) AddInstance(inst Instance) error {
	if err := validateInstance(inst); err != nil {
		return err
	}
	return s.f.Update(func(d *storeFile) error { return instanceList.Add(&d.Instances, inst) })
}

// UpdateInstance replaces the stored instance with the same ID.
func (s *Store) UpdateInstance(inst Instance) error {
	if err := validateInstance(inst); err != nil {
		return err
	}
	return s.f.Update(func(d *storeFile) error { return instanceList.Replace(&d.Instances, inst) })
}

// DeleteInstance removes an instance.
func (s *Store) DeleteInstance(id string) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Delete(&d.Instances, id) })
}

var (
	instanceIDPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)
	envNamePattern    = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)
)

// deniedArgs are the options a fork instance gets from toolchest or its
// recipe's model files; a second copy in the extra arguments would win
// over them and break the instance.
var deniedArgs = []string{"--host", "--port", "-m", "--model", "-md", "--model-draft"}

// validateInstance checks what the store can check alone: the ID, the
// fork, the extra arguments and the environment lines. Ports and GPUs
// depend on the host and are checked by the caller.
func validateInstance(inst Instance) error {
	if !instanceIDPattern.MatchString(inst.ID) {
		return fmt.Errorf("instance name %q %w", inst.ID, ErrBadID)
	}
	f, ok := Find(inst.ForkID)
	if !ok {
		return fmt.Errorf("unknown fork %q", inst.ForkID)
	}
	if err := checkGPUs(f, inst.GPUs()); err != nil {
		return err
	}
	if err := CheckExtraArgs(inst.ExtraArgs); err != nil {
		return err
	}
	return CheckEnv(inst.ExtraEnv)
}

// checkGPUs checks an instance's GPUs: no more than the fork can use, and
// each one a different GPU.
func checkGPUs(f Fork, gpus []int) error {
	if len(gpus) > f.GPULimit() {
		return fmt.Errorf("%s uses at most %d GPU(s); this instance has %d", f.Name, f.GPULimit(), len(gpus))
	}
	for i, g := range gpus {
		if g < 0 {
			return fmt.Errorf("GPU %d does not exist", g)
		}
		if slices.Contains(gpus[:i], g) {
			return fmt.Errorf("GPU %d is chosen twice", g)
		}
	}
	return nil
}

// CheckExtraArgs refuses the options toolchest sets itself.
func CheckExtraArgs(args []string) error {
	for _, a := range args {
		name, _, _ := strings.Cut(a, "=")
		if slices.Contains(deniedArgs, name) {
			return fmt.Errorf("%s is set by llama-toolchest and cannot be given here", name)
		}
	}
	return nil
}

// CheckEnv checks NAME=value lines: NAME is upper case letters, digits
// and '_', and does not start with a digit.
func CheckEnv(lines []string) error {
	for _, line := range lines {
		name, _, ok := strings.Cut(line, "=")
		if !ok || !envNamePattern.MatchString(name) {
			return fmt.Errorf("%q is not NAME=value", line)
		}
	}
	return nil
}
