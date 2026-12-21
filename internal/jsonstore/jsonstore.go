// Package jsonstore keeps the versioned JSON files of the generation,
// fork, endpoint and Radiance stores: one object with a "schema_version"
// field, written with mode 0600 because items can hold environment
// values and API keys. File holds a store's data with its lock, and List
// does the ID-keyed work on one slice of it.
//
// A file that cannot be read, cannot be parsed or was written by a newer
// version does not stop the store: it opens read-only, with the reason,
// and refuses to save, so that nothing overwrites the file on disk. The
// model registry and the build records use the same guard (package
// readonly).
//
// SaveBestEffort and LoadBestEffort are for the small state files that
// the app can lose (the running downloads, the remembered endpoint
// model details, the default model): no schema guard, and a failure is
// logged and the app goes on, empty.
package jsonstore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/readonly"
)

// ErrReadOnly matches the refusal of a store opened read-only.
var ErrReadOnly = errors.New("store is read-only")

// load reads the file at path into v and returns why the store must be
// read-only, or "" when it may save. v must hold the empty store; it is
// left as it is for a missing file (a first start), and for a file that
// could not be read or parsed. A file of a newer schema version is read
// as far as this build knows it. what names the store ("fork settings").
// upgrade, when not nil, takes a file of an older schema version: the
// file is read into v and upgrade changes it to the current version. Its
// error makes the store read-only. Without upgrade an older file is
// refused.
func load[D any](path, what string, version int, v *D, upgrade func(from int, d *D) error) string {
	file := filepath.Base(path)
	subject := capitalize(what)
	raw, err := os.ReadFile(path)
	if err != nil {
		return readonly.ReadReason(file, subject, err)
	}
	var head struct {
		SchemaVersion int `json:"schema_version"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return readonly.ParseReason(file, subject, err)
	}
	if head.SchemaVersion < version && upgrade == nil {
		return readonly.ParseReason(file, subject,
			fmt.Errorf("schema version %d; this build reads version %d", head.SchemaVersion, version))
	}
	// Into a copy, so that a file that fails half way leaves v empty.
	got := *v
	if err := json.Unmarshal(raw, &got); err != nil {
		return readonly.ParseReason(file, subject, err)
	}
	if head.SchemaVersion < version {
		if err := upgrade(head.SchemaVersion, &got); err != nil {
			return readonly.ParseReason(file, subject,
				fmt.Errorf("upgrading schema version %d to %d: %w", head.SchemaVersion, version, err))
		}
	}
	*v = got
	if head.SchemaVersion > version {
		return readonly.NewerReason(file, subject, head.SchemaVersion, version)
	}
	return ""
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// Save writes v to path, creating its folder. what names the store in
// errors ("fork settings").
func Save(path, what string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("saving %s: %w", what, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("saving %s: %w", what, err)
	}
	if err := atomicfile.WriteMode(path, raw, 0o600); err != nil {
		return fmt.Errorf("saving %s to %s: %w", what, path, err)
	}
	return nil
}
