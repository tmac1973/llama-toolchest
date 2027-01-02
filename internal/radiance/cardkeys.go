package radiance

import (
	_ "embed"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// radiance-help.txt is `radiance --help` of the release in helpVersion.
// It lists every config key Radiance takes, the level it belongs to and
// the kind of value it takes. To follow a newer release, replace the file
// with that release's output and change helpVersion. Then look at the new
// model keys: one that Radiance refuses without another part of the card
// author's setup belongs in setupKeys.
//
//go:embed radiance-help.txt
var helpText string

// helpVersion is the Radiance release radiance-help.txt comes from.
const helpVersion = "2.14.0"

// Key levels: where a key goes in a Radiance config.
const (
	levelServer    = "server"
	levelMemory    = "memory"
	levelScheduler = "scheduler"
	levelPlugins   = "plugin-options"
	levelModel     = "model"
)

// keyInfo is one config key from the help: its level and the first word
// of its value ("N", "FILE", "true|false", "MODE").
type keyInfo struct {
	Level string
	Value string
}

var (
	helpSection  = regexp.MustCompile(`^([a-z][a-z0-9-]*):`)
	helpTopKey   = regexp.MustCompile(`^  ([a-z][a-z0-9-]*):\s+(\S+)`)
	helpModelKey = regexp.MustCompile(`^    ([a-z][a-z0-9-]*):\s+(\S+)`)
)

// knownKeys are the keys of radiance-help.txt. A key that is both a
// model key and a key of another level is kept as a model key: a card's
// command line sets it for its one model.
var knownKeys = parseHelp(helpText)

// instanceKeys are the keys of radiance-help.txt by level, for the blocks
// of a config that are not a model's. Unlike knownKeys it also has the keys
// that a model can set too.
var instanceKeys = parseInstanceKeys(helpText)

func parseHelp(text string) map[string]keyInfo {
	out := map[string]keyInfo{}
	for _, k := range helpKeys(text) {
		if out[k.name].Level != levelModel {
			out[k.name] = k.keyInfo
		}
	}
	return out
}

func parseInstanceKeys(text string) map[string]map[string]bool {
	out := map[string]map[string]bool{levelServer: {}, levelMemory: {}, levelScheduler: {}}
	for _, k := range helpKeys(text) {
		if keys := out[k.Level]; keys != nil {
			keys[k.name] = true
		}
	}
	return out
}

// helpKey is one line of the help that names a key.
type helpKey struct {
	name string
	keyInfo
}

// helpKeys reads the key list out of `radiance --help`: the server,
// memory and scheduler sections list their keys two spaces in, the
// models section four spaces in (under its NAME line).
func helpKeys(text string) []helpKey {
	var out []helpKey
	section := ""
	for _, line := range strings.Split(text, "\n") {
		if m := helpSection.FindStringSubmatch(line); m != nil {
			section = m[1]
			continue
		}
		var m []string
		level := ""
		switch section {
		case "server", "memory", "scheduler":
			m, level = helpTopKey.FindStringSubmatch(line), section
		case "models":
			m, level = helpModelKey.FindStringSubmatch(line), levelModel
		}
		if m == nil {
			continue
		}
		out = append(out, helpKey{m[1], keyInfo{Level: level, Value: m[2]}})
	}
	return out
}

// keyAliases are older names of keys that Radiance still takes, by the
// key each one stands for. The help has no line of its own for them.
var keyAliases = map[string]string{"kv-resident": "kv-streaming"}

// toolchestModelKeys are model keys llama-toolchest sets or that only
// make sense in the card author's setup. balance and pool-spill belong to
// a pool.
var toolchestModelKeys = map[string]bool{
	"model": true, "model-revision": true, "aliases": true, "pool": true, "cards": true,
	"balance": true, "pool-spill": true,
}

// setupKeys are model keys that need another part of the card author's
// setup, with why they are left out. Most of them make Radiance refuse the
// whole config when that part is missing.
//
// UseRepoFiles must not take a repo file for any of them, so none has the
// reason whyPath or whyUnknown. prefix-cache-save is a file that Radiance
// writes. The others hold a number or a name: a model or an adapter with
// the name of a repo file would download, maybe a second model of many GB,
// for a setting that is not applied.
//
// The LoRA keys here can be applied: UseRepoFiles does so when it applies
// lora, and edit-lora must name one of its adapters. The loraSizeKeys are
// applied with max-loras too.
var setupKeys = map[string]string{
	"prefix-cache-save":     whyOutput,
	"prefix-cache-ttl-stop": whyNeedsSave,
	"edit-lora":             whyNeedsLora,
	"max-lora-rank":         whyNeedsLora,
	"lora-target-modules":   whyNeedsLora,
	"aligner":               whyOtherModel,
	"prefill-model":         whyOtherModel,
	"handoff-pool-mib":      whyOtherModel,
	"handoff-p2p-mib":       whyOtherModel,
	"handoff-min-tokens":    whyOtherModel,
	"handoff-mixed-quant":   whyOtherModel,
}

// pathValues are the help's value words for a path on the machine: a
// card's path is a path on its author's machine.
var pathValues = map[string]bool{"FILE": true, "DIR": true, "PATH": true, "ADAPTER": true}

// testKeyPrefixes are model keys for tests, measurements and debugging,
// not for serving.
var testKeyPrefixes = []string{"diagnose", "autodiagnose", "debug-", "kld-", "calib-", "profile-ops", "expert-stats"}

// cliOnlyFlags are flags of a radiance or docker command line that are
// not config keys: docker run's own flags, and the old single-model
// command line's served-model-name (the entry's name).
var cliOnlyFlags = map[string]bool{
	"rm": true, "device": true, "group-add": true, "ulimit": true, "security-opt": true, "network": true,
	"name": true, "init": true, "user": true, "volume": true, "env": true, "cap-add": true, "ipc": true,
	"shm-size": true, "privileged": true, "gpus": true, "restart": true, "detach": true, "publish": true,
	"entrypoint": true, "interactive": true, "tty": true, "config": true, "check": true,
	"served-model-name": true,
}

// Why a key is not applied.
const (
	whyToolchest  = "llama-toolchest sets it"
	whyMachine    = "it depends on the card author's machine"
	whyPath       = "a path on the card author's machine"
	whyOutput     = "a file that Radiance writes, on the card author's machine"
	whyNeedsSave  = "it works only with prefix-cache-save"
	whyNeedsLora  = "it works only with the card author's lora or lora-dir"
	whyOtherModel = "it works only with another model of the card author's config"
	whyTest       = "a test or debug setting"
	whyUnknown    = "not a key in Radiance " + helpVersion
	// whyForkKey is whyUnknown for a card that names an image of its own.
	whyForkKey = whyUnknown + "; Use these takes it when the instance uses the image from the card"
)

// placeKey says whether a key of a card's model or command line is used: ""
// when it is, or why it is left out. A key with an instanceLevel goes into
// the instance's YAML, any other into the model entry.
func placeKey(key string) string {
	if toolchestModelKeys[key] {
		return whyToolchest
	}
	for _, p := range testKeyPrefixes {
		if strings.HasPrefix(key, p) {
			return whyTest
		}
	}
	if why := setupKeys[key]; why != "" {
		return why
	}
	name := key
	if full := keyAliases[key]; full != "" {
		name = full
	}
	info, ok := knownKeys[name]
	switch {
	case !ok:
		return whyUnknown
	case info.Level != levelModel:
		return placeInstanceKey(info.Level, name)
	case pathValues[info.Value]:
		return whyPath
	}
	return ""
}

// Keys of the instance's YAML that toolchest has rules for.
const (
	kernelsKey     = "kernels"
	gpuHeadroomKey = "gpu-headroom-mib"
	gpuMemoryKey   = "gpu-memory-mib"
	hostMiBKey     = "host-mib"
)

// instanceLevel is the block of a config that a command line's flag belongs
// to when it is a setting of the whole instance, "" for any other flag.
func instanceLevel(key string) string {
	if level := knownKeys[key].Level; instanceKeys[level] != nil {
		return level
	}
	return ""
}

// placeInstanceKey is placeKey for a key of the server, memory or scheduler
// block. Of memory only the GPU headroom is used: the other keys are sizes
// and places of the card author's machine.
func placeInstanceKey(level, key string) string {
	switch {
	case level == levelServer && key == kernelsKey:
		return ""
	case level == levelServer:
		return whyToolchest
	case !instanceKeys[level][key]:
		return whyUnknown
	case level == levelMemory && key != gpuHeadroomKey:
		return whyMachine
	}
	return ""
}

// placePluginOption is placeKey for a value of the plugin-options block.
// The help does not list a plugin's options, so any name is used.
func placePluginOption(value any) string {
	if hasPath(value) {
		return whyPath
	}
	return ""
}

// hasPath reports whether a value is a path on a machine, or has one in it.
func hasPath(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~") || strings.HasPrefix(v, ".")
	case []any:
		return slices.ContainsFunc(v, hasPath)
	case map[string]any:
		return slices.ContainsFunc(slices.Collect(maps.Values(v)), hasPath)
	}
	return false
}
