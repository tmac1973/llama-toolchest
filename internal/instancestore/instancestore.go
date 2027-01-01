// Package instancestore keeps the instances of an engine that toolchest
// runs in containers (Radiance, Basalt) in a JSON file: their IDs, their
// API keys, and the model names that no two of them may share. What an
// instance is made of is the engine's own.
package instancestore

import (
	"cmp"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/jsonstore"
)

// SchemaVersion is the file format this build reads and writes, for an
// engine whose Kind has no Version.
const SchemaVersion = 1

// Store errors that callers check for.
var (
	ErrNotFound = errors.New("not found")
	ErrIDTaken  = errors.New("name already in use")
)

// Kind is what a store needs to know of an engine and its instances I.
type Kind[I any] struct {
	// Engine names the engine in messages and in the file's name:
	// "Radiance" gives <data>/config/radiance.json.
	Engine string
	// Of gives the parts of an instance that the store uses.
	Of func(*I) Parts
	// Clone returns a deep copy, so callers never share slices with the
	// store.
	Clone func(I) I
	// Validate checks an instance by itself, before it is stored.
	Validate func(I) error
	// CheckNewID, when set, refuses a name for a new or a renamed
	// instance that a stored one may still have.
	CheckNewID func(id string) error
	// Version is the engine's own file format, 0 for SchemaVersion, and
	// Upgrade changes the instances of an older file to it. The result is in
	// memory after the load, and in the file after the first change.
	Version int
	Upgrade func(from int, instances []I) error
}

// Parts are the parts of an instance that a store uses.
type Parts struct {
	ID string
	// APIKey points into the instance, since the store sets it.
	APIKey *string
	// Models are the names of its models.
	Models []string
}

// Path returns where the store lives under a data directory.
func (k Kind[I]) Path(dataDir string) string {
	return filepath.Join(dataDir, "config", strings.ToLower(k.Engine)+".json")
}

func (k Kind[I]) version() int { return cmp.Or(k.Version, SchemaVersion) }

// upgrade is Upgrade for a whole file, nil when the kind has none.
func (k Kind[I]) upgrade() func(from int, d *file[I]) error {
	if k.Upgrade == nil {
		return nil
	}
	return func(from int, d *file[I]) error {
		d.SchemaVersion = k.version()
		return k.Upgrade(from, d.Instances)
	}
}

func (k Kind[I]) id(inst I) string { return k.Of(&inst).ID }

type file[I any] struct {
	SchemaVersion int `json:"schema_version"`
	Instances     []I `json:"instances"`
}

// Store persists an engine's instances, mode 0600 because each instance
// holds its API key. Nothing is written until the first change.
type Store[I any] struct {
	kind Kind[I]
	list jsonstore.List[I]
	f    *jsonstore.File[file[I]]
}

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load[I any](kind Kind[I], dataDir string) *Store[I] {
	return &Store[I]{
		kind: kind,
		list: jsonstore.List[I]{Name: kind.Engine + " instance", ID: kind.id, Clone: kind.Clone, NotFound: ErrNotFound, Taken: ErrIDTaken},
		f:    jsonstore.OpenUpgrading(kind.Path(dataDir), kind.Engine+" settings", kind.version(), file[I]{SchemaVersion: kind.version()}, kind.upgrade()),
	}
}

// ReadOnlyReason says why the store does not save: its file could not be
// read or parsed, or a newer version wrote it. "" when it saves.
func (s *Store[I]) ReadOnlyReason() string { return s.f.ReadOnlyReason() }

// Instances returns a copy of all instances.
func (s *Store[I]) Instances() (out []I) {
	s.f.View(func(d *file[I]) { out = s.list.All(d.Instances) })
	return out
}

// Instance returns the instance with the given ID.
func (s *Store[I]) Instance(id string) (inst I, err error) {
	s.f.View(func(d *file[I]) { inst, err = s.list.Get(d.Instances, id) })
	return inst, err
}

// ModelOwner returns the instance that serves the model name.
func (s *Store[I]) ModelOwner(name string) (owner I, ok bool) {
	if name == "" {
		return owner, false
	}
	s.f.View(func(d *file[I]) {
		if i := slices.IndexFunc(d.Instances, func(inst I) bool { return s.serves(inst, name) }); i >= 0 {
			owner, ok = s.kind.Clone(d.Instances[i]), true
		}
	})
	return owner, ok
}

