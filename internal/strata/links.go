package strata

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
)

// containerModels is where Strata's containers see the models folder.
const containerModels = "/models"

// tokenizerDir is the folder beside a model where Strata looks for its
// tokenizer files.
const tokenizerDir = "tokenizer"

// setupNames are the names that Strata's setup wants for files that have
// another name in their Hugging Face repo. The repo keeps the earlier file
// under the old name (REMOTE_NAMES in Strata's qwen4_family.py, 0.2.44).
var setupNames = map[string]string{
	"Qwen4-35B-A3B-Compact-v3.strata":           "Qwen4-35B-A3B-Compact.strata",
	"Qwen4-35B-A3B-Balanced-v3.strata":          "Qwen4-35B-A3B-Balanced.strata",
	"Qwen4-35B-A3B-MTP-ptq-e45bb9529f2e.strata": "Qwen4-35B-A3B-MTP.strata",
}

// setupName is the name that Strata has for a file.
func setupName(file string) string {
	name := path.Base(file)
	return cmp.Or(setupNames[name], name)
}

// linkName is the place of a file in the folder of links of an instance.
func linkName(f File) string {
	if f.Role == RoleTokenizer {
		return path.Join(tokenizerDir, path.Base(f.Path))
	}
	return cmp.Or(f.Name, setupName(f.Path))
}

// scanName is the place of a file in a folder of links for a scan. The files
// keep their names there: the scan knows them by their size, and a folder can
// have the earlier file too.
func scanName(f File) string {
	if f.Role == RoleTokenizer {
		return linkName(f)
	}
	return path.Base(f.Path)
}

// checkLinkNames refuses two files that would have the same place in a
// folder of links. place is linkName or scanName.
func checkLinkNames(files []File, place func(File) string) error {
	seen := map[string]string{}
	for _, f := range files {
		name := place(f)
		if other, ok := seen[name]; ok {
			return fmt.Errorf("the files %s and %s have the same name", other, f.Path)
		}
		seen[name] = f.Path
	}
	return nil
}

// WriteLinks makes the folder dir with one link for each file, as Strata
// needs them: together in one folder, and tokenizer files in the folder
// "tokenizer" of it. The files of a model can be in several folders of the
// library. place names each link: linkName or scanName.
//
// A link leads to where a container sees the file, below containerModels, so
// it leads nowhere on the host. A file of the library that is a link itself
// is followed first, and must end inside the models folder: a container sees
// no other place. dir must not exist.
func WriteLinks(dir, modelsDir string, files []File, place func(File) string) error {
	if err := checkLinkNames(files, place); err != nil {
		return err
	}
	root, err := filepath.EvalSymlinks(modelsDir)
	if err != nil {
		return fmt.Errorf("the models folder cannot be read: %w", err)
	}
	links := map[string]string{}
	folders := []string{dir}
	for _, f := range files {
		target, err := containerPath(root, f.Path)
		if err != nil {
			return err
		}
		links[place(f)] = target
		if f.Role == RoleTokenizer && len(folders) == 1 {
			folders = append(folders, filepath.Join(dir, tokenizerDir))
		}
	}
	for _, folder := range folders {
		if err := os.Mkdir(folder, 0o755); err != nil {
			return err
		}
		// The container can have another user, whatever the umask is.
		if err := os.Chmod(folder, 0o755); err != nil {
			return err
		}
	}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			return err
		}
	}
	return nil
}

// containerPath is where a container sees a file of the library. root is the
// models folder without links in its path.
func containerPath(root, file string) (string, error) {
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(file)))
	if errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("the file %s is missing", file)
	}
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, target)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("%s is a link to a file outside the models folder, which the container cannot see", file)
	}
	if info, err := os.Stat(target); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a file", file)
	}
	return path.Join(containerModels, filepath.ToSlash(rel)), nil
}
