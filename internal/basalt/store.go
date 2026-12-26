package basalt

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// SchemaVersion is the basalt.json format this build reads and writes.
const SchemaVersion = 1

// Store errors that callers check for.
var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("name already in use")
)

type storeFile struct {
	SchemaVersion int        `json:"schema_version"`
	Instances     []Instance `json:"instances"`
}

// Store persists Basalt instances to <data>/config/basalt.json, mode 0600
// because each instance holds its API key. Nothing is written until the
// first change.
type Store struct {
	f *jsonstore.File[storeFile]
}

var instanceList = jsonstore.List[Instance]{
	Name: "Basalt instance", ID: func(inst Instance) string { return inst.ID }, Clone: Instance.clone,
	NotFound: ErrNotFound, Taken: ErrIDTaken,
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "basalt.json")
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store {
	return &Store{f: jsonstore.Open(StorePath(dataDir), "Basalt settings", SchemaVersion, storeFile{SchemaVersion: SchemaVersion})}
}

// ReadOnlyReason says why the store does not save: its file could not be
// read or parsed, or a newer version wrote it. "" when it saves.
func (s *Store) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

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

// ModelOwner returns the instance that serves the model name.
func (s *Store) ModelOwner(name string) (owner Instance, ok bool) {
	s.f.View(func(d *storeFile) {
		i := slices.IndexFunc(d.Instances, func(inst Instance) bool { return inst.Serves(name) })
		if i >= 0 {
			owner, ok = d.Instances[i].clone(), true
		}
	})
	return owner, ok
}

// Add stores a new instance; its ID must be free. An empty APIKey gets a
// new random key.
func (s *Store) Add(inst Instance) (Instance, error) {
	inst.APIKey = cmp.Or(inst.APIKey, newAPIKey())
	if err := Validate(inst); err != nil {
		return Instance{}, err
	}
	err := s.f.Update(func(d *storeFile) error {
		if instanceList.Index(d.Instances, inst.ID) >= 0 {
			return instanceList.TakenErr(inst.ID)
		}
		if err := nameClash(d.Instances, inst.ID, inst); err != nil {
			return err
		}
		return instanceList.Add(&d.Instances, inst)
	})
	if err != nil {
		return Instance{}, err
	}
	return inst.clone(), nil
}

// Update replaces the stored instance with the same ID. The stored API
// key is kept when inst has none.
func (s *Store) Update(inst Instance) (Instance, error) {
	return s.Rename(inst.ID, inst)
}

// Rename updates the stored instance oldID, whose ID becomes inst.ID. It
// keeps its place in the list, and its API key when inst has none. When
// the file cannot be written, the instance stays as it was.
func (s *Store) Rename(oldID string, inst Instance) (Instance, error) {
	if err := Validate(inst); err != nil {
		return Instance{}, err
	}
	var was *Instance
	err := s.f.Update(func(d *storeFile) error {
		i := instanceList.Index(d.Instances, oldID)
		if i < 0 {
			return instanceList.NotFoundErr(oldID)
		}
		if inst.ID != oldID && instanceList.Index(d.Instances, inst.ID) >= 0 {
			return instanceList.TakenErr(inst.ID)
		}
		if err := nameClash(d.Instances, oldID, inst); err != nil {
			return err
		}
		inst.APIKey = cmp.Or(inst.APIKey, d.Instances[i].APIKey, newAPIKey())
		old := d.Instances[i]
		was = &old
		d.Instances[i] = inst.clone()
		return nil
	})
	if err != nil && was != nil {
		// The change is in memory although the save failed.
		s.f.Fix(func(d *storeFile) {
			if i := instanceList.Index(d.Instances, inst.ID); i >= 0 {
				d.Instances[i] = *was
			}
		})
	}
	if err != nil {
		return Instance{}, err
	}
	return inst.clone(), nil
}

// Delete removes an instance. Its folder is the caller's to delete.
func (s *Store) Delete(id string) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Delete(&d.Instances, id) })
}

// Serves reports whether one of the instance's models has the name.
func (inst Instance) Serves(name string) bool {
	return slices.ContainsFunc(inst.Models, func(m ModelEntry) bool { return m.Name == name })
}

// nameClash refuses a model name that an instance other than skipID
// serves. Clashes with other kinds of models are the API's to check: the
// store does not know them.
func nameClash(instances []Instance, skipID string, inst Instance) error {
	for _, other := range instances {
		if other.ID == skipID {
			continue
		}
		for _, m := range inst.Models {
			if other.Serves(m.Name) {
				return fmt.Errorf("model name %q is already served by Basalt instance %q", m.Name, other.ID)
			}
		}
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

// Validate checks what the store can check alone. A GPU that exists and
// is free, a free port, and names that other kinds of models use depend
// on the host and are the caller's. Settings that only Basalt knows are
// checked by Basalt itself.
func Validate(inst Instance) error {
	if err := validateID(inst.ID); err != nil {
		return err
	}
	if inst.GPU < 0 {
		return fmt.Errorf("GPU %d does not exist", inst.GPU)
	}
	if inst.Port < 0 || inst.Port > 65535 {
		return fmt.Errorf("port %d is not a port number", inst.Port)
	}
	if inst.IdleStopMin < 0 {
		return errors.New("idle stop must be 0 (off) or more minutes")
	}
	if strings.TrimSpace(inst.Image) == "" {
		return errors.New("choose an image")
	}
	if _, _, err := instanceSettings(inst); err != nil {
		return err
	}
	if len(inst.Models) == 0 {
		return errors.New("add at least one model")
	}
	for i, m := range inst.Models {
		if !endpoints.ValidModelName(m.Name) {
			return fmt.Errorf("model name %q may not be empty or have spaces or commas", m.Name)
		}
		if slices.ContainsFunc(inst.Models[:i], func(o ModelEntry) bool { return o.Name == m.Name }) {
			return fmt.Errorf("model name %q is used twice", m.Name)
		}
		if err := validateEntry(m); err != nil {
			return fmt.Errorf("model %s: %w", m.Name, err)
		}
	}
	return nil
}

// validateID checks an instance name, which is also the name of the
// instance's folder.
func validateID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("instance name %q may only have lowercase letters, digits, '.', '_' and '-'", id)
	}
	if id == "." || id == ".." {
		return fmt.Errorf("instance name %q needs a letter or a digit", id)
	}
	return nil
}

func validateEntry(m ModelEntry) error {
	switch {
	case m.File == "":
		return errors.New("choose a model file")
	case !filepath.IsLocal(m.File) || filepath.Clean(m.File) != m.File:
		return fmt.Errorf("file %q is not a path inside the basalt folder", m.File)
	case !strings.HasSuffix(m.File, FileSuffix):
		return fmt.Errorf("file %q is not a %s file", m.File, FileSuffix)
	case m.MaxContext < 0:
		return errors.New("the context may not be negative")
	case strings.ContainsFunc(m.KV, func(r rune) bool { return r <= ' ' || r == ',' }):
		return fmt.Errorf("KV cache format %q must be one word", m.KV)
	case m.Vision != "" && m.Vision != VisionOff && m.Vision != VisionDynamic && m.Vision != VisionCPU:
		return fmt.Errorf("image input %q must be %s, %s or %s", m.Vision, VisionOff, VisionDynamic, VisionCPU)
	}
	_, err := entrySettings(m)
	return err
}