func (s *Store[I]) serves(inst I, name string) bool {
	return slices.Contains(s.kind.Of(&inst).Models, name)
}

// Add stores a new instance; its ID must be free. An empty APIKey gets a
// new random key.
func (s *Store[I]) Add(inst I) (I, error) {
	var none I
	key := s.kind.Of(&inst).APIKey
	*key = cmp.Or(*key, newAPIKey())
	err := s.f.Update(func(d *file[I]) error {
		if err := s.checkNewID(d.Instances, s.kind.id(inst)); err != nil {
			return err
		}
		if err := s.check(d.Instances, "", inst); err != nil {
			return err
		}
		return s.list.Add(&d.Instances, inst)
	})
	if err != nil {
		return none, err
	}
	return s.kind.Clone(inst), nil
}

// Update replaces the stored instance with the same ID. The stored API
// key is kept when inst has none.
func (s *Store[I]) Update(inst I) (I, error) {
	return s.Rename(s.kind.id(inst), inst)
}

// Rename updates the stored instance oldID, whose ID becomes that of inst.
// It keeps its place in the list, and its API key when inst has none. When
// the file cannot be written, the instance stays as it was.
func (s *Store[I]) Rename(oldID string, inst I) (I, error) {
	var none I
	var was *I
	id := s.kind.id(inst)
	err := s.f.Update(func(d *file[I]) error {
		i := s.list.Index(d.Instances, oldID)
		if i < 0 {
			return s.list.NotFoundErr(oldID)
		}
		if id != oldID {
			if err := s.checkNewID(d.Instances, id); err != nil {
				return err
			}
		}
		if err := s.check(d.Instances, oldID, inst); err != nil {
			return err
		}
		old := d.Instances[i]
		key := s.kind.Of(&inst).APIKey
		*key = cmp.Or(*key, *s.kind.Of(&old).APIKey, newAPIKey())
		was = &old
		d.Instances[i] = s.kind.Clone(inst)
		return nil
	})
	if err != nil && was != nil {
		// The change is in memory although the save failed.
		s.f.Fix(func(d *file[I]) {
			if i := s.list.Index(d.Instances, id); i >= 0 {
				d.Instances[i] = *was
			}
		})
	}
	if err != nil {
		return none, err
	}
	return s.kind.Clone(inst), nil
}

// Delete removes an instance. Its folder is the caller's to delete.
func (s *Store[I]) Delete(id string) error {
	return s.f.Update(func(d *file[I]) error { return s.list.Delete(&d.Instances, id) })
}

// checkNewID refuses an ID that a new or a renamed instance may not get.
func (s *Store[I]) checkNewID(instances []I, id string) error {
	if s.list.Index(instances, id) >= 0 {
		return s.list.TakenErr(id)
	}
	if s.kind.CheckNewID != nil {
		return s.kind.CheckNewID(id)
	}
	return nil
}

// check refuses an instance that is not valid, or that has a model name
// that an instance other than skipID serves. Clashes with other kinds of
// models are the API's to check: the store does not know them.
func (s *Store[I]) check(instances []I, skipID string, inst I) error {
	if err := s.kind.Validate(inst); err != nil {
		return err
	}
	for _, other := range instances {
		if s.kind.id(other) == skipID {
			continue
		}
		for _, name := range s.kind.Of(&inst).Models {
			if s.serves(other, name) {
				return fmt.Errorf("model name %q is already served by %s instance %q", name, s.kind.Engine, s.kind.id(other))
			}
		}
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[a-z0-9._-]+$`)

// ValidateID checks an instance name. It is also the name of a folder,
// which a delete or a rename removes.
func ValidateID(id string) error {
	if !idPattern.MatchString(id) {
		return fmt.Errorf("instance name %q may only have lowercase letters, digits, '.', '_' and '-'", id)
	}
	if id == "." || id == ".." {
		return fmt.Errorf("instance name %q needs a letter or a digit", id)
	}
	return nil
}

// ValidateSettings checks the settings that the instances of each engine
// have.
func ValidateSettings(port, idleStopMin int, image string) error {
	switch {
	case port < 0 || port > 65535:
		return fmt.Errorf("port %d is not a port number", port)
	case idleStopMin < 0:
		return errors.New("idle stop must be 0 (off) or more minutes")
	case strings.TrimSpace(image) == "":
		return errors.New("choose an image")
	}
	return nil
}

// newAPIKey returns 32 random bytes as base64url.
func newAPIKey() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
