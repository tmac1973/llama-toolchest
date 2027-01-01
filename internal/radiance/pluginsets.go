package radiance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// stockHome is the folder of the Radiance image's own plugins, which the
// image compiles in.
const stockHome = "/opt/radiance/share/radiance"

// pluginDirs are the folders of a plugin set that Radiance looks in.
var pluginDirs = []string{"kernels", "architectures", "quantizers"}

var pluginSetName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// PluginSet is a folder of Radiance plugins in <models>/rad-plugins/.
type PluginSet struct {
	// Name is the folder's name.
	Name string
	// RadianceVersion and Build are those of a radiance-ktq build, which
	// its name gives; "" for every other set.
	RadianceVersion, Build string
	SizeBytes              int64
}

// Label is the set's name in the UI.
func (s PluginSet) Label() string { return PluginSetLabel(s.Name) }

// PluginSetLabel is the name of a set in the UI, also of one that is not
// on the disk: "radiance-ktq r0.7.19 (Radiance 2.14.0)", or the folder's
// name.
func PluginSetLabel(name string) string {
	if b, ok := KTQSetBuild(name); ok {
		return fmt.Sprintf("radiance-ktq %s (Radiance %s)", b.Build, b.RadianceVersion)
	}
	return name
}

// ValidPluginSetName reports whether name can be a set's: one folder, so
// never a path.
func ValidPluginSetName(name string) bool { return pluginSetName.MatchString(name) }

// PluginSetDir is the folder of a set.
func PluginSetDir(modelsDir, name string) string {
	return filepath.Join(modelsDir, models.RadPluginsDirName, name)
}

// ListPluginSets finds the sets on the disk, sorted by name: the folders
// in <modelsDir>/rad-plugins/ with at least one plugin.
func ListPluginSets(modelsDir string) []PluginSet {
	entries, _ := os.ReadDir(filepath.Join(modelsDir, models.RadPluginsDirName)) // sorted
	var out []PluginSet
	for _, e := range entries {
		dir := PluginSetDir(modelsDir, e.Name())
		if !e.IsDir() || !HasPluginSet(modelsDir, e.Name()) {
			continue
		}
		s := PluginSet{Name: e.Name(), SizeBytes: dirSize(dir)}
		if b, ok := KTQSetBuild(s.Name); ok {
			s.RadianceVersion, s.Build = b.RadianceVersion, b.Build
		}
		out = append(out, s)
	}
	return out
}

// HasPluginSet reports whether a set is on the disk, with a plugin in it.
func HasPluginSet(modelsDir, name string) bool {
	return ValidPluginSetName(name) && len(pluginFiles(PluginSetDir(modelsDir, name))) > 0
}

// pluginFiles lists the plugins of the set in dir.
func pluginFiles(dir string) []string {
	var out []string
	for _, kind := range pluginDirs {
		entries, _ := os.ReadDir(filepath.Join(dir, kind))
		for _, e := range entries {
			if !e.IsDir() && filepath.Ext(e.Name()) == ".so" {
				out = append(out, filepath.Join(dir, kind, e.Name()))
			}
		}
	}
	return out
}

// pluginSetState is a text that changes when the plugins of a set do; ""
// for no set.
func pluginSetState(modelsDir, name string) string {
	if name == "" {
		return ""
	}
	var b strings.Builder
	for _, f := range pluginFiles(PluginSetDir(modelsDir, name)) {
		if info, err := os.Stat(f); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", f, info.Size(), info.ModTime().UnixNano())
		}
	}
	return b.String()
}

// CheckPluginSet refuses an instance whose plugin set Radiance cannot
// find. Radiance itself skips a folder that is not there, and its error
// is then about the model. It is nil for an instance without a set.
func CheckPluginSet(modelsDir string, inst Instance) error {
	switch {
	case inst.Plugins == "":
		return nil
	case strings.Contains(modelsDir, ":"):
		return errors.New("The models folder's path has a colon, so Radiance cannot find plugin sets in it.")
	case !HasPluginSet(modelsDir, inst.Plugins):
		return fmt.Errorf("The plugin set %s is not in %s. Choose another one, or put it back.",
			inst.Plugins, filepath.Join(modelsDir, models.RadPluginsDirName))
	}
	return nil
}

// environment is the instance's extra environment for its containers: its
// Env, and the folders of its plugin set and of the image as Radiance's
// search path. The first folder that has a plugin wins.
func (inst Instance) environment(modelsDir string) []string {
	if inst.Plugins == "" {
		return inst.Env
	}
	return append(slices.Clone(inst.Env), homeEnv+"="+PluginSetDir(modelsDir, inst.Plugins)+":"+stockHome)
}

// UsesPluginSet reports whether the instance loads plugins of a set:
// Plugins names it, or a RADIANCE_HOME in Env has its folder or one in it.
func (inst Instance) UsesPluginSet(modelsDir, name string) bool {
	if inst.Plugins == name {
		return true
	}
	dir := PluginSetDir(modelsDir, name)
	for _, kv := range inst.Env {
		home, ok := strings.CutPrefix(kv, homeEnv+"=")
		if ok && slices.ContainsFunc(strings.Split(home, ":"), func(p string) bool { return within(filepath.Clean(p), dir) }) {
			return true
		}
	}
	return false
}

// hasEnv reports whether the instance's Env sets a variable.
func (inst Instance) hasEnv(name string) bool {
	return slices.ContainsFunc(inst.Env, func(kv string) bool { return strings.HasPrefix(kv, name+"=") })
}

// envValue is the value of a variable in a list of NAME=value, "" when it is
// not there.
func envValue(env []string, name string) string {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, name+"="); ok {
			return v
		}
	}
	return ""
}
