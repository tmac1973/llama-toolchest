package forks

import (
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// deviceEnvVar is the variable that limits a fork instance to its GPUs,
// by build profile backend.
var deviceEnvVar = map[string]string{
	"rocm": "HIP_VISIBLE_DEVICES",
	"cuda": "CUDA_VISIBLE_DEVICES",
}

// Args returns llama-server's arguments for an instance: where to listen,
// on every address like the router and the generation backends, so its
// built-in web UI is reachable on the instance port; the model's files,
// its options and draft types, refusal removal when the instance has it
// on, the card preset, then the instance's extra arguments, so a later
// copy of an option wins.
func Args(m Model, inst Instance) []string {
	args := []string{
		"--host", "0.0.0.0",
		"--port", strconv.Itoa(inst.Port),
		"-m", m.Path,
	}
	if m.DraftPath != "" {
		args = append(args, "-md", m.DraftPath)
	}
	if m.MmprojPath != "" {
		args = append(args, "--mmproj", m.MmprojPath)
	}
	if m.PLEPath != "" {
		args = append(args, "--ple", m.PLEPath)
	}
	args = append(args, m.Args...)
	if t := specTypes(m, inst); t != "" {
		args = append(args, "--spec-type", t)
	}
	if inst.Decensor {
		// Bare --decensor makes the model's map once and keeps it.
		args = append(args, "--decensor")
		if m.DecensorDir != "" {
			args = append(args, "--decensor-dir", m.DecensorDir)
		}
	}
	if p := PresetArg(inst); p != "" {
		args = append(args, "--preset", p)
	}
	return append(args, inst.ExtraArgs...)
}

// specTypes is the --spec-type value for an instance: the set's, or its
// value for two GPUs. It is "" when the instance's extra arguments have
// their own --spec-type, which would otherwise add to the set's.
func specTypes(m Model, inst Instance) string {
	for _, a := range inst.ExtraArgs {
		if name, _, _ := strings.Cut(a, "="); name == "--spec-type" {
			return ""
		}
	}
	if len(inst.GPUs()) > 1 && m.PairSpecTypes != "" {
		return m.PairSpecTypes
	}
	return m.SpecTypes
}

// Env returns the NAME=value lines for an instance: the GPU selector for
// the backend, set to devices (the instance's GPUs as the backend numbers
// them, the first one first), then the model's lines, then the HRX
// runtime when the instance preloads it, then the instance's. A later
// line for the same name replaces an earlier one, so Extra environment
// wins over the HRX lines.
//
// ids are the KFD unique ids of devices, in the same order, empty when
// the monitor has none. On ROCm, when every id is present,
// ROCR_VISIBLE_DEVICES is GPU-<id> in that order and HIP_VISIBLE_DEVICES
// is 0,1,… for the same list. ROCr then shows the process only those
// cards, so HIP ordinal 0 is the first id. Older HIP does not accept
// the GPU- name. devices stay the monitor ordinals when an id is missing.
func Env(m Model, inst Instance, backend string, devices []int, ids []string) []string {
	var lines []string
	if v := deviceEnvVar[backend]; v != "" && len(devices) > 0 {
		if backend == "rocm" && len(ids) == len(devices) {
			if sel, ok := models.ROCmDeviceList(ids); ok {
				ordinals := make([]string, len(devices))
				for i := range devices {
					ordinals[i] = strconv.Itoa(i)
				}
				lines = append(lines, v+"="+strings.Join(ordinals, ","), "ROCR_VISIBLE_DEVICES="+sel)
			}
		}
		if len(lines) == 0 {
			ids := make([]string, len(devices))
			for i, d := range devices {
				ids[i] = strconv.Itoa(d)
			}
			lines = append(lines, v+"="+strings.Join(ids, ","))
		}
	}
	lines = append(lines, m.Env...)
	if m.HRXLib != "" {
		lines = append(lines, "LD_PRELOAD="+m.HRXLib, "GPU_MAX_HW_QUEUES="+hrxMaxQueues)
	}
	lines = append(lines, inst.ExtraEnv...)

	var out []string
	at := map[string]int{}
	for _, line := range lines {
		name, _, _ := strings.Cut(line, "=")
		if i, ok := at[name]; ok {
			out[i] = line
			continue
		}
		at[name] = len(out)
		out = append(out, line)
	}
	return out
}
