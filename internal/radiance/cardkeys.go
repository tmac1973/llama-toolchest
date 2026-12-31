package radiance

import (
	_ "embed"
	"regexp"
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

// parseHelp reads the key list out of `radiance --help`: the server,
// memory and scheduler sections list their keys two spaces in, the
// models section four spaces in (under its NAME line).
func parseHelp(text string) map[string]keyInfo {
	out := map[string]keyInfo{}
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
		if old, ok := out[m[1]]; ok && old.Level == levelModel {
			continue
		}
		out[m[1]] = keyInfo{Level: level, Value: m[2]}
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
	whyInstance   = "an instance setting: add it to the instance YAML if you want it"
	whyPath       = "a path on the card author's machine"
	whyOutput     = "a file that Radiance writes, on the card author's machine"
	whyNeedsSave  = "it works only with prefix-cache-save"
	whyNeedsLora  = "it works only with the card author's lora or lora-dir"
	whyOtherModel = "it works only with another model of the card author's config"
	whyTest       = "a test or debug setting"
	whyUnknown    = "not a key in Radiance " + helpVersion
)

// placeKey says where a card's key goes: "" for the model entry, or why
// it is left out.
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
	case info.Level == levelServer:
		return whyToolchest
	case info.Level == levelMemory, info.Level == levelScheduler:
		return whyInstance
	case pathValues[info.Value]:
		return whyPath
	}
	return ""
}
