package strata

import (
	"cmp"
	"context"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// The ends of the names of model files. A file in packSuffix is in Strata's
// own format.
const (
	packSuffix = ".strata"
	ggufSuffix = ".gguf"
)

// Library is what Strata says about the models on the disk.
type Library struct {
	// Image is the image that looked at them.
	Image string `json:"image"`
	// Builds are the models that Strata can start, now or with the files
	// that are missing.
	Builds []Build `json:"builds"`
	// Unknown are the models that Strata cannot start.
	Unknown []UnknownModel `json:"unknown"`
}

// UnknownModel is a model file that Strata cannot start, with the reason.
type UnknownModel struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Library scans the models of the registry and those in ModelsDir with an
// image (InstalledImage). When a file of a build is missing and a file of
// the same name and size is somewhere else on the disk, it is used. So a
// downloaded file can complete a model of the registry.
func (s *Scanner) Library(ctx context.Context, eng containerrun.Engine, place managed.Place, image string, reg *models.Registry) (Library, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return Library{}, err
	}
	defer unlock()

	groups, have := libraryGroups(place.ModelsDir, reg)
	c := openCache(place.DataDir)
	found, err := c.scan(ctx, eng, place, image, groups)
	if err != nil {
		return Library{}, err
	}
	var larger []Group
	var from []int
	for i, f := range found {
		if extra := elsewhere(f, groups[i], have); len(extra) > 0 {
			larger = append(larger, slices.Concat(groups[i], extra))
			from = append(from, i)
		}
	}
	if len(larger) > 0 {
		again, err := c.scan(ctx, eng, place, image, larger)
		if err != nil {
			return Library{}, err
		}
		for n, i := range from {
			if len(again[n].Builds) > 0 {
				found[i] = again[n]
			}
		}
	}
	c.save(true)

	lib := Library{Image: image, Builds: []Build{}, Unknown: []UnknownModel{}}
	for i, f := range found {
		if len(f.Builds) == 0 {
			lib.Unknown = append(lib.Unknown, UnknownModel{Path: groups[i][0].Path, Reason: f.Reason})
		}
		for _, b := range f.Builds {
			if b.Reason != "" || len(b.Files) == 0 {
				lib.Unknown = append(lib.Unknown, UnknownModel{Path: groups[i][0].Path, Reason: cmp.Or(b.Reason, unknownModel)})
				continue
			}
			lib.Builds = append(lib.Builds, b)
		}
	}
	slices.SortFunc(lib.Builds, func(a, b Build) int {
		return cmp.Or(cmp.Compare(a.Title, b.Title), cmp.Compare(a.Files[0].Path, b.Files[0].Path))
	})
	slices.SortFunc(lib.Unknown, func(a, b UnknownModel) int { return cmp.Compare(a.Path, b.Path) })
	return lib, nil
}

// elsewhere finds the missing files of a group's builds among the files that
// the machine has, by name and size. A draft model can also be the missing
// one with another quantization: Strata's setup uses those too, but its scan
// names only one.
func elsewhere(f Found, g Group, have []File) []File {
	var out []File
	for _, b := range f.Builds {
		for _, m := range b.Missing {
			if m.Size == 0 || m.Role == RoleTokenizer {
				continue
			}
			sameName := func(o File) bool { return SameFile(o.Path, m.Name) }
			if slices.ContainsFunc(g, sameName) || slices.ContainsFunc(out, sameName) {
				continue
			}
			if i := slices.IndexFunc(have, func(o File) bool { return sameName(o) && o.Size == m.Size }); i >= 0 {
				out = append(out, File{Path: have[i].Path, Size: m.Size})
				continue
			}
			if m.Role != RoleDraft || slices.ContainsFunc(g, func(o File) bool { return o.Role == RoleDraft }) {
				continue
			}
			if i := slices.IndexFunc(have, func(o File) bool {
				return !sameName(o) && withoutQuant(path.Base(o.Path)) == withoutQuant(m.Name)
			}); i >= 0 {
				out = append(out, File{Path: have[i].Path, Size: have[i].Size, Role: RoleDraft})
			}
		}
	}
	return out
}

// SameFile reports whether two files have the same name for Strata, wherever
// they are.
func SameFile(a, b string) bool { return setupName(a) == setupName(b) }

// withoutQuant is a GGUF file's name without its quantization.
func withoutQuant(name string) string {
	name = strings.ToUpper(strings.ReplaceAll(name, "-", "_"))
	return strings.Replace(name, models.ParseQuant(name), "", 1)
}

// libraryGroups returns the groups that a scan of the library looks at, and
// all the files that can complete one.
func libraryGroups(modelsDir string, reg *models.Registry) (groups []Group, have []File) {
	groups, have = registryGroups(modelsDir, reg)
	own, more := downloadGroups(modelsDir, models.StrataModelsDirName)
	return append(groups, own...), append(have, more...)
}

