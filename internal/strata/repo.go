package strata

import (
	"cmp"
	"path"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// kindWords are the words in a file's name that say that it is no model by
// itself, with the role that it has beside one. Strata has no use for the
// files with the role "".
var kindWords = []struct {
	role  string
	words []string
}{
	{"", []string{"lora", "imatrix", "cvec", "embd"}},
	{RoleImage, []string{"mmproj", "vision"}},
	{RoleDraft, []string{"mtp", "dmtp5", "dflash", "dfly2", "dspark"}},
	{RoleTable, []string{"ple", "ngram"}},
}

// companionRoles are the roles of the files that go with a model.
var companionRoles = []string{RoleTable, RoleDraft, RoleImage}

// KindOf tells by the name of a .strata or .gguf file what it is: RoleModel,
// or the role that it has beside a model. It is "" for a file that Strata has
// no use for, such as a LoRA.
func KindOf(file string) string {
	words := strings.FieldsFunc(strings.ToLower(path.Base(file)), func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for _, k := range kindWords {
		if slices.ContainsFunc(words, func(w string) bool { return slices.Contains(k.words, w) }) {
			return k.role
		}
	}
	return RoleModel
}

// modelFolders are the folders of a repo that have a model. Role says what
// each file is.
func modelFolders(files []File) []string {
	var out []string
	for _, f := range files {
		if f.Role == RoleModel {
			out = append(out, path.Dir(f.Path))
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Companions are the files of a repo that can go with the models of its
// folder dir. files are all files of the repo, and Role says what each is.
// Each kind of file comes from the nearest folder that has one: dir, then the
// folders that dir is in, then a folder without a model.
func Companions(dir string, files []File) []File {
	depth := func(d string) int {
		if d == "." {
			return 0
		}
		return 1 + strings.Count(d, "/")
	}
	withModel := modelFolders(files)
	steps := func(d string) int {
		switch {
		case d == dir, d == ".", strings.HasPrefix(dir, d+"/"):
			return depth(dir) - depth(d)
		case !slices.Contains(withModel, d):
			return 1 + depth(dir)
		}
		return -1 // the files of other models
	}
	var out []File
	for _, role := range companionRoles {
		var near []File
		best := -1
		for _, f := range files {
			n := steps(path.Dir(f.Path))
			if f.Role != role || n < 0 || best >= 0 && n > best {
				continue
			}
			if n != best {
				near, best = nil, n
			}
			if !slices.ContainsFunc(near, func(o File) bool { return path.Base(o.Path) == path.Base(f.Path) }) {
				near = append(near, f)
			}
		}
		out = append(out, near...)
	}
	return out
}

// minModel is the size from which a file can be a model. Smaller ones are
// parts that no name rule knows, such as control vectors.
var minModel int64 = 1 << 30

// ReplaceMinModel makes smaller files models too, for the tests of other
// packages. restore puts the usual size back.
func ReplaceMinModel(size int64) (restore func()) {
	old := minModel
	minModel = size
	return func() { minModel = old }
}

// repoEntries are the .strata and .gguf files of a repo. The shards of one
// file are one entry, with the path of the first and the size of all. shards
// has the files of each entry.
func repoEntries(files []File) (entries []File, shards map[string][]File) {
	shards = map[string][]File{}
	size := map[string]int64{}
	for _, f := range files {
		if !isWeights(f.Path) {
			continue
		}
		first := models.ExpandShards(f.Path)[0]
		if shards[first] == nil {
			entries = append(entries, File{Path: first, Role: KindOf(first)})
		}
		shards[first] = append(shards[first], File{Path: f.Path, Size: f.Size})
		size[first] += f.Size
	}
	for i := range entries {
		e := &entries[i]
		if e.Size = size[e.Path]; e.Role == RoleModel && e.Size < minModel {
			e.Role = ""
		}
	}
	return entries, shards
}

// RepoGroups are the groups for a Preview of a repo: each model, with the
// files that can go with it. files are the files of the repo. Models never
// share a group, because Strata names each build only once for a folder, also
// when two versions of it are there.
func RepoGroups(files []File) []Group {
	entries, shards := repoEntries(files)
	var out []Group
	for _, m := range entries {
		if m.Role != RoleModel {
			continue
		}
		g := slices.Clone(shards[m.Path])
		for _, e := range Companions(path.Dir(m.Path), entries) {
			// A file of another folder can have the name of one here.
			if !slices.ContainsFunc(g, func(o File) bool { return path.Base(o.Path) == path.Base(e.Path) }) {
				g = append(g, shards[e.Path]...)
			}
		}
		out = append(out, g)
	}
	return out
}

func isWeights(file string) bool { return path.Ext(file) == packSuffix || path.Ext(file) == ggufSuffix }

// RepoModel is a model of a repo, for the choice of a download.
type RepoModel struct {
	// Path is the file, or the first shard. Files are all its files.
	Path  string
	Files []File
	// Build is what Strata takes it for, nil when Strata does not know it,
	// or was not asked.
	Build *Build
	// Companions are the files of the repo that can go with it.
	Companions []Companion
	// Tokenizer are the files that Strata needs beside a model in its own
	// format.
	Tokenizer []File
}

// Companion is a file that can go with a model. For a split file, it has the
// path of the first shard and the size of all.
type Companion struct {
	File
	// Use is set for a file that the model gets unless the user says no.
	Use bool
}

// Size is what the model's own files take.
func (m RepoModel) Size() (size int64) {
	for _, f := range m.Files {
		size += f.Size
	}
	return size
}

// RepoModels lists the models of a repo. files are all its files. found is
// what a Preview of RepoGroups says, nil when Strata was not asked. The
// models that Strata knows are first, and then the smaller ones.
func RepoModels(files []File, found []Found) []RepoModel {
	entries, shards := repoEntries(files)
	var tokenizers []File
	for _, f := range files {
		if IsModelFile(f.Path) && !isWeights(f.Path) {
			tokenizers = append(tokenizers, File{Path: f.Path, Size: f.Size, Role: RoleTokenizer})
		}
	}
	var out []RepoModel
	for _, e := range entries {
		if e.Role != RoleModel {
			continue
		}
		m := RepoModel{Path: e.Path, Files: shards[e.Path], Build: buildOf(e.Path, found)}
		for _, c := range Companions(path.Dir(e.Path), entries) {
			// The files have the model's format, apart from the table of a
			// model in Strata's own format.
			if path.Ext(c.Path) == path.Ext(e.Path) || c.Role == RoleTable && path.Ext(c.Path) == ggufSuffix {
				m.Companions = append(m.Companions, Companion{File: c})
			}
		}
		m.choose()
		if path.Ext(e.Path) == packSuffix {
			m.Tokenizer = slices.DeleteFunc(slices.Clone(tokenizers), func(t File) bool { return path.Dir(path.Dir(t.Path)) != path.Dir(e.Path) })
		}
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b RepoModel) int {
		return cmp.Or(cmp.Compare(btoi(a.Build == nil), btoi(b.Build == nil)), cmp.Compare(a.Size(), b.Size()), cmp.Compare(a.Path, b.Path))
	})
	return out
}

// buildOf is the build that Strata takes a model for.
func buildOf(file string, found []Found) *Build {
	for _, f := range found {
		for _, b := range f.Builds {
			if b.Reason == "" && len(b.Files) > 0 && b.Files[0].Path == file {
				return &b
			}
		}
	}
	return nil
}

// choose sets Use for at most one file of each kind: the one that Strata
// names for the build. Strata's setup also takes another image file or draft
// model for a GGUF model, so the smallest one is right there when Strata names
// none, and also when nothing is known about the build.
func (m *RepoModel) choose() {
	for _, role := range companionRoles {
		var named, smallest *Companion
		for i := range m.Companions {
			c := &m.Companions[i]
			if c.Role != role {
				continue
			}
			if m.Build != nil && slices.ContainsFunc(m.Build.Files, func(f File) bool { return f.Path == c.Path }) {
				named = smaller(named, c)
			}
			smallest = smaller(smallest, c)
		}
		switch {
		case named != nil:
			named.Use = true
		case smallest == nil:
		case m.Build == nil, role != RoleTable && path.Ext(m.Path) == ggufSuffix:
			smallest.Use = true
		}
	}
}

// smaller is the smaller file of two. a can be nil.
func smaller(a, b *Companion) *Companion {
	if a == nil || b.Size < a.Size {
		return b
	}
	return a
}
