package radiance

import (
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"go.yaml.in/yaml/v3"
)

// Where serve settings come from (CardSettings.Source).
const (
	SourceCardYAML    = "the model card's YAML block"
	SourceCardCommand = "the model card's radiance command"
	SourceRepoFile    = "the repo file "
)

// CardSettings are the serve settings for one model file, read in code
// from what its publisher wrote: a YAML block or a radiance command line
// in the model card, or a serve config file in the repo. Nothing is
// guessed: a key the source does not set stays unset.
type CardSettings struct {
	// Source says where they were read (Source* constants; a repo file
	// adds its name).
	Source string
	// Quote is the block, command or file as the publisher wrote it.
	Quote string
	// Name is the model name the source serves it as; "" when that is
	// not a valid model name.
	Name string
	// TP and MaxModelLen are 0 when the source does not set them.
	TP          int
	MaxModelLen int
	// ExtraYAML are the source's other model keys, as YAML for the
	// entry's Extra YAML; "" when there are none.
	ExtraYAML string
	// InstanceYAML are the source's settings for the whole instance, as YAML
	// for the instance's YAML (see MergeInstanceYAML); "" when there are
	// none.
	InstanceYAML string
	// Skipped are the keys that are not applied, with why. Keys
	// llama-toolchest sets itself (model, host, port...) are not listed.
	Skipped []SkippedKey
	// Image is a container image the source serves the model with that
	// is not the stock Radiance image (a fork or a plugin build); "" when
	// none is named.
	Image string
	// Plugins is the plugin set that the model card mentions (CardPlugins),
	// wherever the settings come from.
	Plugins string
	// Files are the repo files the settings name, by their path in the
	// repo: a chat template, an expert profile. UseRepoFiles finds them.
	Files []string
	// keys are the model's keys as the source has them, for UseRepoFiles:
	// Skipped has their values only as text.
	keys map[string]any
}

// SkippedKey is a key of the source that is not applied.
type SkippedKey struct {
	Key, Value, Why string
}

// Empty reports whether the settings set nothing.
func (c CardSettings) Empty() bool {
	return c.TP == 0 && c.MaxModelLen == 0 && c.ExtraYAML == "" && c.InstanceYAML == ""
}

// InstanceKeys names the settings of InstanceYAML: "server.kernels".
func (c CardSettings) InstanceKeys() []string {
	top, _ := parseYAMLMap(c.InstanceYAML)
	var out []string
	for _, level := range instanceLevels {
		if block, ok := top[level]; ok {
			out = append(out, settingNames(level, block, settingDepth(level))...)
		}
	}
	return out
}

var (
	codeFence = regexp.MustCompile("(?s)```[^\n]*\n(.*?)```")
	// imageRef finds a container image whose name has "radiance" in it,
	// with a tag: stilldeadcode/radiance:2.4.1, ghcr.io/x/radiance-exl3:1.
	imageRef   = regexp.MustCompile(`(?:^|[\s"'=])((?:[a-z0-9.-]+(?::[0-9]+)?/)?[a-z0-9._-]+/[a-z0-9._-]*radiance[a-z0-9._-]*):[A-Za-z0-9._-]+`)
	lineJoin   = regexp.MustCompile(`\\\r?\n`)
	modelFlag  = regexp.MustCompile(`(^|\s)--model[\s=]`)
	serveFlags = regexp.MustCompile(`(^|\s)--(tp|max-model-len)[\s=]`)
)

// stockImage is the Radiance image llama-toolchest runs.
const stockImage = "stilldeadcode/radiance"

// CardPlugins names the plugin set that a model card mentions, "" for none.
// A card can mention one without a need for it.
func CardPlugins(card string) string {
	if strings.Contains(strings.ToLower(card), KTQName) {
		return KTQName
	}
	return ""
}

