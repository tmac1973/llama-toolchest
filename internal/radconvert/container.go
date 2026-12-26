package radconvert

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// containerCleanupTimeout bounds the removal of a container, the time that
// its program gets to stop included.
const containerCleanupTimeout = ctrStopTimeout + 10*time.Second

// logDrainTimeout is how long the rest of a container's output may take after
// its program ended. A variable, so that a test can shorten it.
var logDrainTimeout = 2 * time.Second

// removeContainer stops and removes a container, by name or ID, also when
// ctx has ended. No error for one that does not exist.
func removeContainer(ctx context.Context, eng radiance.Engine, ref string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), containerCleanupTimeout)
	defer cancel()
	stopErr := eng.Stop(ctx, ref, ctrStopTimeout)
	if err := eng.Remove(ctx, ref, true); err != nil {
		// A forced removal stops the container too, so a failed stop counts
		// only here.
		return errors.Join(stopErr, err)
	}
	return nil
}

// jobContainer is the part of the spec that all containers of a job share.
// suffix tells them apart.
func jobContainer(job Job, suffix string, p radiance.Placement, mounts []containerapi.Mount) containerapi.CreateSpec {
	return containerapi.CreateSpec{
		Name:        "llama-toolchest-radconv-" + job.ID + suffix,
		Image:       job.Image,
		User:        ContainerUser(p),
		Labels:      map[string]string{LabelJob: job.ID},
		Init:        true,
		NetworkMode: "none",
		Mounts:      mounts,
	}
}

// useGPUs gives a container the job's GPUs, with the same access that a
// Radiance instance has.
func useGPUs(spec *containerapi.CreateSpec, p radiance.Placement, jobGPUs []int, hostGPUs []monitor.GPUInfo) error {
	// Without readings of the host's GPUs, their numbers have to do.
	devs := joinInts(jobGPUs)
	if len(hostGPUs) > 0 {
		var err error
		if devs, err = radiance.ROCrDevices(radiance.Instance{GPUs: jobGPUs}, hostGPUs); err != nil {
			return err
		}
	}
	seccomp, err := p.SeccompOpt()
	if err != nil {
		return err
	}
	spec.Env = append(spec.Env, "ROCR_VISIBLE_DEVICES="+devs)
	spec.SecurityOpt = append(spec.SecurityOpt, seccomp)
	spec.MemlockUnlimited = true
	p.GPUAccess(spec)
	return nil
}

// useCPU is for a container without a GPU.
func useCPU(spec *containerapi.CreateSpec, p radiance.Placement) {
	if p.LabelDisable {
		spec.SecurityOpt = append(spec.SecurityOpt, "label=disable")
	}
}

func joinInts(ns []int) string {
	parts := make([]string, len(ns))
	for i, n := range ns {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ",")
}

// runContainer runs a container of the active job to its end, copies its
// output to logf, and removes it in every case.
func (r *Runner) runContainer(ctx context.Context, spec containerapi.CreateSpec, logf func(string)) error {
	if err := r.eng.Remove(ctx, spec.Name, true); err != nil {
		return fmt.Errorf("remove the old container %s: %w", spec.Name, err)
	}
	// By name, and before Create returns: an engine finishes a create whose
	// client went away.
	defer func() {
		if err := removeContainer(ctx, r.eng, spec.Name); err != nil {
			slog.Warn("could not remove a Radiance converter container, which can still hold a GPU", "container", spec.Name, "error", err)
			logf(fmt.Sprintf("[llama-toolchest] Could not remove the container %s, which can still hold a GPU: %v", spec.Name, err))
		}
	}()
	cid, err := r.eng.Create(ctx, spec)
	if err != nil {
		return fmt.Errorf("create container %s: %w", spec.Name, err)
	}
	if err := r.eng.Start(ctx, cid); err != nil {
		return fmt.Errorf("start container %s: %w", spec.Name, err)
	}

	output := r.followOutput(ctx, spec.Name, cid, logf)
	code, err := r.eng.Wait(ctx, cid)
	tail := output()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err != nil:
		return fmt.Errorf("wait for %s: %w", spec.Name, err)
	case code != 0:
		return tail.exitError(spec.Name, code)
	}
	return nil
}

// followOutput copies a container's output to logf in the background. The
// function it returns waits for the end of the output, but not for long, and
// gives its last lines. Nothing writes to logf after that.
func (r *Runner) followOutput(ctx context.Context, name, cid string, logf func(string)) func() *outputTail {
	tail := &outputTail{}
	ctx, stop := context.WithCancel(ctx)
	lines, err := r.eng.Logs(ctx, cid, true, time.Time{})
	if err != nil {
		stop()
		if !errors.Is(err, context.Canceled) {
			slog.Warn("could not read the output of a Radiance converter container", "container", name, "error", err)
			logf(fmt.Sprintf("[llama-toolchest] Could not read the output of the container %s: %v", name, err))
		}
		return func() *outputTail { return tail }
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case line, ok := <-lines:
				if !ok {
					return
				}
				logf(line)
				tail.add(line)
			case <-ctx.Done():
				return
			}
		}
	}()
	return func() *outputTail {
		select {
		case <-done:
		case <-time.After(logDrainTimeout):
		}
		stop()
		<-done
		return tail
	}
}

// outputTail keeps the end of a container's output: the last lines, and the
// last ones that look like the reason for a failure.
type outputTail struct {
	lines     []string
	important []string
	// afterDidNotFit is set for the line that follows a "DID NOT FIT", which
	// has the details.
	afterDidNotFit bool
}

func (o *outputTail) add(line string) {
	o.lines = lastLines(append(o.lines, line), 15)
	line = strings.TrimSpace(line)
	didNotFit := strings.Contains(line, "DID NOT FIT")
	if didNotFit || o.afterDidNotFit || looksLikeError(line) {
		o.important = lastLines(append(o.important, line), 12)
	}
	o.afterDidNotFit = didNotFit
}

func looksLikeError(line string) bool {
	if strings.HasPrefix(line, "E ") || strings.HasPrefix(line, "W ") || strings.HasPrefix(line, "radiance:") {
		return true
	}
	lower := strings.ToLower(line)
	return strings.Contains(lower, "error") ||
		strings.Contains(lower, "fatal") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "convert it to a container")
}

func lastLines(lines []string, n int) []string {
	return lines[max(0, len(lines)-n):]
}

// exitError is the error of a container that ended with an exit code.
func (o *outputTail) exitError(name string, code int) error {
	lines := o.important
	if len(lines) == 0 {
		lines = o.lines
	}
	msg := fmt.Sprintf("container %s exited with code %d", name, code)
	if len(lines) > 0 {
		msg += ":\n" + strings.Join(lines, "\n")
	}
	return errors.New(msg)
}
