package containerapi

import (
	"context"
	"time"
)

// keepFor is how long Cached uses an answer again.
const keepFor = time.Minute

// Cached is a Client that keeps the slow answers for a minute. Podman takes
// more than half a second for its version, for its info and, with many
// images, for their list, and an open page asks for them every few seconds.
type Cached struct {
	*Client
	version kept[Version]
	info    kept[EngineInfo]
	images  kept[[]taggedImage]
}

// NewCached returns a Cached that asks c.
func NewCached(c *Client) *Cached {
	return &Cached{Client: c, version: newKept(c.Version), info: newKept(c.Info), images: newKept(c.taggedImages)}
}

// Version is Client.Version, at most a minute old.
func (c *Cached) Version(ctx context.Context) (Version, error) { return c.version.get(ctx) }

// Info is Client.Info, at most a minute old.
func (c *Cached) Info(ctx context.Context) (EngineInfo, error) { return c.info.get(ctx) }

// ListImages is Client.ListImages, at most a minute old. It knows at once of
// what PullImage and RemoveImage change.
func (c *Cached) ListImages(ctx context.Context, repo string) ([]LocalImage, error) {
	all, err := c.images.get(ctx)
	if err != nil {
		return nil, err
	}
	return imagesOf(all, repo), nil
}

// PullImage is Client.PullImage.
func (c *Cached) PullImage(ctx context.Context, ref string, progress func(PullProgress)) error {
	defer c.images.forget()
	return c.Client.PullImage(ctx, ref, progress)
}

// RemoveImage is Client.RemoveImage.
func (c *Cached) RemoveImage(ctx context.Context, ref string) error {
	defer c.images.forget()
	return c.Client.RemoveImage(ctx, ref)
}

// kept is an answer of the engine that is used again for keepFor. An error
// is not kept.
type kept[T any] struct {
	read func(context.Context) (T, error)
	// turn has room for the one that reads or changes the fields below. The
	// others wait for its answer, so they do not all ask the engine.
	turn  chan struct{}
	at    time.Time
	value T
}

func newKept[T any](read func(context.Context) (T, error)) kept[T] {
	return kept[T]{read: read, turn: make(chan struct{}, 1)}
}

func (k *kept[T]) get(ctx context.Context) (T, error) {
	select {
	case k.turn <- struct{}{}:
	case <-ctx.Done():
		var none T
		return none, ctx.Err()
	}
	defer func() { <-k.turn }()
	if !k.at.IsZero() && time.Since(k.at) < keepFor {
		return k.value, nil
	}
	v, err := k.read(ctx)
	if err == nil {
		k.value, k.at = v, time.Now()
	}
	return v, err
}

func (k *kept[T]) forget() {
	k.turn <- struct{}{}
	k.at = time.Time{}
	<-k.turn
}
