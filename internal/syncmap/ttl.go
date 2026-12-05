package syncmap

import "time"

// TTL is a cache: each value is kept with the time it was stored, and a
// read says how old it is. The caller decides how old is too old, so one
// cache can keep some values longer than others. Values are never removed;
// a newer Set replaces an old one. Its zero value is ready to use.
type TTL[K comparable, V any] struct {
	m   Map[K, ttlEntry[V]]
	now func() time.Time // nil: time.Now; tests set it
}

type ttlEntry[V any] struct {
	v  V
	at time.Time
}

func (c *TTL[K, V]) clock() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

// Lookup returns the value under k and its age, and whether there is one.
func (c *TTL[K, V]) Lookup(k K) (V, time.Duration, bool) {
	e, ok := c.m.Get(k)
	if !ok {
		var zero V
		return zero, 0, false
	}
	return e.v, c.clock().Sub(e.at), true
}

// Get returns the value under k when it is younger than maxAge.
func (c *TTL[K, V]) Get(k K, maxAge time.Duration) (V, bool) {
	v, age, ok := c.Lookup(k)
	if !ok || age >= maxAge {
		var zero V
		return zero, false
	}
	return v, true
}

// Set stores v under k, aged zero.
func (c *TTL[K, V]) Set(k K, v V) {
	c.m.Set(k, ttlEntry[V]{v: v, at: c.clock()})
}
