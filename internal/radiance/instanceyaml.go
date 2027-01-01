package radiance

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// instanceLevels are the blocks of a config whose settings a model card can
// give for the whole instance.
var instanceLevels = []string{levelMemory, levelScheduler, levelServer, levelPlugins}

// settingDepth is how many keys below a block its settings are: one in
// memory, two in plugin-options, which has a block for each plugin.
func settingDepth(level string) int {
	if level == levelPlugins {
		return 2
	}
	return 1
}

// settingNames names the settings in v, depth keys below name:
// "plugin-options.ds41.tail-min".
func settingNames(name string, v any, depth int) []string {
	m, ok := v.(map[string]any)
	if depth == 0 || !ok {
		return []string{name}
	}
	var out []string
	for _, k := range sortedKeys(m) {
		out = append(out, settingNames(name+"."+k, m[k], depth-1)...)
	}
	return out
}

// kernelsSetting is the kernel order in an instance's YAML.
const kernelsSetting = levelServer + "." + kernelsKey

// kernelNames are the libraries of a kernel list: text with ',' or ':'
// between them, as Radiance takes it, or a YAML list. nil for anything else.
func kernelNames(v any) []string {
	var out []string
	switch v := v.(type) {
	case string:
		for name := range strings.FieldsFuncSeq(v, func(r rune) bool { return r == ',' || r == ':' }) {
			if name = strings.TrimSpace(name); name != "" {
				out = append(out, name)
			}
		}
	case []any:
		for _, e := range v {
			names := kernelNames(e)
			if names == nil {
				return nil
			}
			out = append(out, names...)
		}
	}
	return out
}

// yamlKernels are the kernel libraries that an instance's YAML names.
func yamlKernels(top map[string]any) []string {
	server, _ := top[levelServer].(map[string]any)
	return kernelNames(server[kernelsKey])
}

// KeptSetting is a setting of a model card that was not added, because the
// user has another value for it.
type KeptSetting struct {
	Key   string `json:"key"`
	Yours string `json:"yours"`
	Card  string `json:"card"`
}

// MergeInstanceYAML adds a card's InstanceYAML to yours, the text of an
// instance's YAML. It never changes a value that yours has: added names the
// settings that were added, and kept those where the two differ. Comments
// and the order of yours stay. With nothing to add, merged is yours, byte
// for byte.
//
// Two settings of the user stand against another key of the card:
// gpu-memory-mib, which Radiance does not take beside a headroom, and
// RADIANCE_KERNELS in env, which server.kernels would win over.
func MergeInstanceYAML(yours string, env []string, card string) (merged string, added []string, kept []KeptSetting, err error) {
	have, err := parseYAMLMap(yours)
	if err != nil {
		return "", nil, nil, fmt.Errorf("the Instance YAML cannot be read: %w", err)
	}
	want, err := parseYAMLMap(card)
	if err != nil {
		return "", nil, nil, fmt.Errorf("the card's settings cannot be read: %w", err)
	}
	doc, err := documentOf(yours)
	if err != nil {
		return "", nil, nil, err
	}

	m := merger{}
	memory, _ := have[levelMemory].(map[string]any)
	if limit, ok := memory[gpuMemoryKey]; ok && memory[gpuHeadroomKey] == nil {
		if v, ok := takeSetting(want, levelMemory, gpuHeadroomKey); ok {
			m.keep(levelMemory+"."+gpuMemoryKey, limit, levelMemory+"."+gpuHeadroomKey+": "+valueText(v))
		}
	}
	if list := envValue(env, kernelsEnv); len(kernelNames(list)) > 0 && yamlKernels(have) == nil {
		if v, ok := takeSetting(want, levelServer, kernelsKey); ok && !sameSetting(kernelsSetting, list, v) {
			m.keep(kernelsEnv, list, valueText(v))
		}
	}
	for _, level := range instanceLevels {
		if block, ok := want[level].(map[string]any); ok && len(block) > 0 {
			if err := m.merge(doc.Content[0], have, level, level, block, settingDepth(level)); err != nil {
				return "", nil, nil, err
			}
		}
	}
	if len(m.added) == 0 {
		return yours, nil, m.kept, nil
	}
	merged, err = encodeYAML(doc)
	if err != nil {
		return "", nil, nil, err
	}
	return merged, m.added, m.kept, nil
}

