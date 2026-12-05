package forks

// SuggestPreset returns the set's preset for GPUs of the given total
// memory: the first one, from the largest card down, that the smallest of
// the GPUs can hold, as the fork sizes for the smallest GPU in use. When
// none fits, or the memory is unknown (0), it is the smallest preset; ""
// for a set without presets.
func SuggestPreset(set SetSpec, gpuTotalMiB []int) string {
	if len(set.Presets) == 0 {
		return ""
	}
	smallest := 0
	for i, mib := range gpuTotalMiB {
		if i == 0 || mib < smallest {
			smallest = mib
		}
	}
	if smallest > 0 {
		for _, p := range set.Presets {
			if p.MinVRAMMiB <= smallest {
				return p.Name
			}
		}
	}
	return set.Presets[len(set.Presets)-1].Name
}

// PresetArg is the --preset value of an instance: the preset, or its
// headless variant. "" when the instance has no preset.
func PresetArg(inst Instance) string {
	if inst.Preset == "" {
		return ""
	}
	if inst.Headless {
		return inst.Preset + "-headless"
	}
	return inst.Preset
}
