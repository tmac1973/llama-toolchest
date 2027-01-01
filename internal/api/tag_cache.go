package api

import (
	"context"
	"errors"
	"maps"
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

// imageDigestKeep is how long the digest of an image that nothing asks for
// is kept.
const imageDigestKeep = time.Hour

// imageDigests keeps the digest that a registry has under the name of each
// image, with the rules of imageTags. read asks the registry; without it,
// as in most tests, no digest is known.
type imageDigests struct {
	read func(ctx context.Context, image string) (string, error)

	mu      sync.Mutex
	byImage map[string]*imageDigest
}

type imageDigest struct {
	imageTags[string]
	asked time.Time
}

// get gives the digest of an image, as imageTags.get gives a list.
func (c *imageDigests) get(ctx context.Context, image string, wait time.Duration) (string, error) {
	if c.read == nil {
		return "", errImageTagsUnread
	}
	now := time.Now()
	c.mu.Lock()
	maps.DeleteFunc(c.byImage, func(_ string, d *imageDigest) bool { return now.Sub(d.asked) > imageDigestKeep })
	d := c.byImage[image]
	if d == nil {
		d = &imageDigest{}
		if c.byImage == nil {
			c.byImage = map[string]*imageDigest{}
		}
		c.byImage[image] = d
	}
	d.asked = now
	c.mu.Unlock()
	list, err := d.imageTags.get(ctx, wait, func(ctx context.Context) ([]string, error) {
		digest, err := c.read(ctx, image)
		return []string{digest}, err
	})
	if err != nil {
		return "", err
	}
	return list[0], nil
}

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
