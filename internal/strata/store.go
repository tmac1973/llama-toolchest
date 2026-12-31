package strata

import (
	"errors"
	"fmt"
	"path"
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

// Store persists Strata instances to <data>/config/strata.json.
type Store = instancestore.Store[Instance]

var storeKind = instancestore.Kind[Instance]{
	Engine: "Strata",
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

// ModelNames are the names that clients send: one.
func (inst Instance) ModelNames() []string { return []string{inst.Model.Name} }

// Serves reports whether the instance's model has the name.
func (inst Instance) Serves(name string) bool { return name != "" && inst.Model.Name == name }

// Parallel is how many requests the model answers at once.
func (inst Instance) Parallel() int { return max(1, inst.Model.Parallel) }

// Validate checks what the store can check alone. GPUs that exist, are
// free and use the same image, a free port, and names that other kinds of models use depend on the
// host and are the caller's. Settings that only Strata knows are checked by
// Strata itself.
func Validate(inst Instance) error {
	if err := instancestore.ValidateID(inst.ID); err != nil {
		return err
	}
	if err := validateGPUs(inst); err != nil {
		return err
	}
	if err := instancestore.ValidateSettings(inst.Port, inst.IdleStopMin, inst.Image); err != nil {
		return err
	}
	if !endpoints.ValidModelName(inst.Model.Name) {
		return fmt.Errorf("model name %q may not be empty or have spaces or commas", inst.Model.Name)
	}
	if err := validateModel(inst.Model); err != nil {
		return fmt.Errorf("model %s: %w", inst.Model.Name, err)
	}
	if _, err := SplitSetupArgs(inst.SetupArgs); err != nil {
		return fmt.Errorf("setup options: %w", err)
	}
	if err := checkEnv(inst.Env); err != nil {
		return fmt.Errorf("variables: %w", err)
	}
	return nil
}

func validateGPUs(inst Instance) error {
	switch {
	case len(inst.GPUs) == 0:
		return errors.New("choose a GPU")
	case len(inst.GPUs) > MaxGPUs:
		return fmt.Errorf("choose %d GPUs at most", MaxGPUs)
	}
	for i, gpu := range inst.GPUs {
		if gpu < 0 {
			return fmt.Errorf("GPU %d does not exist", gpu)
		}
		if slices.Contains(inst.GPUs[:i], gpu) {
			return fmt.Errorf("GPU %d is in the list twice", gpu)
		}
	}
	// Strata's setup accepts more, but some engines then end at the start.
	if len(inst.GPUs) > 1 && inst.Parallel() > 1 {
		return errors.New("a model on several GPUs answers one request at a time, so set the requests at the same time to 1")
	}
	return nil
}

func validateModel(m Model) error {
	if err := validateFiles(m.Files); err != nil {
		return err
	}
	switch {
	case m.Family == "" || m.Build == "":
		return errors.New("Strata's name for the model is missing")
	case m.Context < 0:
		return errors.New("the context may not be negative")
	case m.Parallel < 0 || m.Parallel > MaxParallel:
		return fmt.Errorf("requests at once must be 1 to %d", MaxParallel)
	case m.Vision != VisionGPU && m.Vision != VisionCPU && m.Vision != VisionOff:
		return fmt.Errorf("image input %q must be %s, %s or %s", m.Vision, VisionGPU, VisionCPU, VisionOff)
	case strings.HasPrefix(m.KV, "-") || strings.ContainsFunc(m.KV, func(r rune) bool { return r <= ' ' || r == ',' }):
		return fmt.Errorf("KV cache format %q must be one word", m.KV)
	}
	return nil
}

// isFileName reports whether a name is one that stays in its folder.
func isFileName(name string) bool {
	return name == path.Base(name) && filepath.IsLocal(name) && name != "." && !strings.HasPrefix(name, "-") && !strings.ContainsAny(name, "\\\x00\n")
}

func validateFiles(files []File) error {
	if len(files) == 0 || files[0].Role != RoleModel {
		return errors.New("choose a model file")
	}
	for _, f := range files {
		switch {
		case !filepath.IsLocal(filepath.FromSlash(f.Path)) || path.Clean(f.Path) != f.Path || f.Path == ".":
			return fmt.Errorf("file %q is not a path inside the models folder", f.Path)
		case !slices.Contains(roles, f.Role):
			return fmt.Errorf("file %s has the unknown role %q", f.Path, f.Role)
		case f.Name != "" && !isFileName(f.Name):
			return fmt.Errorf("file %s has the name %q for Strata, which is not a file name", f.Path, f.Name)
		}
	}
	return checkLinkNames(files, linkName)
}
