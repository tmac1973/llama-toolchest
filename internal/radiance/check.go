package radiance

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/containerrun"
)

// checkTimeout bounds a --check run, the pull not counted.
const checkTimeout = 120 * time.Second

// EnsureImage pulls ref unless the engine has it; see
// containerapi.EnsureImage.
func EnsureImage(ctx context.Context, eng Engine, ref string, logf func(string)) error {
	return containerapi.EnsureImage(ctx, eng, ref, logf)
}

// checkContainerName is the throwaway container of a config check. An
// instance ID cannot give the name of another instance's container.
func checkContainerName(id string) string { return "llama-toolchest-check-radiance-" + id }

// Check runs `radiance --check` on the instance's config in a throwaway
// container with the same image and mounts, but no GPUs and no network.
// It pulls the image first when needed. A config Radiance refuses gives
// an error with the last 20 lines of its output.
func (m *Manager) Check(ctx context.Context, inst Instance, p Placement) error {
	if err := EnsureImage(ctx, m.eng, inst.Image, m.logf(inst.ID)); err != nil {
		return err
	}
	config, err := p.Config(inst)
	if err != nil {
		return err
	}
	mounts, err := p.mounts(inst.ID)
	if err != nil {
		return err
	}
	secOpts, err := p.securityOpts(Instance{})
	if err != nil {
		return err
	}
	dir := ConfigDir(p.DataDir, inst.ID)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	checkPath := filepath.Join(dir, "radiance.check.yaml")
	if err := os.WriteFile(checkPath, config, 0o644); err != nil {
		return err
	}
	defer os.Remove(checkPath)

	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	code, lines, err := containerrun.RunToEnd(ctx, m.eng, containerapi.CreateSpec{
		Name:        checkContainerName(inst.ID),
		Image:       inst.Image,
		Cmd:         []string{"--config", checkPath, "--check"},
		Env:         append(slices.Clone(inst.Env), APIKeyEnv+"=check"),
		Labels:      map[string]string{LabelCheck: inst.ID},
		Init:        true,
		NetworkMode: "none",
		SecurityOpt: secOpts,
		Mounts:      mounts,
	})
	if code < 0 {
		return fmt.Errorf("config check: %w", err)
	}
	if err != nil {
		// The exit code is Radiance's answer all the same.
		slog.Warn("a Radiance config check did not end cleanly", "instance", inst.ID, "error", err)
	}
	if code == 0 {
		return nil
	}
	return fmt.Errorf("Radiance refused the config (exit code %d):\n%s", code, strings.Join(lastN(lines, 20), "\n"))
}

// lastN returns the last n items of s.
func lastN(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}
