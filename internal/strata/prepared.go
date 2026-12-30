package strata

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Prepared folders have the files that Strata makes from a model, such as a
// copy of the weights in another order. They are below the models folder,
// because they are large. A folder's name is its key, or its key with "+" and
// a number: one image can need other files than another. Instances with the
// same model files share a folder, so a finished one is never written again.

// preparedName is the name of a finished folder: the key, and the number of
// a second or later one.
var preparedName = regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9._-]*-[0-9a-f]{12})(?:\+([1-9][0-9]*))?$`)

// partialName is the name of a folder that is not finished.
var partialName = regexp.MustCompile(`^.+\.[0-9a-f]{8}\.new$`)

// preparedParts are the folders that Strata writes in its data folder.
var preparedParts = []string{"models", "packs", "mtp"}

// preparedRoot is the folder of all prepared folders.
func preparedRoot(modelsDir string) string {
	return filepath.Join(ModelsDir(modelsDir), PreparedDirName)
}

// PreparedDir is the prepared folder with a name.
func PreparedDir(modelsDir, name string) (string, error) {
	if !preparedName.MatchString(name) {
		return "", fmt.Errorf("%q is not the name of a folder with prepared files", name)
	}
	return filepath.Join(preparedRoot(modelsDir), name), nil
}

// PreparedKey names the prepared files of a model. It has the names, sizes
// and times of the files that they are made from: a publisher can replace a
// file with one of the same size. The image file is not one of them, because
// Strata reads it where it is.
func PreparedKey(modelsDir string, m Model) (string, error) {
	var lines []string
	for _, f := range m.Files {
		if f.Role == RoleImage {
			continue
		}
		info, err := os.Stat(filepath.Join(modelsDir, filepath.FromSlash(f.Path)))
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("the file %s is missing", f.Path)
		}
		if err != nil {
			return "", err
		}
		lines = append(lines, fmt.Sprintf("%q %d %d", linkName(f), info.Size(), info.ModTime().UnixNano()))
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	key := nameOnly(m.Family) + "-" + nameOnly(m.Build) + "-" + hex.EncodeToString(sum[:])[:12]
	if !preparedName.MatchString(key) {
		return "", fmt.Errorf("Strata's name for the model, %q, cannot be part of a folder's name", m.Family)
	}
	return key, nil
}

// nameOnly replaces what a folder's name should not have.
func nameOnly(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x80 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._-", r)) {
			return r
		}
		return '-'
	}, s)
}

// preparedNumber splits a folder's name into its key and its number, which is
// 1 for the first one.
func preparedNumber(name string) (key string, n int) {
	m := preparedName.FindStringSubmatch(name)
	if m == nil {
		return "", 0
	}
	if m[2] == "" {
		return m[1], 1
	}
	n, _ = strconv.Atoi(m[2])
	return m[1], n
}

// preparedFolders lists the finished folders of a key: the one named first
// when it is there, then the others, the newest first. next is the name for
// one more.
func preparedFolders(modelsDir, key, first string) (names []string, next string, err error) {
	entries, err := os.ReadDir(preparedRoot(modelsDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "", err
	}
	last := 0
	for _, e := range entries {
		if k, n := preparedNumber(e.Name()); k == key && e.IsDir() {
			names, last = append(names, e.Name()), max(last, n)
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		_, x := preparedNumber(a)
		_, y := preparedNumber(b)
		return y - x
	})
	if i := slices.Index(names, first); i > 0 {
		names = slices.Insert(slices.Delete(names, i, i+1), 0, first)
	}
	if last == 0 {
		return names, key, nil
	}
	return names, key + "+" + strconv.Itoa(last+1), nil
}

// PreparedNames lists the finished prepared folders.
func PreparedNames(modelsDir string) []string {
	entries, _ := os.ReadDir(preparedRoot(modelsDir))
	var out []string
	for _, e := range entries {
		if e.IsDir() && preparedName.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// PreparedFor reports whether name is a folder with prepared files of the
// model that has the key (PreparedKey).
func PreparedFor(name, key string) bool {
	of, _ := preparedNumber(name)
	return of != "" && of == key
}

// PreparedBytes is what the prepared folder with a name takes on the disk, 0
// when it is not there.
func PreparedBytes(modelsDir, name string) int64 {
	dir, err := PreparedDir(modelsDir, name)
	if err != nil {
		return 0
	}
	return sizeOf(dir)
}

// sizeOf is the size of the files in a folder. It never follows a link.
func sizeOf(dir string) (size int64) {
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				size += info.Size()
			}
		}
		return nil
	})
	return size
}

// RemovePrepared deletes the prepared folder with a name, and returns how
// many bytes that frees. It keeps a folder whose name is in inUse. It never
// looks for other folders to delete, and never follows a link.
func RemovePrepared(modelsDir, name string, inUse []string) (freed int64, err error) {
	dir, err := PreparedDir(modelsDir, name)
	if err != nil || slices.Contains(inUse, name) {
		return 0, err
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("%s is not a folder", dir)
	}
	freed = sizeOf(dir)
	// With another name first: a delete that stops in the middle must not
	// leave a folder that looks finished.
	partial := dir + newSuffix()
	if err := os.Rename(dir, partial); err != nil {
		return 0, err
	}
	return freed, os.RemoveAll(partial)
}

// newSuffix ends the name of a folder that is not finished.
func newSuffix() string {
	var b [4]byte
	rand.Read(b[:])
	return "." + hex.EncodeToString(b[:]) + ".new"
}

// removePartial deletes a folder that is not finished.
func removePartial(modelsDir, name string) error {
	if name != filepath.Base(name) || !partialName.MatchString(name) {
		return fmt.Errorf("%q is not the name of an unfinished folder", name)
	}
	return os.RemoveAll(filepath.Join(preparedRoot(modelsDir), name))
}
