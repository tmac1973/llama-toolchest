package radconvert

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// ContainerUser returns the "uid:gid" string to pass on CreateSpec.User for
// containers that write to host/volume mounts. Radiance images set a non-root
// image USER (e.g. 65532:65532); on rootless Podman container UID 0 maps
// directly to the host user owning the mounts, so we pass "0:0" to override
// the image USER. On Docker or rootful Podman we run as toolchest's uid:gid.
func ContainerUser(p radiance.Placement) string {
	if p.KeepGroups {
		return "0:0"
	}
	return fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
}

type mountSpec struct {
	dir string
	ro  bool
}

// ConvertMounts builds the mounts for a rad-convert container:
//   - sourceDir (RO) at its own path
//   - optional draftDir (RO) at its own path (for --draft-model)
//   - recipeDir (RO) at its own path
//   - optional calibDir (RO) at its own path
//   - optional reuseDir (RO) at its own path
//   - stagingDir (RW) at its own path
func ConvertMounts(p radiance.Placement, sourceDir, draftDir, recipeDir, calibDir, reuseFile, stagingDir string) ([]containerapi.Mount, error) {
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return nil, fmt.Errorf("create staging dir: %w", err)
	}
	if err := os.MkdirAll(recipeDir, 0o755); err != nil {
		return nil, fmt.Errorf("create recipes dir: %w", err)
	}
	wanted := []mountSpec{
		{sourceDir, true},
		{recipeDir, true},
		{stagingDir, false},
	}
	if draftDir != "" {
		wanted = append(wanted, mountSpec{draftDir, true})
	}
	if calibDir != "" {
		wanted = append(wanted, mountSpec{calibDir, true})
	}
	if reuseFile != "" {
		wanted = append(wanted, mountSpec{filepath.Dir(reuseFile), true})
	}
	return buildDedupMounts(p, wanted)
}

// CalibKLDMounts builds the mounts for a calibration or KLD container:
//   - modelDir (RO): checkpoint dir or parent dir of the .rad file
//   - configDir (RO): throwaway YAML config directory
//   - optional corpusDir (RO): parent directory of the JSONL corpus file
//   - optional refDir (RO): existing KLD reference directory (for kld-ref)
//   - outDirs (RW): writable directories for calibration Hessians or KLD output
func CalibKLDMounts(p radiance.Placement, modelPath, configDir, corpusPath, refDir string, outDirs ...string) ([]containerapi.Mount, error) {
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}
	modelDir := modelPath
	if info, err := os.Stat(modelPath); err == nil && !info.IsDir() {
		modelDir = filepath.Dir(modelPath)
	}
	wanted := []mountSpec{
		{modelDir, true},
		{configDir, true},
	}
	for _, dir := range outDirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create output dir: %w", err)
		}
		wanted = append(wanted, mountSpec{dir, false})
	}
	if corpusPath != "" {
		wanted = append(wanted, mountSpec{filepath.Dir(corpusPath), true})
	}
	if refDir != "" {
		wanted = append(wanted, mountSpec{refDir, true})
	}
	return buildDedupMounts(p, wanted)
}

func buildDedupMounts(p radiance.Placement, wanted []mountSpec) ([]containerapi.Mount, error) {
	// Deduplicate by cleaned target path; if any entry needs RW, keep RW.
	order := []string{}
	roMap := map[string]bool{}
	for _, w := range wanted {
		if w.dir == "" {
			continue
		}
		clean := filepath.Clean(w.dir)
		if cur, seen := roMap[clean]; seen {
			roMap[clean] = cur && w.ro
			continue
		}
		order = append(order, clean)
		roMap[clean] = w.ro
	}
	out := make([]containerapi.Mount, 0, len(order))
	for _, dir := range order {
		m, err := p.MountAt(dir, dir, roMap[dir])
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, nil
}
