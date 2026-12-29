package containerrun

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
)

// ErrNotRemoved is RunToEnd's error when only the removal failed. The exit
// code and the output are complete then.
var ErrNotRemoved = errors.New("remove the container")

// RunToEnd runs a throwaway container until its program ends, and removes
// it in every case, also when ctx ends. A container of the same name that
// is left from before is removed first. The image must be there already.
//
// It returns the exit code and the output. The code is -1 when the program
// did not run to its end; err then says why. With any other code, err is
// about the output or the removal.
func RunToEnd(ctx context.Context, eng Engine, spec containerapi.CreateSpec) (code int, lines []string, err error) {
	return RunToEndLines(ctx, eng, spec, nil)
}

// RunToEndLines is RunToEnd for a program that takes long: onLine gets each
// line of its output while it runs. It gets every line once, one at a time,
// and none after RunToEndLines has returned.
func RunToEndLines(ctx context.Context, eng Engine, spec containerapi.CreateSpec, onLine func(line string)) (code int, lines []string, err error) {
	if err := eng.Remove(ctx, spec.Name, true); err != nil {
		return -1, nil, fmt.Errorf("remove an old container: %w", err)
	}
	// By name, and before Create returns: an engine finishes a create
	// whose client went away.
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
		defer cancel()
		if rmErr := eng.Remove(ctx, spec.Name, true); rmErr != nil && err == nil {
			err = fmt.Errorf("%w: %w", ErrNotRemoved, rmErr)
		}
	}()
	id, err := eng.Create(ctx, spec)
	if err != nil {
		return -1, nil, fmt.Errorf("create container: %w", err)
	}
	if err := eng.Start(ctx, id); err != nil {
		return -1, nil, fmt.Errorf("start container: %w", err)
	}
	finish := followLines(ctx, eng, id, onLine)
	if code, err = eng.Wait(ctx, id); err != nil {
		finish(0)
		return -1, nil, err
	}
	seen := finish(logDrainTimeout)
	out, err := eng.Logs(ctx, id, false, time.Time{})
	if err != nil {
		return code, nil, fmt.Errorf("read the output: %w", err)
	}
	for line := range out {
		lines = append(lines, line)
		if onLine != nil && len(lines) > seen {
			onLine(line) // the stream ended before this line
		}
	}
	return code, lines, ctx.Err()
}

// followLines gives the output of a running container to onLine. finish
// waits up to grace for its end, stops it, and returns how many lines onLine
// got. A stream that does not start is no error: the caller reads the whole
// output at the end.
func followLines(ctx context.Context, eng Engine, id string, onLine func(string)) (finish func(grace time.Duration) int) {
	if onLine == nil {
		return func(time.Duration) int { return 0 }
	}
	ctx, cancel := context.WithCancel(ctx)
	stream, err := eng.Logs(ctx, id, true, time.Time{})
	if err != nil {
		cancel()
		return func(time.Duration) int { return 0 }
	}
	n := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case line, ok := <-stream:
				if !ok {
					return
				}
				onLine(line)
				n++
			case <-ctx.Done():
				return
			}
		}
	}()
	return func(grace time.Duration) int {
		select {
		case <-done:
		case <-time.After(grace):
		}
		cancel()
		<-done
		return n
	}
}
