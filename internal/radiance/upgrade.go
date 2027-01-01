package radiance

import (
	"fmt"
	"log/slog"
	"slices"
)

// SchemaVersion is the radiance.json format this build writes. In version 1
// a model could come from a list of curated models in toolchest, which put
// settings for the whole instance into the config file without showing them.
// Version 2 has them in the instance's YAML.
const SchemaVersion = 2

// GLM-5.3-Flash was the only curated model with such settings. It loads in
// about four minutes, and its own kernels must come before libr4d, whose
// bf16 attention kernels would also match its int8 latent cache.
const (
	curatedGLM     = "glm-5.3-flash"
	curatedGLMFile = "animusnull--glm-5.3-flash-iqr-v4/glm53-flash-iqr-v4.rad"
	curatedGLMYAML = "scheduler:\n  load-timeout: 1800s\nserver:\n  kernels: glm,libr4d,libavx,libref\n"
)

// upgradeInstances changes the instances of a version 1 file to version 2.
// Each one keeps the config file it had, so a running container stays.
func upgradeInstances(from int, instances []Instance) error {
	if from != 1 {
		return fmt.Errorf("unknown schema version %d", from)
	}
	for i := range instances {
		inst := &instances[i]
		// Version 1 went by the file too, for a model picked by hand.
		if slices.ContainsFunc(inst.Models, func(m ModelEntry) bool {
			return m.LegacyStarter == curatedGLM || m.File == curatedGLMFile
		}) {
			// No environment: the list won over RADIANCE_KERNELS.
			merged, _, _, err := MergeInstanceYAML(inst.ExtraYAML, nil, curatedGLMYAML)
			if err != nil {
				slog.Warn("the settings of GLM-5.3-Flash were not added to the Instance YAML of a Radiance instance; add them by hand",
					"instance", inst.ID, "settings", curatedGLMYAML, "error", err)
			} else {
				inst.ExtraYAML = merged
			}
		}
		inst.DropLegacy()
	}
	return nil
}

// DropLegacy empties the fields that only a version 1 file has.
func (inst *Instance) DropLegacy() {
	for i := range inst.Models {
		inst.Models[i].LegacyStarter = ""
	}
}
