package strata

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// CompleteFiles gives the files that a user chose for a model what only the
// disk knows: each file's size now, the other shards of the first file, and
// the role of a GGUF file without one. A file whose role only Strata can
// tell keeps none, and so does one that is not there.
func CompleteFiles(modelsDir string, files []File) []File {
	var out []File
	add := func(f File) {
		if !slices.ContainsFunc(out, func(o File) bool { return o.Path == f.Path }) {
			out = append(out, f)
		}
	}
	at := func(p string) string { return filepath.Join(modelsDir, filepath.FromSlash(p)) }
	for i, f := range files {
		if !filepath.IsLocal(filepath.FromSlash(f.Path)) { // Validate refuses it
			add(f)
			continue
		}
		now, ok := fileAt(modelsDir, at(f.Path), f.Role)
		if !ok {
			add(f)
			continue
		}
		f.Size = now.Size
		if path.Ext(f.Path) != ggufSuffix {
			add(f)
			continue
		}
		if i == 0 && (f.Role == "" || f.Role == RoleModel) {
			if shards, ok := modelFiles(modelsDir, at(f.Path)); ok {
				for _, shard := range shards {
					add(shard)
				}
				continue
			}
		}
		if f.Role == "" {
			if f.Role = ggufKind(at(f.Path)); f.Role == RoleTable {
				f.Role = "" // only Strata knows which builds it is for
			}
		}
		add(f)
	}
	return out
}

// ValidateAsked is Validate for an instance that Strata has not looked at
// yet: what its scan says of the model may still be missing.
func ValidateAsked(inst Instance) error {
	m := &inst.Model
	if m.Family == "" || m.Build == "" {
		m.Family, m.Build = "unknown", "unknown"
	}
	if m.Vision == "" {
		m.Vision = VisionOff
	}
	m.Files = slices.Clone(m.Files)
	for i := range m.Files {
		if m.Files[i].Role != "" {
			continue
		}
		if m.Files[i].Role = RoleTable; i == 0 {
			m.Files[i].Role = RoleModel
		}
	}
	return Validate(inst)
}

// ChooseBuild finds the build for a model among what a scan of its files
// found (Scan), and returns the model as that build has it. The error says
// why Strata cannot start the model.
func ChooseBuild(found Found, m Model) (Model, Build, error) {
	fail := func(format string, args ...any) (Model, Build, error) {
		return Model{}, Build{}, fmt.Errorf(format, args...)
	}
	builds := found.Builds
	if len(builds) == 0 {
		return Model{}, Build{}, errors.New(found.Reason)
	}
	if len(builds) > 1 {
		// A folder with several builds that share files.
		builds = slices.DeleteFunc(slices.Clone(builds), func(b Build) bool { return b.Family != m.Family || b.Build != m.Build })
	}
	if len(builds) != 1 {
		var names []string
		for _, b := range found.Builds {
			names = append(names, b.Family+" "+b.Build)
		}
		return fail("these files have more than one model for Strata: %s. Set the family and the build of the one to use", strings.Join(names, ", "))
	}
	b := builds[0]
	if b.Reason != "" {
		return Model{}, Build{}, errors.New(b.Reason)
	}
	var missing []string
	for _, f := range b.Missing {
		switch {
		case f.Optional:
		case f.Size > 0:
			missing = append(missing, fmt.Sprintf("%s (%s)", f.Name, sizeText(f.Size)))
		default:
			missing = append(missing, f.Name)
		}
	}
	if len(missing) > 0 {
		return fail("Strata needs files for %s that are not there: %s", b.Title, strings.Join(missing, ", "))
	}
	if !b.CanStart {
		return fail("Strata cannot start %s, and does not say why", b.Title)
	}
	for _, f := range m.Files {
		if !slices.ContainsFunc(b.Files, func(o File) bool { return o.Path == f.Path }) {
			return fail("Strata does not use the file %s for %s. Remove it from the model's files", f.Path, b.Title)
		}
	}
	m.Family, m.Build, m.Custom, m.Files = b.Family, b.Build, b.Custom, b.Files
	if m.Vision == "" {
		m.Vision = VisionOff
		if m.hasFile(RoleImage) {
			m.Vision = VisionGPU
		}
	}
	return m, b, nil
}

func (m Model) hasFile(role string) bool {
	return slices.ContainsFunc(m.Files, func(f File) bool { return f.Role == role })
}

// HasDraftFile reports whether the draft model of the model is a file of its
// own.
func (m Model) HasDraftFile() bool { return m.hasFile(RoleDraft) }

// ReadsImages reports whether the model takes images: only with its image
// file, wherever that runs.
func (m Model) ReadsImages() bool { return m.Vision != VisionOff && m.hasFile(RoleImage) }

// sizeText is a size in GiB or MiB for a message.
func sizeText(bytes int64) string {
	if gib := models.BytesToGiB(bytes); gib >= 1 {
		return fmt.Sprintf("%.1f GiB", gib)
	}
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1<<20))
}

// ownBuildShare is the part of the model file's size that the prepared files
// of one of Strata's own builds take, in percent. Strata does not say it.
// Compact, with 15.3 GB, takes 6 GB.
const ownBuildShare = 40

// NeedBytes is about what the prepared files of the build take on the disk.
func (b Build) NeedBytes() int64 {
	if b.PreparedBytes > 0 {
		return b.PreparedBytes
	}
	var size int64
	for _, f := range b.Files {
		if f.Role == RoleModel && strings.HasSuffix(f.Path, packSuffix) {
			size += f.Size
		}
	}
	return size * ownBuildShare / 100
}
