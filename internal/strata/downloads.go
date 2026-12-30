package strata

import (
	"cmp"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Download is what the folder of Strata's downloads has of one file, of the
// shards of one model, or of one tokenizer.
type Download struct {
	// Path is the file or the first shard, or the folder of a tokenizer,
	// below the models folder. Files are its files in the same way.
	Path  string
	Files []string
	// Size is what is there, also of a file that is not complete.
	Size int64
	// Unfinished is set while a part of it is not there.
	Unfinished bool
}

// DownloadPath is the Path of the Download that a file belongs to.
func DownloadPath(file string) string {
	if dir := path.Dir(file); path.Base(dir) == tokenizerDir {
		return dir
	}
	return models.ExpandShards(file)[0]
}

// Downloads lists the files in ModelsDir, without the prepared files.
func Downloads(modelsDir string) []Download {
	byPath := map[string]*Download{}
	walkDownloads(modelsDir, models.StrataModelsDirName, func(p string, size int64) {
		file, part := strings.CutSuffix(p, atomicfile.PartSuffix)
		if !IsModelFile(file) {
			return
		}
		key := DownloadPath(file)
		d := byPath[key]
		if d == nil {
			d = &Download{Path: key}
			byPath[key] = d
		}
		if d.Unfinished = d.Unfinished || part; !slices.Contains(d.Files, file) {
			d.Files = append(d.Files, file)
		}
		d.Size += size
	})
	out := make([]Download, 0, len(byPath))
	for _, d := range byPath {
		slices.Sort(d.Files)
		if shards := models.ExpandShards(d.Path); len(shards) > 1 && !slices.Equal(shards, d.Files) {
			d.Unfinished = true
		}
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Download) int { return cmp.Compare(a.Path, b.Path) })
	return out
}

// walkDownloads calls f for each file in the folder rel of the models folder
// and in the folders in it, but not for prepared files.
func walkDownloads(modelsDir, rel string, f func(file string, size int64)) {
	entries, _ := os.ReadDir(filepath.Join(modelsDir, filepath.FromSlash(rel)))
	for _, e := range entries {
		p := path.Join(rel, e.Name())
		if notDownloads(p) {
			continue
		}
		if e.IsDir() {
			walkDownloads(modelsDir, p, f)
			continue
		}
		if file, ok := fileAt(modelsDir, filepath.Join(modelsDir, filepath.FromSlash(p)), ""); ok {
			f(p, file.Size)
		}
	}
}

// notDownloads reports whether a path below the models folder is hidden, or
// the folder with the prepared files.
func notDownloads(p string) bool {
	return strings.HasPrefix(path.Base(p), ".") || p == path.Join(models.StrataModelsDirName, PreparedDirName)
}

// IsModelFile reports whether a file, by its name, can be one of a model for
// Strata.
func IsModelFile(file string) bool {
	switch path.Ext(file) {
	case packSuffix, ggufSuffix:
		return true
	case ".json", ".jinja":
		return path.Base(path.Dir(file)) == tokenizerDir
	}
	return false
}

// Have lists the files that can complete a model (Library): those of the
// registry's models, and the downloads.
func Have(modelsDir string, reg *models.Registry) []File {
	_, have := registryGroups(modelsDir, reg)
	walkDownloads(modelsDir, models.StrataModelsDirName, func(p string, size int64) {
		if IsModelFile(p) && path.Base(path.Dir(p)) != tokenizerDir {
			have = append(have, File{Path: p, Size: size})
		}
	})
	return have
}

// HasFrom reports whether another engine's download of the repo has files:
// the ones with the same path and size in its folder of the models folder.
func HasFrom(have []File, files []HubFile) bool {
	return len(files) > 0 && !slices.ContainsFunc(files, func(f HubFile) bool {
		return !slices.ContainsFunc(have, func(o File) bool { return o.Path == LibraryPath(f.Repo, f.Path) && o.Size == f.Size })
	})
}

// LibraryPath is where the ordinary downloads put a file of a repo, below the
// models folder.
func LibraryPath(repo, file string) string {
	return path.Join(models.SafeModelID(repo), file)
}

// Has reports whether the machine has a file of a repo at another place than
// the one of a download: one with the same name and size. The shards of a
// split model are only of use together, so files are all of them, or one
// file. A tokenizer file is of use only at its place.
func Has(have []File, files []HubFile) bool {
	in := func(dir string, f HubFile) bool {
		return slices.ContainsFunc(have, func(o File) bool {
			return path.Dir(o.Path) == dir && o.Size == f.Size && SameFile(o.Path, f.Path)
		})
	}
	return len(files) > 0 && slices.ContainsFunc(have, func(o File) bool {
		dir := path.Dir(o.Path)
		return !slices.ContainsFunc(files, func(f HubFile) bool { return !in(dir, f) })
	})
}
