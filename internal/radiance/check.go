package radiance

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// checkTimeout bounds a --check run, the pull not counted.
const checkTimeout = 120 * time.Second

// EnsureImage pulls ref unless the engine has it. logf (when not nil)
// gets progress lines: the pull's own messages, and each layer at every
// 10 % step.
func EnsureImage(ctx context.Context, eng Engine, ref string, logf func(string)) error {
	ok, err := eng.ImageExists(ctx, ref)
	if err != nil {
		return fmt.Errorf("look for image %s: %w", ref, err)
	}
	if ok {
		return nil
	}
	if logf == nil {
		logf = func(string) {}
	}
	logf("Pulling image " + ref)
	steps := map[string]int64{}
	err = eng.PullImage(ctx, ref, func(p containerapi.PullProgress) {
		if p.ID == "" {
			logf(p.Status)
			return
		}
		if p.Total <= 0 {
			return
		}
		step := p.Current * 10 / p.Total
		if last, seen := steps[p.ID]; seen && step <= last {
			return
		}
		steps[p.ID] = step
		logf(fmt.Sprintf("%s: layer %s %d%%", p.Status, p.ID, step*10))
	})
	if err != nil {
		return fmt.Errorf("pull image %s: %w", ref, err)
	}
	logf("Pulled image " + ref)
	return nil
}

// checkContainerName is the throwaway container of a config check.
func checkContainerName(id string) string { return ContainerName(id) + "-check" }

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
	name := checkContainerName(inst.ID)
	if err := m.eng.Remove(ctx, name, true); err != nil {
		return fmt.Errorf("remove old check container: %w", err)
	}
	cid, err := m.eng.Create(ctx, containerapi.CreateSpec{
		Name:        name,
		Image:       inst.Image,
		Cmd:         []string{"--config", checkPath, "--check"},
		Env:         []string{APIKeyEnv + "=check"},
		Labels:      map[string]string{LabelCheck: inst.ID},
		Init:        true,
		NetworkMode: "none",
		SecurityOpt: secOpts,
		Mounts:      mounts,
	})
	if err != nil {
		return fmt.Errorf("create check container: %w", err)
	}
	defer m.eng.Remove(context.WithoutCancel(ctx), cid, true)
	if err := m.eng.Start(ctx, cid); err != nil {
		return fmt.Errorf("start check container: %w", err)
	}
	code, err := m.eng.Wait(ctx, cid)
	if err != nil {
		return fmt.Errorf("config check: %w", err)
	}
	if code == 0 {
		return nil
	}
	var lines []string
	if ch, err := m.eng.Logs(ctx, cid, false, time.Time{}); err == nil {
		for l := range ch {
			lines = append(lines, l)
		}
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