// FromCard reads the serve settings for file (a model entry's File, or
// any path ending in the model's file name) from a model card: its first
// YAML block with a models: map, else its radiance command line. ok is
// false when the card has neither.
func FromCard(card, file string) (CardSettings, bool) {
	blocks := codeFence.FindAllStringSubmatch(card, -1)
	for _, b := range blocks {
		if c, ok := fromConfigYAML(b[1], file); ok {
			c.Source = SourceCardYAML
			c.Image = otherImage(card)
			return c, true
		}
	}
	var cmds []string
	for _, b := range blocks {
		cmds = append(cmds, commandLines(b[1])...)
	}
	if c, ok := fromCommands(cmds, file); ok {
		c.Source = SourceCardCommand
		c.Image = otherImage(card)
		return c, true
	}
	return CardSettings{}, false
}

// FromConfigFile reads the serve settings for file from a Radiance
// config file in the model's repo, named name.
func FromConfigFile(name, text, file string) (CardSettings, bool) {
	c, ok := fromConfigYAML(text, file)
	if ok {
		c.Source = SourceRepoFile + name
	}
	return c, ok
}

// fromConfigYAML reads a Radiance config: the entry under models: whose
// model is file (else the first by name), with defaults: under it, and
// the blocks for the whole instance.
func fromConfigYAML(text, file string) (CardSettings, bool) {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return CardSettings{}, false
	}
	modelsMap, ok := doc["models"].(map[string]any)
	if !ok || len(modelsMap) == 0 {
		return CardSettings{}, false
	}
	names := make([]string, 0, len(modelsMap))
	for n, e := range modelsMap {
		if _, ok := e.(map[string]any); ok {
			names = append(names, n)
		}
	}
	if len(names) == 0 {
		return CardSettings{}, false
	}
	slices.Sort(names)
	pick := names[0]
	for _, n := range names {
		if m, _ := modelsMap[n].(map[string]any)["model"].(string); sameFile(m, file) {
			pick = n
			break
		}
	}
	keys := map[string]any{}
	if d, ok := doc["defaults"].(map[string]any); ok {
		for k, v := range d {
			keys[k] = v
		}
	}
	for k, v := range modelsMap[pick].(map[string]any) {
		keys[k] = v
	}
	c := settingsFrom(pick, keys, doc)
	c.Quote = strings.TrimSpace(text)
	return c, true
}

// commandLines finds the radiance command lines in a code block: lines,
// with their backslash continuations joined, that have a --model flag
// and a --tp or --max-model-len flag.
func commandLines(block string) []string {
	joined := lineJoin.ReplaceAllString(block, " ")
	var out []string
	for _, line := range strings.Split(joined, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "#") {
			continue
		}
		if modelFlag.MatchString(line) && serveFlags.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

// fromCommands reads the command whose --model is file, else the first.
func fromCommands(cmds []string, file string) (CardSettings, bool) {
	if len(cmds) == 0 {
		return CardSettings{}, false
	}
	pick := cmds[0]
	for _, c := range cmds {
		if sameFile(commandFlags(c).get("model"), file) {
			pick = c
			break
		}
	}
	flags := commandFlags(pick)
	keys := map[string]any{}
	var loras []any
	for _, f := range flags {
		if cliOnlyFlags[f.name] {
			continue
		}
		if f.name == loraKey { // given once for each adapter
			loras = append(loras, f.value)
			continue
		}
		keys[f.name] = flagValue(f.value)
	}
	if len(loras) == 1 {
		keys[loraKey] = loras[0]
	} else if len(loras) > 1 {
		keys[loraKey] = loras
	}
	if _, ok := keys[kernelsKey]; !ok {
		if list := commandEnv(pick, kernelsEnv); list != "" {
			keys[kernelsKey] = list
		}
	}
	c := settingsFrom(flags.get("served-model-name"), keys, nil)
	c.Quote = pick
	return c, true
}

type flag struct{ name, value string }

type flagList []flag

func (l flagList) get(name string) string {
	for _, f := range l {
		if f.name == name {
			return f.value
		}
	}
	return ""
}

// commandFlags reads the --flags of a command line, in order: --k v,
// --k=v, or --k alone (true). A trailing comment ends the line.
func commandFlags(line string) flagList {
	toks := shellFields(line)
	for i, t := range toks {
		if strings.HasPrefix(t, "#") {
			toks = toks[:i]
			break
		}
	}
	var out flagList
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if !strings.HasPrefix(t, "--") || len(t) == 2 {
			continue
		}
		name, value, hasValue := strings.Cut(t[2:], "=")
		if !hasValue {
			if i+1 < len(toks) && !strings.HasPrefix(toks[i+1], "-") {
				value = toks[i+1]
				i++
			} else {
				value = "true"
			}
		}
		out = append(out, flag{name: name, value: value})
	}
	return out
}

