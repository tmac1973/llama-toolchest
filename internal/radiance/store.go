package radiance

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"go.yaml.in/yaml/v3"
)

// Store errors that callers check for.
var (
	ErrNotFound = instancestore.ErrNotFound
	ErrIDTaken  = instancestore.ErrIDTaken
)

// Store persists Radiance instances to <data>/config/radiance.json.
type Store = instancestore.Store[Instance]

var storeKind = instancestore.Kind[Instance]{
	Engine: "Radiance",
	Of: func(inst *Instance) instancestore.Parts {
		return instancestore.Parts{ID: inst.ID, APIKey: &inst.APIKey, Models: inst.modelNames()}
	},
	Clone:      Instance.clone,
	Validate:   Validate,
	CheckNewID: CheckNewID,
	Version:    SchemaVersion,
	Upgrade:    upgradeInstances,
}

// StorePath returns where the store lives under a data directory.
func StorePath(dataDir string) string { return storeKind.Path(dataDir) }

// Load reads the store under dataDir. A missing file is an empty store;
// a file it cannot use gives a read-only store (ReadOnlyReason).
func Load(dataDir string) *Store { return instancestore.Load(storeKind, dataDir) }

func (inst Instance) modelNames() []string {
	var names []string
	for _, m := range inst.Models {
		names = append(names, m.Name)
	}
	return names
}

// Serves reports whether one of the instance's models has the name.
func (inst Instance) Serves(name string) bool {
	return slices.Contains(inst.modelNames(), name)
}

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

// checkToolchestKeys refuses the top-level keys of an instance's YAML that
// toolchest writes itself: cards, and server but for the kernel order.
func checkToolchestKeys(top map[string]any) error {
	const refused = "instance YAML may not set %q: llama-toolchest sets it"
	if _, ok := top["cards"]; ok {
		return fmt.Errorf(refused, "cards")
	}
	v, ok := top[levelServer]
	if !ok {
		return nil
	}
	server, _ := v.(map[string]any)
	for _, k := range sortedKeys(server) {
		if k != kernelsKey {
			return fmt.Errorf(refused, levelServer+"."+k)
		}
	}
	if len(server) == 0 {
		return fmt.Errorf(refused+", but for %s", levelServer, kernelsSetting)
	}
	if len(yamlKernels(top)) == 0 {
		return fmt.Errorf("instance YAML: %s must name kernel libraries, such as libr4d,spechub", kernelsSetting)
	}
	return nil
}

// Validate checks what the store can check alone. GPUs that exist, a free
// port and free GPUs depend on the host and are the caller's, and so are
// names that other kinds of models use.
func Validate(inst Instance) error {
	if err := instancestore.ValidateID(inst.ID); err != nil {
		return err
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
	if err := instancestore.ValidateSettings(inst.Port, inst.IdleStopMin, inst.Image); err != nil {
		return err
	}
	for _, digest := range []string{inst.ImageDigest, inst.PrevImageDigest} {
		if digest != "" && !containerapi.IsDigest(digest) {
			return fmt.Errorf("image digest %q is not sha256 and 64 digits", digest)
		}
	}
	top, err := parseYAMLMap(inst.ExtraYAML)
	if err != nil {
		return fmt.Errorf("instance YAML: %w", err)
	}
	if err := checkToolchestKeys(top); err != nil {
		return err
	}
	if err := validateEnv(inst.Env); err != nil {
		return err
	}
	for _, name := range []string{inst.Plugins, inst.PrevPlugins} {
		if name != "" && !ValidPluginSetName(name) {
			return fmt.Errorf("plugin set %q is not the name of a folder in %s", name, models.RadPluginsDirName)
		}
	}
	if inst.Plugins != "" && inst.hasEnv(homeEnv) {
		return fmt.Errorf("choose a plugin set or set %s in the environment, not both", homeEnv)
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
		if m.TP < 1 {
			return fmt.Errorf("model %s: TP must be at least 1", m.Name)
		}
		if n := len(inst.GPUs); m.TP > n {
			return fmt.Errorf("model %s: TP %d needs %d GPUs, but the instance has %d. Choose more GPUs or a smaller TP", m.Name, m.TP, m.TP, n)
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
