package radconvert

import (
	"context"
	"errors"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// containerCleanupTimeout bounds the removal of a container, the time that
// its program gets to stop included.
const containerCleanupTimeout = ctrStopTimeout + 10*time.Second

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
