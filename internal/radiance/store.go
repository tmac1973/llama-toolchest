package radiance

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
	"go.yaml.in/yaml/v3"
)

// SchemaVersion is the radiance.json format this build reads and writes.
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

// Store persists Radiance instances to <data>/config/radiance.json, mode
// 0600 because each instance holds its API key. Nothing is written until
// the first change.
type Store struct {
	f *jsonstore.File[storeFile]
}

var instanceList = jsonstore.List[Instance]{
	Name: "Radiance instance", ID: func(inst Instance) string { return inst.ID }, Clone: Instance.clone,
	NotFound: ErrNotFound, Taken: ErrIDTaken,
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string {
	return filepath.Join(dataDir, "config", "radiance.json")
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store {
	return &Store{f: jsonstore.Open(StorePath(dataDir), "Radiance settings", SchemaVersion, storeFile{SchemaVersion: SchemaVersion})}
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
	if name == "" {
		return Instance{}, false
	}
	s.f.View(func(d *storeFile) {
		for _, inst := range d.Instances {
			if slices.ContainsFunc(inst.Models, func(m ModelEntry) bool { return m.Name == name }) {
				owner, ok = inst.clone(), true
				return
			}
		}
	})
	return owner, ok
}

// Add stores a new instance; its ID must be free. An empty APIKey gets a
// new random key.
func (s *Store) Add(inst Instance) (Instance, error) {
	if inst.APIKey == "" {
		inst.APIKey = newAPIKey()
	}
	if err := validateInstance(inst); err != nil {
		return Instance{}, err
	}
	if err := CheckNewID(inst.ID); err != nil {
		return Instance{}, err
	}
	err := s.f.Update(func(d *storeFile) error {
		if instanceList.Index(d.Instances, inst.ID) >= 0 {
			return instanceList.TakenErr(inst.ID)
		}
		if err := nameClash(d.Instances, inst); err != nil {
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

// Rename updates the stored instance oldID, optionally changing its ID to
// inst.ID while preserving list order and its API key when inst has none.
func (s *Store) Rename(oldID string, inst Instance) (Instance, error) {
	err := s.f.Update(func(d *storeFile) error {
		i := instanceList.Index(d.Instances, oldID)
		if i < 0 {
			return instanceList.NotFoundErr(oldID)
		}
		if inst.ID != oldID {
			if err := CheckNewID(inst.ID); err != nil {
				return err
			}
			if instanceList.Index(d.Instances, inst.ID) >= 0 {
				return instanceList.TakenErr(inst.ID)
			}
		}
		if inst.APIKey == "" {
			inst.APIKey = d.Instances[i].APIKey
		}
		if err := validateInstance(inst); err != nil {
			return err
		}
		if err := nameClashExcluding(d.Instances, oldID, inst); err != nil {
			return err
		}
		d.Instances[i] = inst.clone()
		return nil
	})
	if err != nil {
		return Instance{}, err
	}
	return inst.clone(), nil
}

// Delete removes an instance. Its config folder is the caller's to
// delete (RemoveConfigDir).
func (s *Store) Delete(id string) error {
	return s.f.Update(func(d *storeFile) error { return instanceList.Delete(&d.Instances, id) })
}

// nameClash refuses a model name that another of the instances serves.
// Clashes with router models, forks, generation instances and endpoints
// are the API's to check: the store does not know them.
func nameClash(instances []Instance, inst Instance) error {
	return nameClashExcluding(instances, inst.ID, inst)
}

func nameClashExcluding(instances []Instance, skipID string, inst Instance) error {
	for _, other := range instances {
		if other.ID == skipID {
			continue
		}
		for _, m := range inst.Models {
			if slices.ContainsFunc(other.Models, func(o ModelEntry) bool { return o.Name == m.Name }) {
				return fmt.Errorf("model name %q is already served by Radiance instance %q", m.Name, other.ID)
			}
		}
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

// reservedIDs are the names in <data>/radiance that toolchest uses for
// other things: the converter's folder (radconvert.ConvertDataDir) and
// the seccomp profile (SeccompPath). An instance's config folder has the
// instance's name, so the two would share it.
var reservedIDs = []string{"convert", "seccomp-radiance.json"}

// CheckNewID refuses a name that toolchest uses itself, for a new or a
// renamed instance. It is not part of Validate, so an instance that has
// such a name already can still be changed.
func CheckNewID(id string) error {
	if slices.Contains(reservedIDs, id) {
		return fmt.Errorf("instance name %q is used by llama-toolchest itself; choose another name", id)
	}
	return nil
}

// toolchestKeys are the top-level config keys toolchest writes itself.
var toolchestKeys = []string{"server", "cards"}

// validateInstance checks what the store can check alone. GPUs that
// exist, a free port and free GPUs depend on the host and are the
// caller's.
func validateInstance(inst Instance) error {
	if !idPattern.MatchString(inst.ID) {
		return fmt.Errorf("instance name %q may only have lowercase letters, digits, '.', '_' and '-'", inst.ID)
	}
	// The ID names a folder, which a delete or a rename removes.
	if inst.ID == "." || inst.ID == ".." {
		return fmt.Errorf("instance name %q needs a letter or a digit", inst.ID)
	}
	if len(inst.GPUs) == 0 {
		return errors.New("choose at least one GPU")
	}
	for i, g := range inst.GPUs {
		if g < 0 {
			return fmt.Errorf("GPU %d does not exist", g)
		}
		if slices.Contains(inst.GPUs[:i], g) {
			return fmt.Errorf("GPU %d is listed twice", g)
		}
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
	if inst.APIKey == "" {
		return errors.New("the instance has no API key")
	}
	top, err := parseYAMLMap(inst.ExtraYAML)
	if err != nil {
		return fmt.Errorf("instance YAML: %w", err)
	}
	for _, k := range toolchestKeys {
		if _, ok := top[k]; ok {
			return fmt.Errorf("instance YAML may not set %q: llama-toolchest sets it", k)
		}
	}
	if err := validateEnv(inst.Env); err != nil {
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
		if err := validFile(m.File); err != nil {
			return fmt.Errorf("model %s: %w", m.Name, err)
		}
		if m.TP < 1 || m.TP > len(inst.GPUs) {
			return fmt.Errorf("model %s: tp must be from 1 to %d, the number of GPUs", m.Name, len(inst.GPUs))
		}
		if m.MaxModelLen < 0 {
			return fmt.Errorf("model %s: max model length may not be negative", m.Name)
		}
		if _, err := parseYAMLMap(m.ExtraYAML); err != nil {
			return fmt.Errorf("model %s YAML: %w", m.Name, err)
		}
	}
	return nil
}

// Validate checks what the store checks on a save, apart from the key
// and name clashes with other instances.
func Validate(inst Instance) error {
	if inst.APIKey == "" {
		inst.APIKey = "unset"
	}
	return validateInstance(inst)
}

// reservedEnv are the variables toolchest sets on a Radiance container
// itself, or that would move it to other GPUs than the instance's.
var reservedEnv = []string{APIKeyEnv, "ROCR_VISIBLE_DEVICES", "HIP_VISIBLE_DEVICES", "GPU_DEVICE_ORDINAL", "CUDA_VISIBLE_DEVICES"}

// envNamePattern is a portable environment variable name.
var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// validateEnv checks an instance's extra environment variables.
func validateEnv(env []string) error {
	seen := map[string]bool{}
	for _, kv := range env {
		name, value, ok := strings.Cut(kv, "=")
		switch {
		case !ok:
			return fmt.Errorf("environment variable %q needs the form NAME=value", kv)
		case !envNamePattern.MatchString(name):
			return fmt.Errorf("environment variable name %q may only have letters, digits and '_', and may not start with a digit", name)
		case slices.Contains(reservedEnv, name):
			return fmt.Errorf("environment variable %s may not be set: llama-toolchest sets it or it chooses the GPUs", name)
		case seen[name]:
			return fmt.Errorf("environment variable %s is set twice", name)
		case strings.ContainsAny(value, "\r\n\x00"):
			return fmt.Errorf("environment variable %s: the value may not have line breaks", name)
		}
		seen[name] = true
	}
	return nil
}

// ParseEnv reads environment variables from text, one NAME=value per
// line. Blank lines and lines that start with # are skipped, and spaces
// around the name are dropped; the value is kept as written.
func ParseEnv(text string) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		name, value, ok := strings.Cut(line, "=")
		if !ok {
			out = append(out, strings.TrimSpace(line))
			continue
		}
		out = append(out, strings.TrimSpace(name)+"="+value)
	}
	return out
}

// validFile checks a model file path relative to <models>/rad/.
func validFile(f string) error {
	switch {
	case f == "":
		return errors.New("choose a model file")
	case path.IsAbs(f) || strings.HasPrefix(f, `\`):
		return fmt.Errorf("file %q must be relative to the rad folder", f)
	case path.Clean(f) != f || f == "." || strings.HasPrefix(f, "../") || f == "..":
		return fmt.Errorf("file %q is not a clean path inside the rad folder", f)
	}
	return nil
}

// parseYAMLMap reads a YAML mapping; empty text is an empty mapping.
func parseYAMLMap(text string) (map[string]any, error) {
	out := map[string]any{}
	if strings.TrimSpace(text) == "" {
		return out, nil
	}
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		return nil, err
	}
	switch m := v.(type) {
	case nil:
		return out, nil
	case map[string]any:
		return m, nil
	}
	return nil, errors.New("must be a mapping of keys to values")
}
