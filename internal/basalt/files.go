package basalt

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// FileSuffix ends the name of every Basalt model file.
const FileSuffix = ".basalt"

// firstPart ends the name of the first file of a pack in parts.
const firstPart = "-01" + FileSuffix

// ModelFile is a model under <models>/basalt/: a pack. A pack is one file,
// or, when it is too large for one, the files NAME-01.basalt,
// NAME-02.basalt and so on. Basalt opens the first one and finds the
// others beside it.
type ModelFile struct {
	// Path is the pack's first file, relative to <models>/basalt/, as a
	// model entry's File.
	Path string
	// Files are all its files, in order. The first is Path.
	Files []string
	// SizeBytes is what the files have on the disk together.
	SizeBytes int64
	// Unfinished is set when a file of it is not downloaded in full.
	Unfinished bool
}

// ModelsDir is the folder of Basalt's model files under modelsDir. The
// container sees it as /models.
func ModelsDir(modelsDir string) string {
	return filepath.Join(modelsDir, models.BasaltModelsDirName)
}

// packOf returns the files of the pack whose first file is first: also the
// files with the next numbers, as far as has knows them. Basalt has the
// same rule: only the number after the last "-" changes.
func packOf(first string, has func(name string) bool) []string {
	pack := []string{first}
	base, ok := strings.CutSuffix(first, firstPart)
	for ok {
		next := fmt.Sprintf("%s-%02d%s", base, len(pack)+1, FileSuffix)
		if !has(next) {
			break
		}
		pack = append(pack, next)
	}
	return pack
}

// Packs groups names of .basalt files into packs, each with its files in
// order. names may have folders; the files of a pack are in one folder.
func Packs(names []string) [][]string {
	known := map[string]bool{}
	for _, name := range names {
		known[name] = true
	}
	var out [][]string
	later := map[string]bool{}
	for _, name := range names {
		pack := packOf(name, func(name string) bool { return known[name] })
		for _, part := range pack[1:] {
			later[part] = true
		}
		out = append(out, pack)
	}
	return slices.DeleteFunc(out, func(pack []string) bool { return later[pack[0]] })
}

// ListModelFiles finds the packs under <modelsDir>/basalt/ and in its
// folders, sorted by path. Downloads keep the folders of the repo inside
// <Owner>--<repo>, so a file can be some folders deep. A pack that is not
// downloaded in full is listed too, as Unfinished.
func ListModelFiles(modelsDir string) []ModelFile {
	root := ModelsDir(modelsDir)
	var out []ModelFile
	var list func(rel string)
	list = func(rel string) {
		entries, err := os.ReadDir(filepath.Join(root, rel))
		if err != nil {
			return
		}
		done, part := map[string]int64{}, map[string]int64{}
		var names []string
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := path.Join(rel, e.Name())
			if e.IsDir() {
				list(p)
				continue
			}
			sizes := done
			name, unfinished := strings.CutSuffix(p, atomicfile.PartSuffix)
			if unfinished {
				sizes = part
			}
			if !strings.HasSuffix(name, FileSuffix) {
				continue
			}
			// Stat, not e.Info: a symlink has the size of its target.
			info, err := os.Stat(filepath.Join(root, p))
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			sizes[name] = info.Size()
			if !slices.Contains(names, name) {
				names = append(names, name)
			}
		}
		for _, pack := range Packs(names) {
			f := ModelFile{Path: pack[0], Files: pack}
			for _, name := range pack {
				size, ok := done[name]
				if !ok {
					size, f.Unfinished = part[name], true
				}
				f.SizeBytes += size
			}
			out = append(out, f)
		}
	}
	list("")
	slices.SortFunc(out, func(a, b ModelFile) int { return strings.Compare(a.Path, b.Path) })
	return out
}
