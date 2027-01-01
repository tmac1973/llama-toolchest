package radiance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
)

const (
	// pluginsTimeout bounds a `rad-info --plugins` run, which takes half a
	// second.
	pluginsTimeout = 60 * time.Second
	// homeEnv names the folders Radiance looks for plugins in.
	homeEnv = "RADIANCE_HOME"
	// kernelsEnv names the kernel libraries to load, in order. server.kernels
	// in the config wins over it.
	kernelsEnv = "RADIANCE_KERNELS"
	// kernelsKind is the Kind of a kernel library.
	kernelsKind = "kernels"
	// unquantised is how rad-info shows a model with no quantisation.
	unquantised = "(unquantised)"
	// fp8Quant is the quantisation that Radiance can also give to another
	// plugin of the family than the one that names it.
	fp8Quant = "fp8_e4m3"
)

// ktqQuants are the quantisations that the radiance-ktq plugin set reads.
// A HEPH file has the quantisation "ktq" too.
var ktqQuants = []string{"ktq", "exl3"}

// Plugin is a row of `rad-info --plugins`.
type Plugin struct {
	Name, Version string
	// Kind is "kernels", "architecture" or "quantizers".
	Kind string
	Path string
	// Serves is what an architecture plugin can load.
	Serves []RadNeed
	// Quantizers are the names a quantizer plugin has.
	Quantizers []string
}

// PluginTable is what `rad-info --plugins` prints.
type PluginTable struct {
	// Home is the folders searched, separated by colons.
	Home    string
	Plugins []Plugin
	// Errors are the error lines. Radiance loads all of the plugins or
	// none: with an error about one, there is no table.
	Errors []string
}

// ParsePlugins reads the output of `rad-info --plugins`:
//
//	plugins on /opt/radiance/share/radiance
//	  30 hyv3             0.2.0    architecture  hyv3 @ (unquantised), hyv3 @ fp8
//	     /opt/radiance/share/radiance/architectures/hyv3.so
//	  75 libquant         0.2.0    quantizers    rtn gptq awq
//
// ok is false when it has no table, or one whose architecture rows do not
// say what they serve.
func ParsePlugins(lines []string) (t PluginTable, ok bool) {
	known := true
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if text, isErr := errorLine(line); isErr {
			t.Errors = append(t.Errors, text)
			continue
		}
		if home, found := strings.CutPrefix(line, "plugins on "); found {
			t.Home, ok = home, true
			continue
		}
		if strings.HasPrefix(line, "/") && len(t.Plugins) > 0 {
			t.Plugins[len(t.Plugins)-1].Path = line
			continue
		}
		f := strings.Fields(line)
		if len(f) < 4 || strings.Trim(f[0], "0123456789") != "" {
			continue
		}
		p := Plugin{Name: f[1], Version: f[2], Kind: f[3]}
		switch p.Kind {
		case "architecture":
			for item := range strings.SplitSeq(strings.Join(f[4:], " "), ",") {
				arch, quant, pair := strings.Cut(item, "@")
				if !pair {
					known = known && strings.TrimSpace(item) == ""
					continue
				}
				n := RadNeed{Arch: strings.TrimSpace(arch), Quant: strings.TrimSpace(quant)}
				if n.Quant == unquantised {
					n.Quant = ""
				}
				p.Serves = append(p.Serves, n)
			}
		case "quantizers":
			p.Quantizers = f[4:]
		case kernelsKind:
		default:
			continue
		}
		t.Plugins = append(t.Plugins, p)
	}
	return t, ok && known
}

// Serves reports whether a plugin loads exactly what n needs, which is
// how Radiance picks the plugin of a .rad file (pick_arch in its
// core/build/startup.cpp).
func (t PluginTable) Serves(n RadNeed) bool {
	return slices.Contains(t.serving(n.Arch), n)
}

