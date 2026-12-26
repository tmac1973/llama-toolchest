package radconvert

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

const (
	// LabelProbe marks a throwaway image-inspection container.
	LabelProbe   = "llama-toolchest.radconvert-probe"
	probeTimeout = 60 * time.Second

	probeHelpStart    = "===RADCONVERT_HELP_START==="
	probeHelpEnd      = "===RADCONVERT_HELP_END==="
	probeArchsStart   = "===RADCONVERT_ARCHS_START==="
	probeArchsEnd     = "===RADCONVERT_ARCHS_END==="
	probePluginsStart = "===RADCONVERT_PLUGINS_START==="
	probePluginsEnd   = "===RADCONVERT_PLUGINS_END==="
	probeRecipeStart  = "===RADCONVERT_RECIPE_START:"
	probeRecipeEnd    = "===RADCONVERT_RECIPE_END==="

	// probeSchemaVersion increments when ProbeImage collects new fields so
	// existing disk caches refresh once automatically.
	probeSchemaVersion = 2
)

// probeSlot holds the one probe that may run.
var probeSlot = make(chan struct{}, 1)

// probeShellScript inspects rad-convert --help, rad-info --plugins, architecture
// plugins, and stock recipes inside a Radiance image in a single throwaway run.
const probeShellScript = `echo "` + probeHelpStart + `"
rad-convert --help 2>&1 || true
echo "` + probeHelpEnd + `"
echo "` + probeArchsStart + `"
if [ -d /opt/radiance/share/radiance/architectures ]; then
  ls -1 /opt/radiance/share/radiance/architectures 2>/dev/null || true
fi
echo "` + probeArchsEnd + `"
echo "` + probePluginsStart + `"
if command -v rad-info >/dev/null 2>&1; then
  rad-info --plugins 2>&1 || true
elif [ -x /opt/radiance/bin/rad-info ]; then
  /opt/radiance/bin/rad-info --plugins 2>&1 || true
fi
echo "` + probePluginsEnd + `"
if [ -d /opt/radiance/share/radiance/recipes ]; then
  for f in /opt/radiance/share/radiance/recipes/*.recipe; do
    [ -f "$f" ] || continue
    echo "` + probeRecipeStart + `$f==="
    cat "$f"
    echo ""
    echo "` + probeRecipeEnd + `"
  done
fi`

// ArchPluginInfo records one architecture plugin's authoritative model types
// and supported input formats as reported by `rad-info --plugins`.
type ArchPluginInfo struct {
	Plugin       string   `json:"plugin"`
	ModelTypes   []string `json:"model_types,omitempty"`
	InputFormats []string `json:"input_formats,omitempty"`
}

// ImageInfo summarizes the converter capabilities and stock recipes
// discovered inside a Radiance container image.
type ImageInfo struct {
	SchemaVersion int              `json:"schema_version,omitempty"`
	ImageRef      string           `json:"image_ref"`
	Digest        string           `json:"digest"`
	ConvertHelp   string           `json:"convert_help"`
	SupportsReuse bool             `json:"supports_reuse"`
	SupportsCalib bool             `json:"supports_calib"`
	Architectures []string         `json:"architectures"`
	ArchPlugins   []ArchPluginInfo `json:"arch_plugins,omitempty"`
	Quantizers    []string         `json:"quantizers,omitempty"`
	Recipes       []StockRecipe    `json:"recipes"`
	ProbedAt      time.Time        `json:"probed_at"`
}