// registryGroups is libraryGroups for the models of the registry.
func registryGroups(modelsDir string, reg *models.Registry) (groups []Group, have []File) {
	for _, m := range reg.ListServing() {
		files, ok := modelFiles(modelsDir, m.FilePath)
		if !ok {
			continue
		}
		if cfg, err := reg.GetConfig(m.ID); err == nil {
			for _, c := range []struct{ path, role string }{{cfg.MmprojPath, RoleImage}, {cfg.MtpPath, RoleDraft}} {
				if f, ok := fileAt(modelsDir, c.path, c.role); ok {
					files = append(files, f)
				}
			}
		}
		have = append(have, files...)
		// A draft head is part of another model.
		if m.Arch != "" && !m.IsDraftHead() && !m.MTPHead {
			groups = append(groups, files)
		}
	}
	return groups, have
}

// downloadGroups is libraryGroups for the folder rel of the models folder
// and the folders in it. The registry does not know these files.
func downloadGroups(modelsDir, rel string) (groups []Group, have []File) {
	entries, err := os.ReadDir(filepath.Join(modelsDir, rel))
	if err != nil {
		return nil, nil
	}
	// The files that are no model by themselves go with each model of their
	// folder. packs are all the files, since only Strata knows which of its
	// own files is a model, and they can need a GGUF file too.
	var firsts, companions []File
	var packs Group
	for _, e := range entries {
		p := path.Join(rel, e.Name())
		if notDownloads(p) {
			continue
		}
		if e.IsDir() {
			g, h := downloadGroups(modelsDir, p)
			groups, have = append(groups, g...), append(have, h...)
			continue
		}
		f, ok := fileAt(modelsDir, filepath.Join(modelsDir, p), "")
		if !ok {
			continue
		}
		switch path.Ext(p) {
		case packSuffix:
			packs = append(packs, f)
		case ggufSuffix:
			if _, part, _, ok := models.ShardPart(e.Name()); ok && part > 1 {
				break // it goes with the first shard
			}
			if role, isModel := ggufRole(filepath.Join(modelsDir, p)); isModel {
				firsts = append(firsts, f)
			} else {
				companions = append(companions, File{Path: p, Size: f.Size, Role: role})
			}
		default:
			continue
		}
		have = append(have, f)
	}
	for _, first := range firsts {
		if files, ok := modelFiles(modelsDir, filepath.Join(modelsDir, first.Path)); ok {
			groups = append(groups, slices.Concat(files, companions))
		}
	}
	if len(packs) > 0 {
		for _, f := range companions {
			packs = append(packs, File{Path: f.Path, Size: f.Size})
		}
		groups = append(groups, packs)
	}
	return groups, have
}

// ggufRole says what a GGUF file is, by its name and its header. A file that
// is no model by itself has a role, or "" when only Strata can tell. A file
// that cannot be read counts as a model, so that Strata says what is wrong.
func ggufRole(file string) (role string, isModel bool) {
	if models.IsMMProjFile(filepath.Base(file)) {
		return RoleImage, false
	}
	meta, err := models.ParseGGUFMeta(file)
	switch _, _, _, split := models.ShardPart(filepath.Base(file)); {
	case err != nil:
		return RoleModel, true
	case meta.IsMTPHead() || meta.DraftHeadKind() != "":
		return RoleDraft, false
	case !split && meta.PLEBytes > 0 && !meta.HasBlockTensors:
		return "", false // a table of per-layer embeddings, for some builds
	}
	return RoleModel, true
}

// modelFiles are the file or the shards of a model. ok is false when one is
// not there.
func modelFiles(modelsDir, first string) (files []File, ok bool) {
	for _, p := range models.ShardFiles(first) {
		f, ok := fileAt(modelsDir, p, RoleModel)
		if !ok {
			return nil, false
		}
		files = append(files, f)
	}
	return files, true
}

// LibraryFiles are the paths below the models folder that a model of the
// registry has, with each shard, as an instance names them (File.Path).
func LibraryFiles(modelsDir, first string) []string {
	rel, err := filepath.Rel(modelsDir, first)
	if err != nil {
		return nil
	}
	return models.ExpandShards(filepath.ToSlash(rel))
}

// fileAt is the file at an absolute path below the models folder.
func fileAt(modelsDir, file, role string) (File, bool) {
	rel, err := filepath.Rel(modelsDir, file)
	if file == "" || err != nil || !filepath.IsLocal(rel) {
		return File{}, false
	}
	info, err := os.Stat(file)
	if err != nil || !info.Mode().IsRegular() {
		return File{}, false
	}
	return File{Path: filepath.ToSlash(rel), Size: info.Size(), Role: role}, true
}