// commandEnv is the value a command line gives an environment variable: in
// front of the command (NAME=value radiance ...), or for a container (-e
// NAME=value, --env=NAME=value). "" when it gives none.
func commandEnv(line, name string) string {
	for _, t := range shellFields(line) {
		if v, ok := strings.CutPrefix(strings.TrimPrefix(t, "--env="), name+"="); ok {
			return v
		}
	}
	return ""
}

// shellFields splits a command line as a shell would for plain words and
// single or double quotes; nothing is expanded.
func shellFields(line string) []string {
	var out []string
	var cur strings.Builder
	in := false
	var quote rune
	for _, r := range line {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == ' ' || r == '\t':
			if in {
				out = append(out, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	if in {
		out = append(out, cur.String())
	}
	return out
}

// flagValue types a flag's value as YAML would: 8 is a number, true a
// bool, i8 a string.
func flagValue(v string) any {
	var out any
	if err := yaml.Unmarshal([]byte(v), &out); err != nil {
		return v
	}
	switch out.(type) {
	case int, float64, bool, string:
		return out
	}
	return v
}

// settingsFrom sorts a source's keys into the settings. keys are the
// model's: tp and max-model-len go into their fields, the other model keys
// into ExtraYAML. A command line has the settings of the whole instance
// among them, and a config has those in the blocks of doc: they go into
// InstanceYAML. The rest goes into Skipped.
func settingsFrom(name string, keys, doc map[string]any) CardSettings {
	c := CardSettings{keys: keys}
	if endpoints.ValidModelName(name) {
		c.Name = name
	}
	extra, instance := map[string]any{}, map[string]any{}
	for _, k := range sortedKeys(keys) {
		v := keys[k]
		why := placeKey(k)
		if loraSizeKeys[k] && hasLoraSlots(keys) {
			why = ""
		}
		if why == whyToolchest {
			continue
		} else if why != "" {
			c.Skipped = append(c.Skipped, SkippedKey{Key: k, Value: scalarText(v), Why: why})
			continue
		} else if level := instanceLevel(k); level != "" {
			setInstance(instance, v, level, k)
			continue
		}
		switch k {
		case "tp":
			if n, ok := v.(int); ok && n > 0 {
				c.TP = n
				continue
			}
		case "max-model-len":
			if n, ok := v.(int); ok && n >= 0 {
				c.MaxModelLen = n
				continue
			}
		}
		extra[k] = v
	}
	if len(extra) > 0 {
		if b, err := yaml.Marshal(extra); err == nil {
			c.ExtraYAML = string(b)
		}
	}
	place := func(why string, v any, path ...string) {
		switch why {
		case "":
			setInstance(instance, v, path...)
		case whyToolchest:
		default:
			c.Skipped = append(c.Skipped, SkippedKey{Key: strings.Join(path, "."), Value: scalarText(v), Why: why})
		}
	}
	for _, level := range instanceLevels {
		block, _ := doc[level].(map[string]any)
		for _, k := range sortedKeys(block) {
			if level != levelPlugins {
				place(placeInstanceKey(level, k), block[k], level, k)
				continue
			}
			options, _ := block[k].(map[string]any)
			for _, o := range sortedKeys(options) {
				place(placePluginOption(options[o]), options[o], level, k, o)
			}
		}
	}
	if len(instance) > 0 {
		if b, err := encodeYAML(instance); err == nil {
			c.InstanceYAML = b
		}
	}
	return c
}

// setInstance puts a card's setting into the instance's YAML at path. A
// kernel list becomes text with commas; one without names is dropped.
func setInstance(instance map[string]any, v any, path ...string) {
	if path[0] == levelServer {
		names := kernelNames(v)
		if len(names) == 0 {
			return
		}
		v = strings.Join(names, ",")
	}
	m := instance
	for _, k := range path[:len(path)-1] {
		next, ok := m[k].(map[string]any)
		if !ok {
			next = map[string]any{}
			m[k] = next
		}
		m = next
	}
	m[path[len(path)-1]] = v
}

// otherImage finds a Radiance image named in text that is not the
// stock one.
func otherImage(text string) string {
	for _, m := range imageRef.FindAllStringSubmatch(text, -1) {
		if img := strings.TrimPrefix(m[1], "docker.io/"); img != stockImage {
			return img
		}
	}
	return ""
}

// sameFile reports whether a source's model path names file: the same
// base name.
func sameFile(p, file string) bool {
	if p == "" || file == "" {
		return false
	}
	return path.Base(strings.TrimSuffix(p, "/")) == path.Base(strings.TrimSuffix(file, "/"))
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// scalarText is a value as one line of text, as YAML would have it: a map
// is "{a: 1, b: 2}".
func scalarText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case nil:
		return ""
	case map[string]any, []any:
		n := yaml.Node{}
		if err := n.Encode(v); err != nil {
			return fmt.Sprint(v)
		}
		n.Style = yaml.FlowStyle
		text, err := encodeYAML(&n)
		if err != nil {
			return fmt.Sprint(v)
		}
		return strings.TrimSpace(text)
	}
	return fmt.Sprint(v)
}

// UseRepoFiles applies the path keys whose value names a file of the
// model's repo, such as override-chat-template: /models/t.jinja when the
// repo has t.jinja. Such a path is where the file sat on the publisher's
// machine; the file is downloaded beside the model into localDir (the
// repo's folder), so the key is set to that copy and the file is listed
// in Files. Path keys that name no repo file stay skipped, but for an
// expert profile that the repo has under the name of file, the model
// (see expertProfileOf).
//
// A key that is not in the bundled help can name a repo file too: a fork
// has keys of its own, such as draft-confidence. Its file is listed in
// Files, so that it is downloaded, but the key stays skipped, since the
// stock image refuses a key it does not have. Its Value becomes the copy's
// path, ready for the Extra YAML of an instance on that fork's image.
//
// The paths of lora are inside its value, NAME=PATH: see adaptersOf. With
// lora applied, the loraSizeKeys are applied too, and edit-lora when it
// names one of the adapters.
func (c *CardSettings) UseRepoFiles(file string, repoFiles []string, localDir string) {
	extra := map[string]any{}
	if c.ExtraYAML != "" {
		if err := yaml.Unmarshal([]byte(c.ExtraYAML), &extra); err != nil {
			return
		}
	}
	// copyOf lists a repo file in Files and gives the path of its copy.
	copyOf := func(f string) string {
		if !slices.Contains(c.Files, f) {
			c.Files = append(c.Files, f)
		}
		return filepath.Join(localDir, filepath.FromSlash(f))
	}
	adapters := adaptersOf(c.keys[loraKey], repoFiles)
	kept := c.Skipped[:0]
	applied := false
	for _, k := range c.Skipped {
		switch {
		case k.Key == loraKey && len(adapters) > 0:
			values := make([]string, len(adapters))
			for i, a := range adapters {
				values[i] = a.name + "=" + copyOf(a.file)
			}
			extra[k.Key] = values
			if len(values) == 1 {
				extra[k.Key] = values[0]
			}
			applied = true
			continue
		case k.Key == editLoraKey && namesAdapter(k.Value, adapters):
			extra[k.Key] = k.Value
			applied = true
			continue
		case loraSizeKeys[k.Key] && len(adapters) > 0:
			extra[k.Key] = c.keys[k.Key]
			applied = true
			continue
		case k.Key == loraKey:
			kept = append(kept, k)
			continue
		}
		f := ""
		// Only a key of the model: a file for a setting of the whole
		// instance is not used.
		if _, ok := c.keys[k.Key]; ok && (k.Why == whyPath || k.Why == whyUnknown) {
			f = repoFileFor(k.Value, repoFiles)
		}
		if f == "" && k.Why == whyPath && k.Key == expertProfileKey {
			f = expertProfileOf(file, repoFiles)
		}
		if f == "" {
			kept = append(kept, k)
			continue
		}
		if k.Why == whyUnknown {
			k.Value = copyOf(f)
			kept = append(kept, k)
			continue
		}
		extra[k.Key] = copyOf(f)
		applied = true
	}
	c.Skipped = kept
	slices.Sort(c.Files)
	if !applied {
		return
	}
	if b, err := yaml.Marshal(extra); err == nil {
		c.ExtraYAML = string(b)
	}
}

// The model keys for LoRA adapters: loraKey serves them, maxLorasKey is the
// number of slots for them, and editLoraKey names the one that image edits
// run with.
const (
	loraKey     = "lora"
	maxLorasKey = "max-loras"
	editLoraKey = "edit-lora"
)

// loraSizeKeys size the adapter slots. Radiance refuses them, and the whole
// config with them, when there is no slot: no lora, and no max-loras of 1 or
// more. It takes them with a lora-dir too, which is never applied.
var loraSizeKeys = map[string]bool{"max-lora-rank": true, "lora-target-modules": true}

// hasLoraSlots reports whether a model's keys make adapter slots without
// lora.
func hasLoraSlots(keys map[string]any) bool {
	n, err := strconv.Atoi(scalarText(keys[maxLorasKey]))
	return err == nil && n > 0
}

// adapter is a LoRA adapter of a card: its name, and its file in the repo.
type adapter struct{ name, file string }

// adaptersOf reads the lora key's value, one NAME=PATH or a list of them,
// and finds each adapter's file in the repo. It gives all of them or none:
// a card's other settings can count on every adapter, and Radiance refuses
// the whole config for an entry with no name or a name used twice.
func adaptersOf(value any, repoFiles []string) []adapter {
	entries, ok := value.([]any)
	if !ok {
		entries = []any{value}
	}
	var out []adapter
	for _, e := range entries {
		text, _ := e.(string)
		name, p, _ := strings.Cut(text, "=")
		f := repoFileFor(p, repoFiles)
		if name == "" || f == "" || slices.ContainsFunc(out, func(a adapter) bool { return a.name == name }) {
			return nil
		}
		out = append(out, adapter{name: name, file: f})
	}
	return out
}

// namesAdapter reports whether an edit-lora value, NAME or NAME:SCALE,
// names one of the adapters. As in Radiance, the text after the last colon
// is a scale only when it is a number.
func namesAdapter(value string, adapters []adapter) bool {
	name := value
	if i := strings.LastIndex(value, ":"); i >= 0 {
		if _, err := strconv.ParseFloat(value[i+1:], 64); err == nil {
			name = value[:i]
		}
	}
	return slices.ContainsFunc(adapters, func(a adapter) bool { return a.name == name })
}

// expertProfileKey is the model key for an expert profile.
const expertProfileKey = "expert-profile"

// expertProfileOf finds the expert profile that belongs to the model file
// by its name: m.profile.json for m.rad. Publishers rename the profile for
// the upload and leave the old name in the card. "" when the repo has none
// or several.
func expertProfileOf(file string, repoFiles []string) string {
	stem, ok := strings.CutSuffix(path.Base(filepath.ToSlash(file)), ".rad")
	if !ok {
		return ""
	}
	return repoFileFor(stem+".profile.json", repoFiles)
}

// repoFileFor finds the repo file a path on the publisher's machine
// names: the file whose repo path the path ends with, the longest such
// one, else the one file with its base name. "" when none or several
// match.
func repoFileFor(p string, repoFiles []string) string {
	p = strings.TrimSpace(p)
	if p == "" || strings.HasSuffix(p, "/") {
		return ""
	}
	p = filepath.ToSlash(p)
	best := ""
	for _, f := range repoFiles {
		if !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		if (p == f || strings.HasSuffix(p, "/"+f)) && len(f) > len(best) {
			best = f
		}
	}
	if best != "" {
		return best
	}
	base := path.Base(p)
	for _, f := range repoFiles {
		if path.Base(f) != base || !filepath.IsLocal(filepath.FromSlash(f)) {
			continue
		}
		if best != "" {
			return ""
		}
		best = f
	}
	return best
}
