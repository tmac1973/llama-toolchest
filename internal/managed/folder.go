package managed

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/instancestore"
)

// Folders are the folders of an engine's instances. The value is the name
// of the engine's folder below the data folder, such as "basalt".
type Folders string

// Dir is an instance's folder, <data>/<engine>/<id>.
func (f Folders) Dir(dataDir, id string) string {
	return filepath.Join(dataDir, string(f), id)
}

// RemoveDir deletes an instance's folder. A store file that was edited by
// hand can have an instance "..", whose folder would be the data folder,
// so it refuses a name that the store refuses.
func (f Folders) RemoveDir(dataDir, id string) error {
	if err := instancestore.ValidateID(id); err != nil {
		return err
	}
	return os.RemoveAll(f.Dir(dataDir, id))
}

// MoveDir gives an instance's folder to its new name; an instance that
// never ran has none. It does not replace a folder that is there already.
// The container must not run.
func (f Folders) MoveDir(dataDir, oldID, newID string) error {
	if err := errors.Join(instancestore.ValidateID(oldID), instancestore.ValidateID(newID)); err != nil {
		return err
	}
	if _, err := os.Lstat(f.Dir(dataDir, newID)); err == nil {
		return fmt.Errorf("the folder %s exists already", f.Dir(dataDir, newID))
	}
	err := os.Rename(f.Dir(dataDir, oldID), f.Dir(dataDir, newID))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// WriteFolder writes files into the folder dir, all for the user uid and
// gid only. uid -1 leaves the owner as it is.
func WriteFolder(dir string, files map[string][]byte, uid, gid int) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// The folder may be an old one with another mode.
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	owned := []string{dir}
	for name, data := range files {
		p := filepath.Join(dir, name)
		if err := atomicfile.WriteMode(p, data, 0o600); err != nil {
			return err
		}
		owned = append(owned, p)
	}
	if uid == -1 {
		return nil
	}
	for _, p := range owned {
		if err := os.Lchown(p, uid, gid); err != nil {
			return err
		}
	}
	return nil
}
