// Package syncmap is a map guarded by a mutex. Its zero value is ready to
// use, so a struct can hold one without making the map first.
package syncmap

import "sync"

// Map is a map[K]V that is safe for use by several goroutines.
type Map[K comparable, V any] struct {
	mu sync.Mutex
	m  map[K]V
}

// Get returns the value under k, and whether there is one.
func (m *Map[K, V]) Get(k K) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.m[k]
	return v, ok
}

// Set stores v under k.
func (m *Map[K, V]) Set(k K, v V) {
	m.Swap(k, v)
}

// Swap stores v under k and returns the value that was there, and
// whether there was one.
func (m *Map[K, V]) Swap(k K, v V) (V, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.m == nil {
		m.m = map[K]V{}
	}
	prev, ok := m.m[k]
	m.m[k] = v
	return prev, ok
}

// GetOrSet returns the value under k. When there is none, it stores
// mk() under k first. mk runs with the map locked, so it must not call
// the map.
func (m *Map[K, V]) GetOrSet(k K, mk func() V) V {
	m.mu.Lock()
	defer m.mu.Unlock()
	if v, ok := m.m[k]; ok {
		return v
	}
	if m.m == nil {
		m.m = map[K]V{}
	}
	v := mk()
	m.m[k] = v
	return v
}

// Delete removes k.
func (m *Map[K, V]) Delete(k K) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.m, k)
}

// Values returns a copy of the values, in no set order.
func (m *Map[K, V]) Values() []V {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]V, 0, len(m.m))
	for _, v := range m.m {
		out = append(out, v)
	}
	return out
}

// DeleteFunc removes each entry for which del returns true. del runs with
// the map locked, so it must not call the map.
func (m *Map[K, V]) DeleteFunc(del func(K, V) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.m {
		if del(k, v) {
			delete(m.m, k)
		}
	}
}