// ProbeImage ensures imageRef is present locally, checks the per-image-ID
// cache under cacheDir, and on miss runs a throwaway no-GPU, no-network
// container to inspect rad-convert --help, architectures, and stock recipes.
func ProbeImage(ctx context.Context, eng radiance.Engine, p radiance.Placement, cacheDir, imageRef string, logf func(string)) (ImageInfo, error) {
	if strings.TrimSpace(imageRef) == "" {
		return ImageInfo{}, errors.New("image reference is required")
	}
	if err := radiance.EnsureImage(ctx, eng, imageRef, logf); err != nil {
		return ImageInfo{}, err
	}
	insp, err := eng.InspectImage(ctx, imageRef)
	if err != nil {
		return ImageInfo{}, fmt.Errorf("inspect image %s: %w", imageRef, err)
	}
	cacheKey := insp.ID
	if cached, ok := defaultProbeCache.get(cacheDir, cacheKey); ok {
		cached.ImageRef = imageRef
		return cached, nil
	}

	// One probe at a time: probes of the same image use the same container
	// name, and the one that waited finds the result in the cache.
	select {
	case probeSlot <- struct{}{}:
		defer func() { <-probeSlot }()
	case <-ctx.Done():
		return ImageInfo{}, fmt.Errorf("wait for another image probe: %w", ctx.Err())
	}
	if cached, ok := defaultProbeCache.get(cacheDir, cacheKey); ok {
		cached.ImageRef = imageRef
		return cached, nil
	}

	spec := containerapi.CreateSpec{
		Name:        "llama-toolchest-radconv-probe-" + shortID(cacheKey),
		Image:       imageRef,
		Entrypoint:  []string{"/bin/sh", "-c"},
		Cmd:         []string{probeShellScript},
		Labels:      map[string]string{LabelProbe: "1"},
		Init:        true,
		NetworkMode: "none",
	}
	useCPU(&spec, p)
	pctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	code, lines, err := runProbe(pctx, eng, spec)
	if err != nil {
		return ImageInfo{}, err
	}
	if code != 0 {
		return ImageInfo{}, fmt.Errorf("image probe failed (exit code %d):\n%s", code, strings.Join(lastLines(lines, 20), "\n"))
	}

	info := ParseProbeOutput(imageRef, cacheKey, lines)
	defaultProbeCache.set(cacheDir, cacheKey, info)
	return info, nil
}

// runProbe runs the probe container to its end and removes it in every case.
// It returns the exit code and the output.
func runProbe(ctx context.Context, eng radiance.Engine, spec containerapi.CreateSpec) (int, []string, error) {
	if err := eng.Remove(ctx, spec.Name, true); err != nil {
		return -1, nil, fmt.Errorf("remove old probe container: %w", err)
	}
	// By name, and before Create returns: an engine finishes a create whose
	// client went away.
	defer func() {
		if err := removeContainer(ctx, eng, spec.Name); err != nil {
			slog.Warn("could not remove the probe container of a Radiance image", "container", spec.Name, "error", err)
		}
	}()
	cid, err := eng.Create(ctx, spec)
	if err != nil {
		return -1, nil, fmt.Errorf("create probe container: %w", err)
	}
	if err := eng.Start(ctx, cid); err != nil {
		return -1, nil, fmt.Errorf("start probe container: %w", err)
	}
	code, err := eng.Wait(ctx, cid)
	if err != nil {
		return -1, nil, fmt.Errorf("wait for probe container: %w", err)
	}
	out, err := eng.Logs(ctx, cid, false, time.Time{})
	if err != nil {
		return -1, nil, fmt.Errorf("read the output of the probe container: %w", err)
	}
	var lines []string
	for line := range out {
		lines = append(lines, line)
	}
	// An output that was cut off must not get into the cache.
	return code, lines, ctx.Err()
}

