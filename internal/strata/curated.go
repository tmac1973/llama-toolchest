package strata

import (
	"path"
	"slices"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// HubSource starts a MissingFile.Source that is a Hugging Face repo.
const HubSource = "Hugging Face "

// HubFile is a file of a Hugging Face repo.
type HubFile struct {
	// Repo is "owner/name", Path the file in it, and Revision the commit.
	Repo, Path, Revision string
	Size                 int64
	SHA256               string
	// Role is one of the Role constants, and Optional a file that Strata can
	// start without.
	Role     string
	Optional bool
}

// LocalPath is where toolchest downloads the file, below the models folder.
func (f HubFile) LocalPath() string { return HubPath(f.Repo, f.Path) }

// HubPath is where toolchest downloads a file of a repo, below the models
// folder: "strata/<owner>--<name>/<path>".
func HubPath(repo, file string) string {
	return path.Join(models.StrataModelsDirName, models.SafeModelID(repo), file)
}

// Curated is a build that is tested with toolchest: its files, and the
// settings that it is for.
type Curated struct {
	ID, Title string
	// Family and Build are as in Model.
	Family, Build string
	// Files are all its files. The first is the model, or its first shard.
	Files []HubFile
	// VRAMGB is the size of the GPU that it is for, and Context the context
	// in tokens that it has there.
	VRAMGB, Context int
	// ReasoningEfforts are the thinking levels that it accepts, from the
	// lowest. Strata does not list them.
	ReasoningEfforts []string
}

// ReadsImages reports whether the build has the file that reads images.
func (c Curated) ReadsImages() bool {
	return slices.ContainsFunc(c.Files, func(f HubFile) bool { return f.Role == RoleImage })
}

// Size is what all the files take.
func (c Curated) Size() (size int64) {
	for _, f := range c.Files {
		size += f.Size
	}
	return size
}

// The repos of the tested builds.
const (
	strataRepo  = "strata-engine/Qwen4-35B-A3B-Strata"
	unslothRepo = "unsloth/Qwen4-35B-A3B-GGUF"
	glimmerRepo = "ISTA-DASLab/Muse-Glimmer-1.5-30B-GSQ-RCO-GGUF"
)

// strataFile is a file of Strata's own repo. Strata does not name a commit
// of it, but it names the size and the SHA-256 of each file.
func strataFile(name, role string, optional bool, size int64, sha string) HubFile {
	return HubFile{Repo: strataRepo, Path: name, Revision: "7075570aadec5c33168c9295521d032bc2b83c48", Size: size, SHA256: sha, Role: role, Optional: optional}
}

func unslothFile(name, role string, optional bool, size int64, sha string) HubFile {
	return HubFile{Repo: unslothRepo, Path: name, Revision: "252c8a4e6592fd0e6e9a603f0230eb55eddcbe5c", Size: size, SHA256: sha, Role: role, Optional: optional}
}

func glimmerFile(name, role string, optional bool, size int64, sha string) HubFile {
	return HubFile{Repo: glimmerRepo, Path: name, Revision: "50d3ef7c9a9df569ab7ada95cb9bd816bb9279e1", Size: size, SHA256: sha, Role: role, Optional: optional}
}

// ownBuild is one of Strata's own builds of Qwen4. They share all files but
// the model.
func ownBuild(model HubFile) []HubFile {
	return []HubFile{
		model,
		strataFile("Qwen4-35B-A3B-PLE-Q4.gguf", RoleTable, false, 11_520_226_288, "2d98fe1c307fa80497dfc5e10ac47afddee0154a210f420431fe51831cda2c60"),
		strataFile("Qwen4-35B-A3B-Vision.strata", RoleImage, true, 893_190_144, "950cf1924f70cc7022d77a8608e2530441c877c4668095571392ded39f2005b0"),
		strataFile("Qwen4-35B-A3B-MTP-ptq-e45bb9529f2e.strata", RoleDraft, true, 375_226_368, "33251c4b0d37c7f1daae070c85d27636310a097a7353f5595f6e9114a4632248"),
		strataFile("tokenizer/tokenizer.json", RoleTokenizer, false, 13_305_274, "acfb8b5f1aefe5b6705cb33f4bd82e0525efcd6c26658f26a15397696983262e"),
		strataFile("tokenizer/tokenizer_config.json", RoleTokenizer, false, 8_645, "316eca8075beddb07a7b31357de252d0a208b9e550d44ec723459e46c8dafda9"),
		strataFile("tokenizer/chat_template.jinja", RoleTokenizer, false, 11_897, "33d8fe1cbc49b3320af4afe54b00b9cb14dbf26745e2284fa601bbf46eb958e0"),
		strataFile("tokenizer/generation_config.json", RoleTokenizer, false, 201, "fd7aeda4b1c5c23c80381ab32a06bde66a1da9a0266a3ae75eff7395c83a09fc"),
	}
}

// unslothBuild is a GGUF build of Unsloth. The second shard has the same
// content in both, but another name.
func unslothBuild(build string, size int64, sha string) []HubFile {
	name := build + "/Qwen4-35B-A3B-" + build
	return []HubFile{
		unslothFile(name+"-00001-of-00002.gguf", RoleModel, false, size, sha),
		unslothFile(name+"-00002-of-00002.gguf", RoleModel, false, 11_520_258_240, "419b93856e79a6f2338160d98d3b6b75042c57786af92c3010405b7b808dc4b4"),
		unslothFile("mmproj-BF16.gguf", RoleImage, true, 902_822_144, "db3ccef727493272bd338ca87a3e186caaf5fe442118de1c561f7e07ac15a70e"),
	}
}

const qwen4Family = "qwen4-35b-a3b"

// qwen4Efforts are the thinking levels of Qwen4 in Strata, which are the same
// for each build. It also accepts "medium", which is "high", and "max", which
// is "xhigh".
var qwen4Efforts = []string{"low", "high", "xhigh"}

// curatedBuilds are the built-in builds, in the order of recommendation. The
// sizes and the SHA-256 are the ones in the code of Strata 0.2.44
// (qwen4_family.py and glimmer_family.py). UD-IQ4_XS is before Balanced: on
// a GPU with 24 GB it fits completely with a context of 256K, and Balanced
// does not.
var curatedBuilds = []Curated{
	{
		ID: "qwen4-35b-a3b-ultra", Title: "Qwen4-35B-A3B Ultra", Family: qwen4Family, Build: "Ultra", VRAMGB: 32, Context: 262144,
		ReasoningEfforts: qwen4Efforts,
		Files:            ownBuild(strataFile("Qwen4-35B-A3B-Ultra.strata", RoleModel, false, 28_078_309_376, "63c6473c4e561457590e9b209ad6b0366011a60fdec12f6d74781e2bb2205438")),
	},
	{
		ID: "qwen4-35b-a3b-ud-q4_k_xl", Title: "Qwen4-35B-A3B UD-Q4_K_XL (GGUF)", Family: qwen4Family, Build: "UD-Q4_K_XL", VRAMGB: 32, Context: 262144,
		ReasoningEfforts: qwen4Efforts,
		Files:            unslothBuild("UD-Q4_K_XL", 24_719_106_144, "df7f699db92f4950ec820c89925eb40d912ea6a4c3f0388610b37ffe8a9421e6"),
	},
	{
		ID: "qwen4-35b-a3b-ud-iq4_xs", Title: "Qwen4-35B-A3B UD-IQ4_XS (GGUF)", Family: qwen4Family, Build: "UD-IQ4_XS", VRAMGB: 24, Context: 262144,
		ReasoningEfforts: qwen4Efforts,
		Files:            unslothBuild("UD-IQ4_XS", 20_516_282_464, "9ac1d6d207656af457571f7acd06896f0af1a71c40cd14ea1c99d2c1d2bd1832"),
	},
	{
		ID: "qwen4-35b-a3b-balanced", Title: "Qwen4-35B-A3B Balanced", Family: qwen4Family, Build: "Balanced", VRAMGB: 24, Context: 262144,
		ReasoningEfforts: qwen4Efforts,
		Files:            ownBuild(strataFile("Qwen4-35B-A3B-Balanced-v3.strata", RoleModel, false, 24_869_666_816, "ee776ee9d5603d0c61d8242e536235c908ba99a582a9f1a7527a0044216a8044")),
	},
	{
		ID: "glimmer-1.5-30b-gsq-rco-iq3_s", Title: "Muse Glimmer 1.5 30B GSQ-RCO-IQ3_S (GGUF)", Family: "glimmer", Build: "GSQ-RCO-IQ3_S", VRAMGB: 24, Context: 262144,
		// It always thinks: Strata takes "none" as "low", and "max" as "xhigh".
		ReasoningEfforts: []string{"low", "medium", "high", "xhigh"},
		Files: []HubFile{
			glimmerFile("Muse-Glimmer-1.5-30B-GSQ-RCO-IQ3_S.gguf", RoleModel, false, 13_442_362_880, "646f88d3fc5837a5d1c2a5e698c26669c800ca3a693ad069301708849ea984a5"),
			glimmerFile("dflash-Muse-Glimmer-1.5-30B-Q4_K.gguf", RoleDraft, true, 1_645_665_280, "c3e5501f312c505bd77debe4094e45a192aa7b06ec0d7e3a7a3ce0492b15d076"),
			glimmerFile("mmproj-Muse-Glimmer-1.5-30B-Q8_0.gguf", RoleImage, true, 2_055_298_080, "8934867026bc5c3a34ae42a2fc56b122c30c4e3e8c6724c3ec5ab598371dc107"),
		},
	},
	{
		ID: "qwen4-35b-a3b-compact", Title: "Qwen4-35B-A3B Compact", Family: qwen4Family, Build: "Compact", VRAMGB: 16, Context: 262144,
		ReasoningEfforts: qwen4Efforts,
		Files:            ownBuild(strataFile("Qwen4-35B-A3B-Compact-v3.strata", RoleModel, false, 15_262_613_504, "8719b8a8062958b26345759020c6f72317ef1a1acd83df2387ca032cf226cbf7")),
	},
}

// CuratedBuilds are the tested builds, the best first.
func CuratedBuilds() []Curated { return slices.Clone(curatedBuilds) }

// ReplaceCurated changes the tested builds, and restore changes them back.
// Only tests use it, for builds with small files.
func ReplaceCurated(builds []Curated) (restore func()) {
	old := curatedBuilds
	curatedBuilds = builds
	return func() { curatedBuilds = old }
}

// CuratedByID is the tested build with an ID.
func CuratedByID(id string) (Curated, bool) {
	return findCurated(func(c Curated) bool { return id != "" && c.ID == id })
}

// CuratedFor is the tested build that a model is, by Strata's name for it and
// the size of its first file.
func CuratedFor(family, build string, files []File) (Curated, bool) {
	return findCurated(func(c Curated) bool {
		return c.Family == family && c.Build == build && len(files) > 0 && files[0].Size == c.Files[0].Size
	})
}

func findCurated(ok func(Curated) bool) (Curated, bool) {
	if i := slices.IndexFunc(curatedBuilds, ok); i >= 0 {
		return curatedBuilds[i], true
	}
	return Curated{}, false
}

// BestCurated is the first tested build for a GPU with this much memory.
func BestCurated(vramGB int) (Curated, bool) {
	return findCurated(func(c Curated) bool { return c.VRAMGB <= vramGB })
}

// CuratedFile is a file of a tested build, by its place on Hugging Face.
func CuratedFile(repo, file string) (HubFile, bool) {
	return findCuratedFile(func(f HubFile) bool { return f.Repo == repo && f.Path == file })
}

// CuratedFileWith is the file of a tested build with this SHA-256.
func CuratedFileWith(sha256 string) (HubFile, bool) {
	return findCuratedFile(func(f HubFile) bool { return sha256 != "" && f.SHA256 == sha256 })
}

// curatedTokenizer is a tokenizer file of the tested builds of a family.
func curatedTokenizer(family, name string) (HubFile, bool) {
	for _, c := range curatedBuilds {
		for _, f := range c.Files {
			if c.Family == family && f.Role == RoleTokenizer && path.Base(f.Path) == name {
				return f, true
			}
		}
	}
	return HubFile{}, false
}

func findCuratedFile(ok func(HubFile) bool) (HubFile, bool) {
	for _, c := range curatedBuilds {
		if i := slices.IndexFunc(c.Files, ok); i >= 0 {
			return c.Files[i], true
		}
	}
	return HubFile{}, false
}
