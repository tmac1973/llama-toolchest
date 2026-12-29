package basalt

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
)

// Store errors that callers check for.
var (
	ErrNotFound = instancestore.ErrNotFound
	ErrIDTaken  = instancestore.ErrIDTaken
)

// Store persists Basalt instances to <data>/config/basalt.json.
type Store = instancestore.Store[Instance]

var storeKind = instancestore.Kind[Instance]{
	Engine: "Basalt",
	Of: func(inst *Instance) instancestore.Parts {
		return instancestore.Parts{ID: inst.ID, APIKey: &inst.APIKey, Models: inst.ModelNames()}
	},
	Clone:    Instance.clone,
	Validate: Validate,
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string { return storeKind.Path(dataDir) }

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store { return instancestore.Load(storeKind, dataDir) }

// ModelNames are the names that clients send.
func (inst Instance) ModelNames() []string {
	var names []string
	for _, m := range inst.Models {
		names = append(names, m.Name)
	}
	return names
}

// Serves reports whether one of the instance's models has the name.
func (inst Instance) Serves(name string) bool {
	return slices.Contains(inst.ModelNames(), name)
}

// Validate checks what the store can check alone. A GPU that exists and
// is free, a free port, and names that other kinds of models use depend
// on the host and are the caller's. Settings that only Basalt knows are
// checked by Basalt itself.
func Validate(inst Instance) error {
	if err := instancestore.ValidateID(inst.ID); err != nil {
		return err
	}
	if inst.GPU < 0 {
		return fmt.Errorf("GPU %d does not exist", inst.GPU)
	}
	if err := instancestore.ValidateSettings(inst.Port, inst.IdleStopMin, inst.Image); err != nil {
		return err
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
