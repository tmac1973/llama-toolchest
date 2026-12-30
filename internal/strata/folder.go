package strata

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/instancestore"
)

// An instance's folder, <data>/strata/<id>, has its run config, the links to
// its model files, and what Strata writes while it runs. Prepare makes a new
// one beside it, and Commit puts that in its place. An instance ID may not
// have a "+", so these names are free.
const (
	prepareSuffix = "+prepare"
	oldSuffix     = "+old"
)

// The files and folders in an instance's folder that toolchest makes.
const (
	linksDir  = "model"
	strataDir = "Strata-data" // the prepared folder is mounted here
	binDir    = "bin"         // only during the prepare
	// profileFile has the name of the run config, settingsFile says which
	// settings it was made from (settingsHash).
	profileFile  = "install/profile"
	settingsFile = "install/settings"
	// partialFile has the name of the prepared folder that a prepare makes,
	// so that it is found when toolchest is killed.
	partialFile = "new-folder"
)

// settingsHash is a hash of the settings that a prepare depends on.
func settingsHash(inst Instance) string {
	m := inst.Model
	m.Name, m.Prepared, m.Parallel = "", "", inst.Parallel()
	text, _ := json.Marshal(struct {
		GPUs      []int
		Image     string
		Model     Model
		SetupArgs string
		Env       []string
	}{inst.GPUs, inst.Image, m, inst.SetupArgs, inst.Env})
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// NeedsPrepare reports whether a change from old to now needs a new Prepare.
// The other settings only belong to toolchest or to the container.
func NeedsPrepare(old, now Instance) bool { return settingsHash(old) != settingsHash(now) }

// CheckFiles checks what an instance needs to start: its model files as they
// were when Strata looked at them, their links, its folder and its prepared
// files. A save of the instance makes everything but the model files again.
func CheckFiles(inst Instance, dataDir, modelsDir string) error {
	root, err := filepath.EvalSymlinks(modelsDir)
	if err != nil {
		return fmt.Errorf("the models folder cannot be read: %w", err)
	}
	links := map[string]string{}
	for _, f := range inst.Model.Files {
		if links[linkName(f)], err = containerPath(root, f.Path); err != nil {
			return err
		}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(f.Path))); err != nil {
			return err
		} else if info.Size() != f.Size {
			return fmt.Errorf("the file %s has changed. Save the instance again, so that Strata looks at it", f.Path)
		}
	}
	files, err := PreparedDir(modelsDir, inst.Model.Prepared)
	if err == nil {
		var info os.FileInfo
		if info, err = os.Stat(files); err == nil && !info.IsDir() {
			err = os.ErrNotExist
		}
	}
	if err != nil {
		return errors.New("the prepared files are missing. Save the instance again to make them")
	}
	dir, err := folderOf(dataDir, inst.ID)
	if err != nil {
		return err
	}
	if _, err := profileName(dir); err != nil {
		return fmt.Errorf("%w. Save the instance again", err)
	}
	for name, target := range links {
		if link, err := os.Readlink(filepath.Join(dir, linksDir, filepath.FromSlash(name))); err != nil || link != target {
			return fmt.Errorf("the link to the file %s is not right. Save the instance again", name)
		}
	}
	return nil
}

// madeFor reports whether the folder dir was prepared with the settings of
// an instance.
func madeFor(dir string, inst Instance) bool {
	text, err := os.ReadFile(filepath.Join(dir, settingsFile))
	return err == nil && string(text) == settingsHash(inst)
}

// folderOf is an instance's folder. A store file that was edited by hand can
// have an instance "..", whose folder would be the data folder, so it refuses
// a name that the store refuses.
func folderOf(dataDir, id string) (string, error) {
	return Folders.Dir(dataDir, id), instancestore.ValidateID(id)
}

// Commit puts the folder that Prepare made in the place of the instance's
// folder. The container must not run. The old folder stays until DropOld;
// Undo puts it back.
func Commit(dataDir, id string) error {
	if err := DropOld(dataDir, id); err != nil {
		return err
	}
	dir := Folders.Dir(dataDir, id)
	if err := os.Rename(dir, dir+oldSuffix); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(dir+prepareSuffix, dir); err != nil {
		if back := os.Rename(dir+oldSuffix, dir); back != nil && !errors.Is(back, os.ErrNotExist) {
			err = errors.Join(err, back)
		}
		return err
	}
	return nil
}

// Undo takes back a Commit. An instance that had no folder has none again.
func Undo(dataDir, id string) error {
	dir, err := folderOf(dataDir, id)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Rename(dir+oldSuffix, dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// DropOld deletes the folder that Commit kept, when the store has the change.
func DropOld(dataDir, id string) error {
	dir, err := folderOf(dataDir, id)
	if err != nil {
		return err
	}
	return os.RemoveAll(dir + oldSuffix)
}

// Discard deletes the folder that Prepare made, with the prepared folder that
// was not finished. The prepare's container must be gone.
func Discard(dataDir, modelsDir, id string) error {
	dir, err := folderOf(dataDir, id)
	if err != nil {
		return err
	}
	dir += prepareSuffix
	if name, readErr := os.ReadFile(filepath.Join(dir, partialFile)); readErr == nil {
		err = removePartial(modelsDir, string(name))
	}
	return errors.Join(err, os.RemoveAll(dir))
}

// partialAge is how old an unfinished folder is when it cannot belong to a
// prepare that runs, of this toolchest or another one with the same models.
const partialAge = 24 * time.Hour

// Recover cleans up after a toolchest that was killed, at the next start and
// before any instance starts. The containers of the instances and of their
// prepares must be gone. instances are those of the store.
//
// A kill between Commit and the store's save leaves two folders. The one that
// fits the stored settings stays.
func Recover(dataDir, modelsDir string, instances []Instance) error {
	var errs []error
	entries, err := os.ReadDir(filepath.Join(dataDir, string(Folders)))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), prepareSuffix); ok && instancestore.ValidateID(id) == nil {
			errs = append(errs, Discard(dataDir, modelsDir, id))
		}
		id, ok := strings.CutSuffix(e.Name(), oldSuffix)
		if !ok {
			continue
		}
		dir, err := folderOf(dataDir, id)
		if err != nil {
			continue // not a folder of toolchest
		}
		_, err = os.Lstat(dir)
		undo := errors.Is(err, os.ErrNotExist)
		for _, inst := range instances {
			undo = undo || inst.ID == id && madeFor(dir+oldSuffix, inst) && !madeFor(dir, inst)
		}
		if undo {
			errs = append(errs, Undo(dataDir, id))
		} else {
			errs = append(errs, DropOld(dataDir, id))
		}
	}
	entries, err = os.ReadDir(preparedRoot(modelsDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	for _, e := range entries {
		if !partialName.MatchString(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > partialAge {
			errs = append(errs, removePartial(modelsDir, e.Name()))
		}
	}
	return errors.Join(errs...)
}