// merger collects what MergeInstanceYAML did.
type merger struct {
	added []string
	kept  []KeptSetting
}

func (m *merger) keep(name string, yours any, card string) {
	m.kept = append(m.kept, KeptSetting{Key: name, Yours: valueText(yours), Card: card})
}

// merge adds the card's value v for a key to a mapping of the user's: node,
// which holds the values of have. name is the key's full name, and v's
// settings are depth keys below it.
func (m *merger) merge(node *yaml.Node, have map[string]any, key, name string, v any, depth int) error {
	yours, ok := have[key]
	if !ok {
		k, n := &yaml.Node{}, &yaml.Node{}
		if err := errors.Join(k.Encode(key), n.Encode(v)); err != nil {
			return err
		}
		node.Content = append(node.Content, k, n)
		m.added = append(m.added, settingNames(name, v, depth)...)
		return nil
	}
	block, isBlock := v.(map[string]any)
	if depth == 0 || !isBlock {
		if !sameSetting(name, yours, v) {
			m.keep(name, yours, valueText(v))
		}
		return nil
	}
	inner, ok := yours.(map[string]any)
	at := mappingAt(node, key)
	if !ok || at == nil {
		m.keep(name, yours, valueText(v))
		return nil
	}
	for _, k := range sortedKeys(block) {
		if err := m.merge(at, inner, k, name+"."+k, block[k], depth-1); err != nil {
			return err
		}
	}
	return nil
}

// mappingAt is the mapping under a key of a mapping node. nil when it is
// written somewhere else, as an alias or a merge key: a change there would
// change other values too.
func mappingAt(node *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key && node.Content[i+1].Kind == yaml.MappingNode {
			return node.Content[i+1]
		}
	}
	return nil
}

// documentOf reads YAML text as a document node with a mapping in it, an
// empty one for text without values.
func documentOf(text string) (*yaml.Node, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(strings.NewReader(text))
	if err := dec.Decode(&doc); err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("the Instance YAML cannot be read: %w", err)
	}
	if err := dec.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("the Instance YAML has more than one document: remove the --- line")
	}
	if doc.Kind == 0 { // no text, or only comments, which the parser drops
		doc = yaml.Node{Kind: yaml.DocumentNode, HeadComment: strings.TrimSpace(text), Content: []*yaml.Node{{Kind: yaml.MappingNode}}}
	}
	if top := doc.Content[0]; top.Kind == yaml.ScalarNode { // null
		*top = yaml.Node{Kind: yaml.MappingNode, HeadComment: top.HeadComment, LineComment: top.LineComment, FootComment: top.FootComment}
	}
	return &doc, nil
}

// takeSetting removes a setting from a config's map and returns it.
func takeSetting(top map[string]any, level, key string) (any, bool) {
	block, _ := top[level].(map[string]any)
	v, ok := block[key]
	delete(block, key)
	return v, ok
}

// sameSetting reports whether two values of a setting mean the same. Kernel
// lists do when their names are the same in the same order.
func sameSetting(name string, a, b any) bool {
	if name == kernelsSetting {
		if names := kernelNames(a); names != nil {
			return slices.Equal(names, kernelNames(b))
		}
	}
	return reflect.DeepEqual(a, b) || (a != nil && b != nil && scalarText(a) == scalarText(b))
}

// valueText is scalarText for a sentence, where no value would be a gap.
func valueText(v any) string {
	switch v {
	case nil:
		return "null"
	case "":
		return `""`
	}
	return scalarText(v)
}

// encodeYAML writes v as YAML with an indent of two spaces.
func encodeYAML(v any) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return buf.String(), nil
}
