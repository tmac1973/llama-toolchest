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
	if code, err = eng.Wait(ctx, id); err != nil {
		return -1, nil, err
	}
	out, err := eng.Logs(ctx, id, false, time.Time{})
	if err != nil {
		return code, nil, fmt.Errorf("read the output: %w", err)
	}
	for line := range out {
		lines = append(lines, line)
	}
	return code, lines, ctx.Err()
}
