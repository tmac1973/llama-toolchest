package jsonstore

import "sync"

// File is a store file held in memory: D is the whole file, read with
// Load and written with Save after each change. Its methods take the
// lock, so a store built on it needs no mutex of its own.
type File[D any] struct {
	path string
	what string

	mu   sync.RWMutex
	data D
}

// Open reads the file at path into empty, which holds the schema version
// the build writes, and returns it as a File. A missing file is the empty
// store; nothing is written until the first Update. what names the store
// in save errors ("fork store").
func Open[D any](path, what string, version int, empty D) (*File[D], error) {
	if err := Load(path, version, &empty); err != nil {
		return nil, err
	}
	return New(path, what, empty), nil
}

// New returns a File holding data, for a store that changes the data
// after Load and before it is shared.
func New[D any](path, what string, data D) *File[D] {
	return &File[D]{path: path, what: what, data: data}
}

// View calls fn with the data under the read lock. fn must not change
// the data or keep a reference to it.
func (f *File[D]) View(fn func(*D)) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	fn(&f.data)
}

// Update calls fn with the data under the write lock and saves the file
// when fn returns nil. fn's error is returned as it is, with nothing
// saved; fn must then leave the data as it found it. When the save
// fails, the change stays in memory and the error is returned.
func (f *File[D]) Update(fn func(*D) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := fn(&f.data); err != nil {
		return err
	}
	return Save(f.path, f.what, f.data)
}
