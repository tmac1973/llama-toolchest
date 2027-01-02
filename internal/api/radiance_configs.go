package api

import (
	"cmp"
	"context"
	"log/slog"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// A Hugging Face repo can have several serve configs for one model file:
// one for each number of GPUs and size of RAM, and the block in the model
// card. They are ranked by how well they fit this machine.

// radianceConfigMaxFiles bounds how many config files of a repo are read,
// and radianceConfigReads how many at once. The largest repo in a sample of
// 300 had 25 (2027-01).
const (
	radianceConfigMaxFiles = 50
	radianceConfigReads    = 8
)

// radianceRig is what a serve config has to fit: the number of GPUs that it
// can use, the memory of the smallest of them, and the RAM of the machine.
// 0 is not known.
type radianceRig struct{ GPUs, GPUMiB, RAMMiB int }

// radianceRig is this machine with the GPUs of the given indexes, or with
// all of them when none is given.
func (s *Server) radianceRig(chosen []string) radianceRig {
	rig := radianceRig{RAMMiB: s.hostRAMMiB()}
	for _, g := range radianceGPUChoices(s.gpuReadings()) {
		if len(chosen) > 0 && !slices.Contains(chosen, strconv.Itoa(g.Index)) {
			continue
		}
		if rig.GPUs++; rig.GPUs == 1 || g.VRAMTotalMiB < rig.GPUMiB {
			rig.GPUMiB = g.VRAMTotalMiB
		}
	}
	return rig
}

// radianceConfig is one of a repo's serve configs for a model file.
type radianceConfig struct {
	radiance.CardSettings
	// File is the config file's path in the repo, "" for the model card.
	File string
	// GPUs is its tp, 1 when it sets none.
	GPUs int
	// VRAMMiB is the memory that it needs on each GPU, and RAMMiB the RAM; 0
	// when it does not say.
	VRAMMiB, RAMMiB int
	// named: the model card names the file.
	named bool
	// other: the file is for another model of the repo.
	other bool
}

// radianceMisfit is what a config needs that a machine does not have, the
// worst last.
type radianceMisfit int

const (
	misfitNone radianceMisfit = iota
	misfitRAM
	misfitVRAM
	misfitGPUs
)

func (c radianceConfig) misfit(rig radianceRig) radianceMisfit {
	switch {
	case rig.GPUs > 0 && c.GPUs > rig.GPUs:
		return misfitGPUs
	case rig.GPUMiB > 0 && c.VRAMMiB > rig.GPUMiB:
		return misfitVRAM
	case rig.RAMMiB > 0 && c.RAMMiB > rig.RAMMiB:
		return misfitRAM
	}
	return misfitNone
}

// nameSize finds a size of memory in a config file's name. In the names that
// publishers use, GiB is the RAM of the machine (tp4-ds41-192gib.yaml) and GB
// the memory of a GPU (r9700-32gb.yaml, tp4-4x32gb.yaml).
var nameSize = regexp.MustCompile(`(?i)(?:^|[^0-9a-z])(?:[0-9]x)?([0-9]{2,4})(gib|gb)(?:[^0-9a-z]|$)`)

// largestGPUGB is the largest GB in a name that is the memory of a GPU: a
// larger one is RAM.
const largestGPUGB = 96

// needs reads the memory that a config needs: what it sets itself
// (memory.gpu-memory-mib and memory.host-mib), or else the size in its
// file's name. For the RAM the name is first: it says what the machine has,
// and host-mib only what Radiance pins of it. A machine reports a little
// less than what is installed, so a size in a name counts for 15/16.
func (c *radianceConfig) needs() {
	c.GPUs, c.VRAMMiB, c.RAMMiB = max(1, c.TP), c.GPUMiB, c.HostMiB
	m := nameSize.FindStringSubmatch(path.Base(c.File))
	if m == nil {
		return
	}
	size, _ := strconv.Atoi(m[1])
	mib := size * 1024 * 15 / 16
	switch {
	case strings.EqualFold(m[2], "gib") || size > largestGPUGB:
		c.RAMMiB = mib
	case c.VRAMMiB == 0:
		c.VRAMMiB = mib
	}
}

// rankRadianceConfigs puts the config that fits rig best first. Configs that
// fit come before those that do not (radianceMisfit). Within each, the model
// card comes first: it is what the publisher recommends. Then the config that
// uses the most of the machine, or the least of what is missing, then one
// that the card names. Equal configs keep their order.
func rankRadianceConfigs(configs []radianceConfig, rig radianceRig) {
	slices.SortStableFunc(configs, func(a, b radianceConfig) int {
		misfit := a.misfit(rig)
		// most compares two needs: the larger first, or the smaller first
		// when it is what the machine does not have. have is the machine's.
		most := func(have, a, b int, missing radianceMisfit) int {
			switch {
			case have == 0:
				return 0
			case misfit == missing:
				return cmp.Compare(a, b)
			}
			return cmp.Compare(b, a)
		}
		return cmp.Or(
			cmp.Compare(misfit, b.misfit(rig)),
			first(a.File == "", b.File == ""),
			most(rig.GPUs, a.GPUs, b.GPUs, misfitGPUs),
			most(rig.GPUMiB, a.VRAMMiB, b.VRAMMiB, misfitVRAM),
			most(rig.RAMMiB, a.RAMMiB, b.RAMMiB, misfitRAM),
			first(a.named, b.named),
		)
	})
}

// first orders two items for a sort: the one with the property first.
func first(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// radianceCardSettings reads the serve settings for file from its repo: the
// model card and the repo's Radiance config files. configs has what it
// found, the best fit for rig first (rankRadianceConfigs), and c is that
// one. With none, c has only the image and the plugin set of the card.
//
// Path keys that name a file of the repo (a chat template, an expert
// profile) are set to that file's copy beside the model, and listed in
// Files: a download of the model fetches them too (radianceCompanions).
// Files also lists repo files named by keys that toolchest does not know.
func (s *Server) radianceCardSettings(ctx context.Context, repo, file string, rig radianceRig) (c radiance.CardSettings, configs []radianceConfig, err error) {
	card, cardErr := s.radianceRepoText(ctx, repo, "README.md")
	if cardErr == nil {
		if fromCard, ok := radiance.FromCard(string(card), file); ok {
			configs = append(configs, radianceConfig{CardSettings: fromCard})
		}
	}
	files, err := s.repoFiles(ctx, repo, "main")
	if err != nil && len(configs) == 0 {
		c.ReadCard(string(card))
		return c, nil, err
	}
	hasCard := len(configs) > 0
	for _, got := range s.radianceConfigFiles(ctx, repo, file, files) {
		// Next to the card's settings, a file with the same ones is no other
		// choice, and one for another model is of no use.
		if !hasCard || !got.other && !got.SameSettings(configs[0].CardSettings) {
			configs = append(configs, got)
		}
	}
	if len(configs) == 0 {
		c.ReadCard(string(card))
		return c, nil, cardErr
	}
	joined, _ := radiance.JoinParts(files)
	paths := make([]string, 0, len(joined))
	for _, f := range joined {
		paths = append(paths, f.Path)
	}
	for i := range configs {
		got := &configs[i]
		got.needs()
		got.named = got.File != "" && strings.Contains(string(card), path.Base(got.File))
		got.ReadCard(string(card))
		if len(paths) > 0 {
			got.UseRepoFiles(file, paths, filepath.Join(s.radModelsDir(), models.SafeModelID(repo)))
		}
	}
	rankRadianceConfigs(configs, rig)
	if configs[0].other {
		configs = configs[:1] // better than nothing, but no list to choose from
	}
	return configs[0].CardSettings, configs, nil
}

// radianceConfigFiles reads the config files of a repo that are for the
// model file: those whose model is the file, else those that name it
// somewhere, else all of them, as other.
func (s *Server) radianceConfigFiles(ctx context.Context, repo, file string, files []modelsource.RepoFile) []radianceConfig {
	var names []string
	for _, f := range files {
		if radianceConfigFileName(f.Path) {
			names = append(names, f.Path)
		}
	}
	// Files named *.radiance.yaml first: they are serve configs by name.
	slices.SortStableFunc(names, func(a, b string) int {
		return first(strings.Contains(a, "radiance"), strings.Contains(b, "radiance"))
	})
	if len(names) > radianceConfigMaxFiles {
		slog.Debug("not all radiance config files of a repo are read", "repo", repo, "files", len(names), "read", radianceConfigMaxFiles)
		names = names[:radianceConfigMaxFiles]
	}
	read := make([]*radianceConfig, len(names))
	sem := make(chan struct{}, radianceConfigReads)
	var wg sync.WaitGroup
	for i, name := range names {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()
			body, err := s.radianceRepoText(ctx, repo, name)
			if err != nil {
				slog.Debug("radiance config file not read", "repo", repo, "file", name, "error", err)
				return
			}
			if c, ok := radiance.FromConfigFile(name, string(body), file); ok {
				read[i] = &radianceConfig{CardSettings: c, File: name}
			}
		})
	}
	wg.Wait()
	for i, matches := range []func(radianceConfig) bool{
		func(c radianceConfig) bool { return c.ForFile(file) },
		func(c radianceConfig) bool { return strings.Contains(c.Quote, path.Base(file)) },
		func(radianceConfig) bool { return true },
	} {
		var out []radianceConfig
		for _, c := range read {
			if c != nil && matches(*c) {
				c.other = i == 2
				out = append(out, *c)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return nil
}

// radianceConfigFileName reports whether a repo file may be a Radiance
// config: YAML, and not in the folders of recipes and tools.
func radianceConfigFileName(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	return (ext == ".yaml" || ext == ".yml") && radianceRepoFileWanted(p) && !strings.HasPrefix(path.Base(p), ".")
}

// radianceConfigChoice is a config in the list of a model row.
type radianceConfigChoice struct {
	// Value is what the list sends back: the config file's path in the repo,
	// or radianceCardConfig. "" is the best fit, which follows the chosen
	// GPUs.
	Value, Label string
	Selected     bool
}

// radianceCardConfig is the Value of the settings in the model card.
const radianceCardConfig = "card"

// pickRadianceConfig is the config with the Value picked, and the list to
// choose from. Without a pick, or with one that is not in the repo, it is
// best, the first of configs. One config makes no list.
func pickRadianceConfig(best radiance.CardSettings, configs []radianceConfig, picked string, rig radianceRig) (radiance.CardSettings, []radianceConfigChoice) {
	if len(configs) < 2 {
		return best, nil
	}
	choices := make([]radianceConfigChoice, len(configs))
	selected := 0
	for i, c := range configs {
		value := cmp.Or(c.File, radianceCardConfig)
		if value == picked {
			selected = i
		}
		if i == 0 {
			value = ""
		}
		choices[i] = radianceConfigChoice{Value: value, Label: c.label(rig)}
	}
	choices[0].Label = "Best fit: " + choices[0].Label
	choices[selected].Selected = true
	return configs[selected].CardSettings, choices
}

// label is a config in the list: "tp4-ds41-192gib.yaml (TP 4, 256K)", with
// what it needs that is not there.
func (c radianceConfig) label(rig radianceRig) string {
	name := c.File
	if name == "" {
		name = "model card"
	}
	what := tpAndContext(c.GPUs, c.MaxModelLen)
	switch c.misfit(rig) {
	case misfitGPUs:
		what += ", needs more GPUs"
	case misfitVRAM:
		what += ", needs larger GPUs"
	case misfitRAM:
		what += ", needs more RAM"
	}
	return name + " (" + what + ")"
}

// tpAndContext writes a tp and a context, which may be 0, for reading:
// "TP 4, 256K".
func tpAndContext(tp, context int) string {
	out := "TP " + strconv.Itoa(max(1, tp))
	if k := contextKShort(int64(context)); k != "" {
		out += ", " + k
	}
	return out
}