// ParseProbeOutput parses the delimiter-framed stdout lines from
// probeShellScript into an ImageInfo.
func ParseProbeOutput(imageRef, digest string, lines []string) ImageInfo {
	info := ImageInfo{
		SchemaVersion: probeSchemaVersion,
		ImageRef:      imageRef,
		Digest:        digest,
		ProbedAt:      time.Now().UTC(),
	}
	const (
		secNone = iota
		secHelp
		secArchs
		secPlugins
		secRecipe
	)
	sec := secNone
	var helpLines []string
	var pluginLines []string
	var recipePath string
	var recipeLines []string
	archSeen := map[string]bool{}
	addArch := func(a string) {
		a = strings.TrimSpace(strings.TrimSuffix(a, ".so"))
		if a != "" && !archSeen[a] {
			archSeen[a] = true
			info.Architectures = append(info.Architectures, a)
		}
	}

	for _, line := range lines {
		trimmed := strings.TrimRight(line, "\r")
		switch {
		case trimmed == probeHelpStart:
			sec = secHelp
			continue
		case trimmed == probeHelpEnd:
			sec = secNone
			continue
		case trimmed == probeArchsStart:
			sec = secArchs
			continue
		case trimmed == probeArchsEnd:
			sec = secNone
			continue
		case trimmed == probePluginsStart:
			sec = secPlugins
			continue
		case trimmed == probePluginsEnd:
			sec = secNone
			continue
		case strings.HasPrefix(trimmed, probeRecipeStart) && strings.HasSuffix(trimmed, "==="):
			sec = secRecipe
			recipePath = strings.TrimSuffix(strings.TrimPrefix(trimmed, probeRecipeStart), "===")
			recipeLines = nil
			continue
		case trimmed == probeRecipeEnd:
			if recipePath != "" {
				name := filepath.Base(recipePath)
				content := strings.TrimRight(strings.Join(recipeLines, "\n"), "\n") + "\n"
				info.Recipes = append(info.Recipes, ParseStockRecipe(name, recipePath, content))
			}
			recipePath = ""
			recipeLines = nil
			sec = secNone
			continue
		}
		switch sec {
		case secHelp:
			helpLines = append(helpLines, trimmed)
		case secArchs:
			addArch(trimmed)
		case secPlugins:
			pluginLines = append(pluginLines, trimmed)
		case secRecipe:
			recipeLines = append(recipeLines, trimmed)
		}
	}

	if len(pluginLines) > 0 {
		archPlugins, quantizers := parseRadInfoPlugins(pluginLines)
		info.ArchPlugins = archPlugins
		info.Quantizers = quantizers
		for _, ap := range archPlugins {
			addArch(ap.Plugin)
			for _, mt := range ap.ModelTypes {
				addArch(mt)
			}
		}
	}

	info.ConvertHelp = strings.Join(helpLines, "\n")
	info.SupportsReuse = strings.Contains(info.ConvertHelp, "--reuse")
	info.SupportsCalib = strings.Contains(info.ConvertHelp, "$NAME") || strings.Contains(info.ConvertHelp, "--recipe")
	for _, r := range info.Recipes {
		if r.NeedsCalib {
			info.SupportsCalib = true
			break
		}
	}
	slices.Sort(info.Architectures)
	slices.Sort(info.Quantizers)
	slices.SortFunc(info.Recipes, func(a, b StockRecipe) int { return strings.Compare(a.Name, b.Name) })
	return info
}

// parseRadInfoPlugins parses `rad-info --plugins` output into architecture
// plugin descriptors and available quantizer names.
//
// Example lines:
//
//	30 hyv3             0.2.0    architecture  hyv3 @ (unquantised), hyv3 @ fp8, hyv3 @ gguf_ftype_15
//	31 hyv4flash        0.2.0    architecture  hyv4flash @ (unquantised)
//	75 libquant         0.2.0    quantizers    rtn gptq gptqsim cast awq autoround paroquant ggml m2xfp4 bf16x12
func parseRadInfoPlugins(lines []string) ([]ArchPluginInfo, []string) {
	var archs []ArchPluginInfo
	quantSeen := map[string]bool{}
	var quantizers []string
	for _, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "/") || strings.HasPrefix(line, "option ") || strings.HasPrefix(line, "I ") || strings.HasPrefix(line, "W ") || strings.HasPrefix(line, "E ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		// Column 0 must be a plugin index integer.
		isNum := true
		for _, r := range fields[0] {
			if r < '0' || r > '9' {
				isNum = false
				break
			}
		}
		if !isNum {
			continue
		}
		pluginName := fields[1]
		kind := fields[3]
		restIdx := strings.Index(line, kind)
		if restIdx < 0 {
			continue
		}
		rest := strings.TrimSpace(line[restIdx+len(kind):])
		switch kind {
		case "architecture":
			ap := ArchPluginInfo{Plugin: pluginName}
			mtSeen := map[string]bool{}
			fmtSeen := map[string]bool{}
			for _, item := range strings.Split(rest, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				if mt, fm, ok := strings.Cut(item, "@"); ok {
					mt = strings.TrimSpace(mt)
					fm = strings.TrimSpace(fm)
					if mt != "" && !mtSeen[mt] {
						mtSeen[mt] = true
						ap.ModelTypes = append(ap.ModelTypes, mt)
					}
					if fm != "" && !fmtSeen[fm] {
						fmtSeen[fm] = true
						ap.InputFormats = append(ap.InputFormats, fm)
					}
				}
			}
			archs = append(archs, ap)
		case "quantizers":
			for _, q := range strings.Fields(rest) {
				if !quantSeen[q] {
					quantSeen[q] = true
					quantizers = append(quantizers, q)
				}
			}
		}
	}
	return archs, quantizers
}

func shortID(id string) string {
	k := normalizeImageID(id)
	if len(k) > 12 {
		return k[:12]
	}
	if k == "" {
		return "img"
	}
	return k
}
