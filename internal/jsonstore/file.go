package jsonstore

import (
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/readonly"
)

// File is a store file held in memory: D is the whole file, read at Open
// and written after each change. Its methods take the lock, so a store
// built on it needs no mutex of its own.
type File[D any] struct {
	path string
	what string
	// readOnly, when set, is why the file must not be written: it could
	// not be read or parsed, or a newer version wrote it.
	readOnly string

	mu   sync.RWMutex
	data D
}

// Open reads the file at path into empty, which holds the schema version
// the build writes, and returns it as a File. It does not fail: a missing
// file is the empty store, and a file that cannot be read or parsed, or
// is of a newer schema version, gives a read-only File (ReadOnlyReason).
// Nothing is written until the first Update. what names the store in
// messages ("fork settings").
func Open[D any](path, what string, version int, empty D) *File[D] {
	return OpenUpgrading(path, what, version, empty, nil)
}

// OpenUpgrading is Open for a store that can read its older schema
// versions: upgrade gets the data of an older file, read as the current
// type, and changes it to version (the schema version field included).
// The upgraded data is written at the next Update, not at open. An error
// from upgrade gives a read-only File.
func OpenUpgrading[D any](path, what string, version int, empty D, upgrade func(from int, d *D) error) *File[D] {
	f := &File[D]{path: path, what: what, data: empty}
	f.readOnly = load(path, what, version, &f.data, upgrade)
	return f
}

// ReadOnlyReason says why the store does not save, in plain words for the
// page; "" when it saves.
func (f *File[D]) ReadOnlyReason() string { return f.readOnly }

// Fix changes the data in memory without saving it, for what a store
// corrects after Open and before it is shared.
func (f *File[D]) Fix(fn func(*D)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.data)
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
// fails, the change stays in memory and the error is returned. A
// read-only File refuses before fn runs, with an error that matches
// ErrReadOnly and gives the reason.
func (f *File[D]) Update(fn func(*D) error) error {
	if err := readonly.Check(f.readOnly, ErrReadOnly); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := fn(&f.data); err != nil {
		return err
	}
	return Save(f.path, f.what, f.data)
}
