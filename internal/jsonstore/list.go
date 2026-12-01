package jsonstore

import (
	"fmt"
	"slices"
)

// List does the ID-keyed work on one slice of a store file: copy, find,
// add, replace and delete. It holds no data and takes no lock; call it
// inside File.View or File.Update with the slice.
//
// Items go in and out as deep copies (Clone), so a caller changing one
// never writes into memory another goroutine reads.
type List[T any] struct {
	// Name names an item in errors: "fork instance" gives
	// `fork instance "x": not found`.
	Name string
	// ID is an item's key.
	ID func(T) string
	// Clone returns a deep copy of an item.
	Clone func(T) T
	// NotFound and Taken are the store's own errors, wrapped when no item
	// has the ID, or one already has it on Add.
	NotFound, Taken error
}

// All returns copies of all items.
func (l List[T]) All(items []T) []T {
	out := make([]T, len(items))
	for i, it := range items {
		out[i] = l.Clone(it)
	}
	return out
}

// Index returns the position of the item with id, or -1.
func (l List[T]) Index(items []T, id string) int {
	return slices.IndexFunc(items, func(it T) bool { return l.ID(it) == id })
}

// Get returns a copy of the item with id.
func (l List[T]) Get(items []T, id string) (T, error) {
	if i := l.Index(items, id); i >= 0 {
		return l.Clone(items[i]), nil
	}
	var zero T
	return zero, l.NotFoundErr(id)
}

// Add appends a copy of it. Its ID must be free.
func (l List[T]) Add(items *[]T, it T) error {
	if l.Index(*items, l.ID(it)) >= 0 {
		return l.TakenErr(l.ID(it))
	}
	*items = append(*items, l.Clone(it))
	return nil
}

// Replace puts a copy of it in place of the item with its ID.
func (l List[T]) Replace(items *[]T, it T) error {
	i := l.Index(*items, l.ID(it))
	if i < 0 {
		return l.NotFoundErr(l.ID(it))
	}
	(*items)[i] = l.Clone(it)
	return nil
}

// Put replaces the item with its ID, or appends it when there is none.
func (l List[T]) Put(items *[]T, it T) {
	if i := l.Index(*items, l.ID(it)); i >= 0 {
		(*items)[i] = l.Clone(it)
		return
	}
	*items = append(*items, l.Clone(it))
}

// Edit changes the item with id through fn, on a copy that replaces it
// when fn is done.
func (l List[T]) Edit(items *[]T, id string, fn func(*T)) error {
	i := l.Index(*items, id)
	if i < 0 {
		return l.NotFoundErr(id)
	}
	it := l.Clone((*items)[i])
	fn(&it)
	(*items)[i] = it
	return nil
}

// Delete removes the item with id.
func (l List[T]) Delete(items *[]T, id string) error {
	i := l.Index(*items, id)
	if i < 0 {
		return l.NotFoundErr(id)
	}
	*items = slices.Delete(*items, i, i+1)
	return nil
}

// NotFoundErr is the error for an id no item has.
func (l List[T]) NotFoundErr(id string) error {
	return fmt.Errorf("%s %q: %w", l.Name, id, l.NotFound)
}

// TakenErr is the error for an id an item already has.
func (l List[T]) TakenErr(id string) error {
	return fmt.Errorf("%s %q: %w", l.Name, id, l.Taken)
}
