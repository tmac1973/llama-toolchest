package api

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/syncmap"
)

const (
	// imageTagsTTL is how long the list of an engine's published images is
	// kept, and imageTagsRetry how long a failed read of it is.
	imageTagsTTL   = 10 * time.Minute
	imageTagsRetry = time.Minute
)

var errImageTagsUnread = errors.New("no answer yet")

// imageTags keeps the list of an engine's published images, which is read
// from their registry. Its zero value is ready to use.
type imageTags[T any] struct {
	mu   sync.Mutex
	last syncmap.TTL[struct{}, imageTagsRead[T]]
	// aged is added to the age of the last read. Only tests set it.
	aged time.Duration
	// reading is closed when the read in progress ends; nil while none is.
	reading chan struct{}
}

// imageTagsRead is a read that ended: the list, or why it failed.
type imageTagsRead[T any] struct {
	list []T
	err  error
}

// radianceTagCache is Radiance's list, as the Server has it. Those of the
// managed engines are in managedEngine.
type radianceTagCache = imageTags[containerapi.Tag]

// get gives the list. An old one is read again in the background with
// read, and the call waits at most wait for that: with 0 it gives what is
// known. So a machine that is offline does not wait at each refresh of a
// page.
func (c *imageTags[T]) get(ctx context.Context, wait time.Duration, read func(context.Context) ([]T, error)) ([]T, error) {
	last, reading := c.known(read)
	if reading != nil && wait > 0 {
		timeout := time.NewTimer(wait)
		defer timeout.Stop()
		select {
		case <-reading:
		case <-timeout.C:
		case <-ctx.Done():
		}
		last, _ = c.known(read)
	}
	return slices.Clone(last.list), last.err
}

// known is the last read, and while that is old, the channel that closes
// when the next one ends. It starts that one when none is in progress.
func (c *imageTags[T]) known(read func(context.Context) ([]T, error)) (last imageTagsRead[T], reading <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	last, age, ok := c.last.Lookup(struct{}{})
	if !ok {
		last.err = errImageTagsUnread
	}
	keep := imageTagsTTL
	if last.err != nil {
		keep = imageTagsRetry
	}
	if ok && age+c.aged < keep {
		return last, nil
	}
	if c.reading == nil {
		c.reading = make(chan struct{})
		go func() {
			list, err := read(context.Background())
			c.mu.Lock()
			defer c.mu.Unlock()
			c.last.Set(struct{}{}, imageTagsRead[T]{list, err})
			c.aged = 0
			close(c.reading)
			c.reading = nil
		}()
	}
	return last, c.reading
}