// serving lists what the plugins load of an architecture.
func (t PluginTable) serving(arch string) []RadNeed {
	var out []RadNeed
	for _, p := range t.Plugins {
		for _, n := range p.Serves {
			if n.Arch == arch && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// errNoPluginTable is PluginTable's error for an image whose rad-info does
// not list its plugins.
var errNoPluginTable = errors.New("the image does not list its plugins")

// PluginTable lists the plugins that Radiance finds with an instance's
// image, plugin set and environment. It runs `rad-info --plugins` in a
// throwaway container without GPUs or a network. The image must be there.
//
// The table is kept for an image and a set, until the set's files change.
// It is not kept with a RADIANCE_HOME of the user's: the files there can
// change without a sign. With errNoPluginTable, Errors of the table
// returned can say why.
func (m *Manager) PluginTable(ctx context.Context, inst Instance, p Placement) (PluginTable, error) {
	img, err := m.eng.InspectImage(ctx, inst.Image)
	if err != nil {
		return PluginTable{}, err
	}
	sum := sha256.Sum256([]byte(img.ID + "\x00" + EnvHash(inst.environment(p.ModelsDir)) + "\x00" + pluginSetState(p.ModelsDir, inst.Plugins)))
	key := hex.EncodeToString(sum[:])
	// One run at a time: two of them would remove each other's container.
	turn := m.pluginTurns.GetOrSet(key, func() chan struct{} { return make(chan struct{}, 1) })
	select {
	case turn <- struct{}{}:
		defer func() { <-turn }()
	case <-ctx.Done():
		return PluginTable{}, ctx.Err()
	}
	keep := !inst.hasEnv(homeEnv)
	r, found := pluginRead{}, false
	if keep {
		r, found = m.pluginTables.Get(key)
	}
	if !found {
		lines, err := m.runRadInfo(ctx, inst, p, key)
		if err != nil {
			return PluginTable{}, err
		}
		r.table, r.ok = ParsePlugins(lines)
		if keep {
			m.pluginTables.Set(key, r)
		}
	}
	if !r.ok {
		return r.table, errNoPluginTable
	}
	return r.table, nil
}

// pluginRead is what ParsePlugins returned.
type pluginRead struct {
	table PluginTable
	ok    bool
}

func (m *Manager) runRadInfo(ctx context.Context, inst Instance, p Placement, key string) ([]string, error) {
	// Not the instance's own mounts: they need its config folder, which a
	// new instance does not have yet.
	mount, err := p.MountAt(p.ModelsDir, p.ModelsDir, true)
	if err != nil {
		return nil, err
	}
	secOpts, err := p.securityOpts(Instance{})
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, pluginsTimeout)
	defer cancel()
	code, lines, err := containerrun.RunToEnd(ctx, m.eng, containerapi.CreateSpec{
		Name:        "llama-toolchest-plugins-radiance-" + key[:12],
		Image:       inst.Image,
		Entrypoint:  []string{"rad-info"},
		Cmd:         []string{"--plugins"},
		Env:         slices.Clone(inst.environment(p.ModelsDir)),
		Labels:      map[string]string{LabelCheck: "plugins"},
		Init:        true,
		NetworkMode: "none",
		SecurityOpt: secOpts,
		Mounts:      []containerapi.Mount{mount},
	})
	if err != nil && (code < 0 || !errors.Is(err, containerrun.ErrNotRemoved)) {
		return nil, err // the output is not complete
	}
	return lines, nil
}

// PluginProblems says why Radiance's plugins cannot load an instance's
// models, one text for each problem: a plugin set that is not there,
// plugins that Radiance refuses, and models that no plugin loads. The
// image must be there.
//
// It gives nothing about what it cannot be sure of: an image that does
// not list its plugins, a file whose need is not known (ModelNeed), and
// fp8 files, for which the list does not show all that Radiance does.
func (m *Manager) PluginProblems(ctx context.Context, inst Instance, p Placement) []string {
	if err := CheckPluginSet(p.ModelsDir, inst); err != nil {
		return []string{err.Error()}
	}
	t, err := m.PluginTable(ctx, inst, p)
	if errors.Is(err, errNoPluginTable) {
		if refused := refusedPlugins(t.Errors); refused != "" {
			return []string{refused}
		}
	}
	if err != nil {
		slog.Info("the plugins of a Radiance image are not checked", "instance", inst.ID, "image", inst.Image, "reason", err)
		return nil
	}
	where := inst.Image
	if inst.Plugins != "" {
		where += " or of " + PluginSetLabel(inst.Plugins)
	}
	var out []string
	for _, e := range inst.Models {
		n, ok := ModelNeed(p.ModelsDir, e.File)
		if !ok || n.Quant == fp8Quant || t.Serves(n) {
			continue
		}
		text := fmt.Sprintf("No plugin of %s can load %s: it needs one for %s.", where, e.Name, n)
		if have := t.serving(n.Arch); len(have) > 0 {
			names := make([]string, len(have))
			for i, h := range have {
				names[i] = h.String()
			}
			text += " There are plugins for " + strings.Join(names, ", ") + "."
		}
		if _, ktq := KTQSetBuild(inst.Plugins); !ktq && n.PluginSet() == KTQName {
			text += " The radiance-ktq plugin set has plugins for this format. Choose or download it under Plugins."
		}
		out = append(out, text)
	}
	return out
}

// KernelNotes says what is wrong with the kernel order that the user set in
// the instance's YAML or as RADIANCE_KERNELS. Radiance loads only the
// libraries in the list, and a name it does not find is only a line in its
// log. So these are notes, not errors. The image must be there.
func (m *Manager) KernelNotes(ctx context.Context, inst Instance, p Placement) []string {
	top, err := parseYAMLMap(inst.ExtraYAML)
	if err != nil || CheckPluginSet(p.ModelsDir, inst) != nil {
		return nil
	}
	names := yamlKernels(top)
	if names == nil && inst.ConfigKernels() == "" {
		names = kernelNames(envValue(inst.Env, kernelsEnv))
	}
	if names == nil {
		return nil
	}
	// With the variable, rad-info does not list the libraries it leaves out.
	inst.Env = slices.DeleteFunc(slices.Clone(inst.Env), func(kv string) bool { return strings.HasPrefix(kv, kernelsEnv+"=") })
	t, err := m.PluginTable(ctx, inst, p)
	if err != nil {
		slog.Info("the kernel order of a Radiance instance is not checked", "instance", inst.ID, "image", inst.Image, "reason", err)
		return nil
	}
	var unknown, ofSet []string
	for _, name := range names {
		if !slices.ContainsFunc(t.Plugins, func(l Plugin) bool { return l.isKernels(name) }) {
			unknown = append(unknown, name)
		}
	}
	setNamed := false
	if inst.Plugins != "" {
		for _, l := range t.Plugins {
			if l.Kind == kernelsKind && within(l.Path, PluginSetDir(p.ModelsDir, inst.Plugins)) {
				ofSet = append(ofSet, l.Name)
				setNamed = setNamed || slices.ContainsFunc(names, l.isKernels)
			}
		}
	}
	var out []string
	if len(unknown) > 0 {
		where, them := "This image does not", "it"
		if inst.Plugins != "" {
			where = "This image and its plugin set do not"
		}
		if len(unknown) > 1 {
			them = "them"
		}
		out = append(out, fmt.Sprintf("The kernel order names %s. %s have %s.", strings.Join(unknown, ", "), where, them))
	}
	if len(ofSet) > 0 && !setNamed {
		out = append(out, fmt.Sprintf("The kernel order leaves out the libraries of the plugin set: %s. Add them to the list, or remove the list.", strings.Join(ofSet, ", ")))
	}
	return out
}

// isKernels reports whether a name in a kernel order is this library, as
// Radiance's loader does (core/plugin/loader.cpp): by the library's own name,
// or by its file, for which libr4d, r4d, libr4d.so and a path to it are one.
func (l Plugin) isKernels(name string) bool {
	return l.Kind == kernelsKind && (name == l.Name || libraryStem(name) == libraryStem(l.Path))
}

// libraryStem is a library's file name without its folder, lib and .so.
func libraryStem(file string) string {
	stem := strings.TrimSuffix(path.Base(file), ".so")
	if short := strings.TrimPrefix(stem, "lib"); short != "" {
		return short
	}
	return stem
}

// refusedPlugins is the text about plugins that Radiance refuses, from the
// errors of a rad-info that printed no table; "" when none is about a
// plugin.
func refusedPlugins(errs []string) string {
	const show = 3
	errs = slices.DeleteFunc(slices.Clone(errs), func(l string) bool { return !strings.Contains(l, "plugin") })
	if len(errs) == 0 {
		return ""
	}
	text := "Radiance refused the plugins: " + strings.Join(errs[:min(show, len(errs))], "; ")
	if n := len(errs) - show; n > 0 {
		text += fmt.Sprintf("; and %d more", n)
	}
	text += "."
	if strings.Contains(text, "ABI version") {
		text += " A plugin works only with the Radiance release it was built for."
	}
	return text
}

// CheckPlugins returns PluginProblems as one error, nil without any.
func (m *Manager) CheckPlugins(ctx context.Context, inst Instance, p Placement) error {
	if problems := m.PluginProblems(ctx, inst, p); len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}
