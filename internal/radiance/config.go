package radiance

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"go.yaml.in/yaml/v3"
)

// APIKeyEnv is the environment variable that carries an instance's API
// key into its container; the config names it in server.api-key-env, so
// the key itself is never written to the file.
const APIKeyEnv = "RADIANCE_API_KEY"

// ContainerPort is the port Radiance listens on in its own container on
// a container install.
const ContainerPort = 8000

// Defaults written for every instance; the instance YAML may override
// them. They are upstream's own compose values.
const (
	// GPUHeadroomMiB is what Radiance leaves free on each GPU.
	GPUHeadroomMiB     = 160
	defaultLoadTimeout = "600s"
)

// FreeHostMiB is the host RAM that Radiance keeps free (its free-host
// floor). toolchest does not write it into the config.
const FreeHostMiB = 8 * 1024

// ConfigDir is the folder that holds an instance's config file:
// <data>/radiance/<id>. Radiance's container mounts it read-only.
func ConfigDir(dataDir, id string) string {
	return filepath.Join(dataDir, "radiance", id)
}

// RemoveConfigDir deletes an instance's config folder. The store refuses
// a name whose folder is not the instance's own, but a store file written
// before that rule, or by hand, can still have one: ".." is the data
// folder itself. So it deletes only a folder directly in <data>/radiance,
// and not one that toolchest uses for other things.
func RemoveConfigDir(dataDir, id string) error {
	dir := ConfigDir(dataDir, id)
	if filepath.Dir(dir) != filepath.Join(dataDir, "radiance") || filepath.Base(dir) != id || CheckNewID(id) != nil {
		return fmt.Errorf("%s is not the folder of Radiance instance %q alone, so it was not deleted", dir, id)
	}
	return os.RemoveAll(dir)
}

// ConfigPath is an instance's config file, <data>/radiance/<id>/radiance.yaml.
func ConfigPath(dataDir, id string) string {
	return filepath.Join(ConfigDir(dataDir, id), "radiance.yaml")
}

// WriteConfig builds Radiance's configuration for an instance:
//
//   - server: the address and port Radiance listens on (bind and port:
//     0.0.0.0 and 8000 in its own container, 127.0.0.1 and the instance's
//     port on a host install), and api-key-env, so the key stays out of
//     the file;
//   - cards: 0 to len(GPUs)-1, since Radiance numbers the GPUs it is
//     given from 0;
//   - server.kernels, when the instance has a kernel order (see
//     ConfigKernels);
//   - memory.gpu-headroom-mib and scheduler.load-timeout defaults; no
//     headroom when the instance YAML sets memory.gpu-memory-mib, since
//     Radiance refuses the two together;
//   - the InstanceYAML of each curated model the instance serves (see
//     curatedNeeds);
//   - the instance YAML merged in at the top level (it wins over the
//     defaults; of server and cards it may set only server.kernels, see
//     Validate);
//   - one entry per model under models: its file under
//     <modelsDir>/rad/, tp and max-model-len, then the entry's YAML
//     merged in. The model path is always toolchest's.
//
// The output is stable: the same instance always gives the same bytes,
// so a hash of it can tell whether a running container has the current
// config.
func WriteConfig(inst Instance, bind string, port int, modelsDir string) ([]byte, error) {
	cfg := map[string]any{
		"memory":    map[string]any{"gpu-headroom-mib": GPUHeadroomMiB},
		"scheduler": map[string]any{"load-timeout": defaultLoadTimeout},
	}
	needs, _ := curatedNeeds(inst)
	for _, text := range needs {
		need, err := parseYAMLMap(text)
		if err != nil {
			return nil, fmt.Errorf("curated model YAML: %w", err)
		}
		mergeMaps(cfg, need)
	}
	top, err := parseYAMLMap(inst.ExtraYAML)
	if err != nil {
		return nil, fmt.Errorf("instance YAML: %w", err)
	}
	mergeMaps(cfg, top)
	if own, _ := top[levelMemory].(map[string]any); own[gpuMemoryKey] != nil && own[gpuHeadroomKey] == nil {
		delete(cfg[levelMemory].(map[string]any), gpuHeadroomKey)
	}
	server := map[string]any{
		"host":        bind,
		"port":        port,
		"api-key-env": APIKeyEnv,
	}
	if kernels := inst.ConfigKernels(); kernels != "" {
		server[kernelsKey] = kernels
	}
	cfg["server"] = server
	cards := make([]int, len(inst.GPUs))
	for i := range cards {
		cards[i] = i
	}
	cfg["cards"] = cards

	entries := map[string]any{}
	for _, m := range inst.Models {
		entry := map[string]any{"tp": m.TP}
		if m.MaxModelLen > 0 {
			entry["max-model-len"] = m.MaxModelLen
		}
		extra, err := parseYAMLMap(m.ExtraYAML)
		if err != nil {
			return nil, fmt.Errorf("model %s YAML: %w", m.Name, err)
		}
		mergeMaps(entry, extra)
		entry["model"] = path.Join(modelsDir, models.RadModelsDirName, m.File)
		entries[m.Name] = entry
	}
	cfg["models"] = entries

	var buf bytes.Buffer
	buf.WriteString("# Written by llama-toolchest for Radiance instance " + inst.ID + ". Changes here are\n# overwritten: edit the instance on the Server page instead.\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ConfigKernels is server.kernels in the instance's config, the kernel
// libraries in the order Radiance picks from: the list of its YAML, else the
// one of its curated models. "" leaves Radiance's own order.
func (inst Instance) ConfigKernels() string {
	if top, err := parseYAMLMap(inst.ExtraYAML); err == nil {
		if names := yamlKernels(top); len(names) > 0 {
			return strings.Join(names, ",")
		}
	}
	_, kernels := curatedNeeds(inst)
	return kernels
}

// curatedNeeds is what the instance's curated models need beyond their
// entries: each one's InstanceYAML, in model order, and the first
// Kernels set. A model counts when it was added as the curated model or
// serves its file.
func curatedNeeds(inst Instance) (yamls []string, kernels string) {
	for _, m := range inst.Models {
		for _, c := range curatedModels {
			if c.ID != m.Curated && c.Entry.File != m.File {
				continue
			}
			if c.InstanceYAML != "" && !slices.Contains(yamls, c.InstanceYAML) {
				yamls = append(yamls, c.InstanceYAML)
			}
			if kernels == "" {
				kernels = c.Kernels
			}
			break
		}
	}
	return yamls, kernels
}

// SaveConfig writes an instance's config file. It holds no secret (the
// key goes through the environment), so it is readable by all: Radiance
// runs as the image's own user.
func SaveConfig(dataDir, id string, config []byte) error {
	if err := os.MkdirAll(ConfigDir(dataDir, id), 0o755); err != nil {
		return err
	}
	return atomicfile.WriteMode(ConfigPath(dataDir, id), config, 0o644)
}

// mergeMaps merges src into dst: nested mappings merge key by key, any
// other value (lists too) replaces dst's.
func mergeMaps(dst, src map[string]any) {
	for k, v := range src {
		sv, sok := v.(map[string]any)
		dv, dok := dst[k].(map[string]any)
		if sok && dok {
			mergeMaps(dv, sv)
			continue
		}
		dst[k] = v
	}
}
