package jsonstore

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// SaveBestEffort writes v to path as indented JSON, atomically and with
// mode perm. It is for a state file that the app can lose: a failure is
// logged at Warn with msg and the path, and the caller goes on. It
// reports whether the file was written.
func SaveBestEffort(path string, v any, perm os.FileMode, msg string) bool {
	data, err := json.MarshalIndent(v, "", "  ")
	if err == nil {
		err = atomicfile.WriteMode(path, data, perm)
	}
	if err != nil {
		slog.Warn(msg, "path", path, "error", err)
		return false
	}
	return true
}

// LoadBestEffort reads the JSON file at path into v, for a state file
// that the app can lose. It reports whether v was set. A missing file
// gives false and logs nothing (a first start). A file that cannot be
// read or parsed is logged at Warn with msg and the path, and gives
// false. On false, v is left as it was, so the caller starts empty.
func LoadBestEffort[T any](path string, v *T, msg string) bool {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	var got T
	if err == nil {
		err = json.Unmarshal(data, &got)
	}
	if err != nil {
		slog.Warn(msg, "path", path, "error", err)
		return false
	}
	*v = got
	return true
}
