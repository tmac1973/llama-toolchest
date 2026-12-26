package radiance

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// ModelFile is a model Radiance can load from <models>/rad/: a .rad file,
// or a checkpoint folder (one that holds a config.json).
type ModelFile struct {
	// Path is relative to <models>/rad/, as a model entry's File.
	Path      string
	SizeBytes int64
	IsDir     bool
}

// ListModelFiles finds the models under <modelsDir>/rad/, one and two
// levels down: downloads put them in <Owner>--<repo>/. Sorted by path.
func ListModelFiles(modelsDir string) []ModelFile {
	root := filepath.Join(modelsDir, models.RadModelsDirName)
	var out []ModelFile
	var walk func(dir, rel string, depth int)
	walk = func(dir, rel string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			r := joinRel(rel, e.Name())
			switch {
			case e.IsDir() && isCheckpoint(p):
				out = append(out, ModelFile{Path: r, SizeBytes: dirSize(p), IsDir: true})
			case e.IsDir() && depth < 2:
				walk(p, r, depth+1)
			case !e.IsDir() && strings.HasSuffix(e.Name(), ".rad"):
				if info, err := e.Info(); err == nil {
					out = append(out, ModelFile{Path: r, SizeBytes: info.Size()})
				}
			}
		}
	}
	walk(root, "", 1)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

func joinRel(rel, name string) string {
	if rel == "" {
		return name
	}
	return rel + "/" + name
}

// isCheckpoint reports whether dir is a checkpoint folder: one that holds
// a config.json.
func isCheckpoint(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "config.json"))
	return err == nil
}

// CheckpointComplete reports whether dir is a checkpoint folder with no
// unfinished download (a .part file) in it.
func CheckpointComplete(dir string) bool {
	if !isCheckpoint(dir) {
		return false
	}
	partial := false
	walkFiles(dir, func(d fs.DirEntry) bool {
		partial = strings.HasSuffix(d.Name(), atomicfile.PartSuffix)
		return !partial
	})
	return !partial
}

// UnfinishedBytes is how much is on disk of a download that is not
// complete: the .part file of the model file p, or the whole of the
// checkpoint folder p while a .part file is in it. 0 when there is none.
func UnfinishedBytes(p string, folder bool) int64 {
	if !folder {
		info, err := os.Stat(p + atomicfile.PartSuffix)
		if err != nil {
			return 0
		}
		return info.Size()
	}
	if !isCheckpoint(p) || CheckpointComplete(p) {
		return 0
	}
	return dirSize(p)
}

func dirSize(dir string) int64 {
	var n int64
	walkFiles(dir, func(d fs.DirEntry) bool {
		if info, err := d.Info(); err == nil {
			n += info.Size()
		}
		return true
	})
	return n
}

// walkFiles calls fn for each file under dir, skipping what cannot be
// read, until fn returns false.
func walkFiles(dir string, fn func(fs.DirEntry) bool) {
	filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !fn(d) {
			return filepath.SkipAll
		}
		return nil
	})
}
