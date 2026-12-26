package basalt

import (
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// FileSuffix ends the name of every Basalt model file.
const FileSuffix = ".basalt"

// ModelFile is a model file under <models>/basalt/.
type ModelFile struct {
	// Path is relative to <models>/basalt/, as a model entry's File.
	Path      string
	SizeBytes int64
}

// ModelsDir is the folder of Basalt's model files under modelsDir. The
// container sees it as /models.
func ModelsDir(modelsDir string) string {
	return filepath.Join(modelsDir, models.BasaltModelsDirName)
}

// ListModelFiles finds the model files under <modelsDir>/basalt/, at the
// top and in the <Owner>--<repo> folders that downloads make. Sorted by
// path. An unfinished download has another suffix, so it is not listed.
func ListModelFiles(modelsDir string) []ModelFile {
	var out []ModelFile
	var list func(dir, rel string)
	list = func(dir, rel string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if rel == "" {
					list(p, e.Name())
				}
				continue
			}
			// Stat, not e.Info: a symlink has the size of its target.
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && strings.HasSuffix(p, FileSuffix) {
				out = append(out, ModelFile{Path: path.Join(rel, e.Name()), SizeBytes: info.Size()})
			}
		}
	}
	list(ModelsDir(modelsDir), "")
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
