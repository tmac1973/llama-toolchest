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

// SchemaVersion is the forks.json format this build writes. Version 1
// had one model set per fork and no set on an instance; Load upgrades it
// (upgradeV1).
const SchemaVersion = 2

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
	return &Store{f: jsonstore.OpenUpgrading(StorePath(dataDir), "fork settings", SchemaVersion,
		storeFile{SchemaVersion: SchemaVersion}, upgradeV1)}
}

// upgradeV1 gives version 1 model sets and instances the one set their
// fork had then: its first set. Entries of a fork this build does not
// know keep an empty set ID; they stay in the file as they are.
func upgradeV1(from int, d *storeFile) error {
	if from != 1 {
		return fmt.Errorf("unknown schema version %d", from)
	}
	firstSet := func(forkID string) string {
		if f, ok := Find(forkID); ok && len(f.Sets) > 0 {
			return f.Sets[0].ID
		}
		return ""
	}
	for i := range d.ModelSets {
		if d.ModelSets[i].SetID == "" {
			d.ModelSets[i].SetID = firstSet(d.ModelSets[i].ForkID)
		}
	}
	for i := range d.Instances {
		if d.Instances[i].SetID == "" {
			d.Instances[i].SetID = firstSet(d.Instances[i].ForkID)
		}
	}
	d.SchemaVersion = SchemaVersion
	return nil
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
		Name: "model set", ID: func(m ModelSet) string { return setKey(m.ForkID, m.SetID) },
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

// setKey is a model set's ID in the store.
func setKey(forkID, setID string) string { return forkID + "/" + setID }

// ModelSet returns a fork's downloaded set.
func (s *Store) ModelSet(forkID, setID string) (m ModelSet, err error) {
	s.f.View(func(d *storeFile) { m, err = setList.Get(d.ModelSets, setKey(forkID, setID)) })
	return m, err
}

// PutModelSet stores a model set, replacing the one with the same fork
// and set.
func (s *Store) PutModelSet(m ModelSet) error {
	return s.f.Update(func(d *storeFile) error {
		setList.Put(&d.ModelSets, m)
		return nil
	})
}

// DeleteModelSet removes a model set. The files are the caller's to
// delete.
func (s *Store) DeleteModelSet(forkID, setID string) error {
	return s.f.Update(func(d *storeFile) error { return setList.Delete(&d.ModelSets, setKey(forkID, setID)) })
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
var deniedArgs = []string{"--host", "--port", "-m", "--model", "-md", "--model-draft", "--preset"}

// validateInstance checks what the store can check alone: the ID, the
// fork, the set or router model (not whether the router model exists),
// the preset, the extra arguments and the environment lines. Ports and GPUs
// depend on the host and are checked by the caller.
func validateInstance(inst Instance) error {
	if !instanceIDPattern.MatchString(inst.ID) {
		return fmt.Errorf("instance name %q %w", inst.ID, ErrBadID)
	}
	if inst.IdleStopMin < 0 {
		return errors.New("idle stop must be 0 (off) or more minutes")
	}
	f, ok := Find(inst.ForkID)
	if !ok {
		return fmt.Errorf("unknown fork %q", inst.ForkID)
	}
	return validateInstanceOf(f, inst)
}

// validateInstanceOf is validateInstance's check of an instance against
// its fork f.
func validateInstanceOf(f Fork, inst Instance) error {
	switch {
	case inst.SetID != "" && inst.ModelID != "", inst.SetID == "" && inst.ModelID == "":
		return errors.New("choose a model set or a chat model")
	case inst.ModelID != "":
		if !f.AnyModel {
			return fmt.Errorf("%s runs only its own model sets", f.Name)
		}
		if inst.Preset != "" || inst.Headless {
			return errors.New("card presets are for model sets only")
		}
	default:
		set, ok := f.Set(inst.SetID)
		if !ok {
			return fmt.Errorf("unknown model set %q for %s", inst.SetID, f.Name)
		}
		if err := checkPreset(set, inst); err != nil {
			return err
		}
	}
	if err := checkGPUs(f, inst.GPUs()); err != nil {
		return err
	}
	if err := CheckExtraArgs(inst.ExtraArgs); err != nil {
		return err
	}
	return CheckEnv(inst.ExtraEnv)
}

// checkPreset checks an instance's card preset against its set.
func checkPreset(set SetSpec, inst Instance) error {
	if inst.Preset == "" {
		if inst.Headless {
			return errors.New("choose a preset for the no-display option")
		}
		return nil
	}
	p, ok := set.Preset(inst.Preset)
	if !ok {
		return fmt.Errorf("%s has no preset %q", set.Name, inst.Preset)
	}
	if inst.Headless && !p.Headless {
		return fmt.Errorf("the %s preset has no variant for a GPU with no display", p.Name)
	}
	return nil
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
