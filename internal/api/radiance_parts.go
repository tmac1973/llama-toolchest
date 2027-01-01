package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// A Radiance model that its repo has in parts (#1126) is one file in
// toolchest: radiance.JoinParts makes it of the repo's file list, and the
// downloader puts it together. This file checks that the parts are complete.

// partsError is a model whose parts do not make a whole file.
type partsError struct{ error }

// partsComplete checks with the header in the first part of f that the parts
// make the whole file. r reads f. A file that is not in parts passes.
func partsComplete(r io.ReadSeeker, f modelsource.RepoFile) error {
	if len(f.Parts) == 0 {
		return nil
	}
	size, err := radiance.RadFileBytes(r)
	switch {
	case errors.As(err, new(*radiance.RadVersionError)):
		return err
	case errors.Is(err, radiance.ErrRadHeader):
		return partsError{fmt.Errorf("%s does not start like a .rad file, so the parts do not make a model.", f.Parts[0].Path)}
	case err != nil || size == f.Size:
		return err
	}
	there, whole := sizeText(f.Size), sizeText(size)
	if there == whole {
		there, whole = fmt.Sprintf("%d bytes", f.Size), fmt.Sprintf("%d bytes", size)
	}
	return partsError{fmt.Errorf("The parts in the repo are %s together, but the model is %s. A part is missing, or an upload is not complete.", there, whole)}
}

// radianceCheckParts refuses a file whose parts do not make a model, with a
// partsError. One of a format version that toolchest does not know passes, as
// a whole file does: only its part numbers are checked.
func (s *Server) radianceCheckParts(ctx context.Context, repo string, f modelsource.RepoFile) error {
	if len(f.Parts) == 0 {
		return nil
	}
	_, err := s.radianceRemoteNeed(ctx, repo, f)
	switch {
	case err == nil || errors.As(err, new(partsError)):
		return err
	case errors.Is(err, radiance.ErrRadHeader), errors.Is(err, modelsource.ErrProbeBudget):
		// The size is right, and only the names in the file are not read.
		return nil
	}
	return fmt.Errorf("the header of %s could not be read: %w.", f.Parts[0].Path, err)
}

// radianceContentKey names the content of a file by its SHA-256, or by those
// of its parts. It is "" when the host gives none.
func radianceContentKey(f modelsource.RepoFile) string {
	if len(f.Parts) == 0 {
		return f.SHA256
	}
	if !hashInRepo(f) {
		return ""
	}
	h := sha256.New()
	for _, p := range f.Parts {
		fmt.Fprintf(h, "%s %d\n", p.SHA256, p.Size)
	}
	return "parts:" + hex.EncodeToString(h.Sum(nil))
}

// hashInRepo reports whether the repo gives a SHA-256 for a file, or for each
// of its parts.
func hashInRepo(f modelsource.RepoFile) bool {
	return f.SHA256 != "" || huggingface.PartsChecked(huggingface.PartsOf(f))
}

func partSizes(parts []modelsource.RepoFile) []int64 {
	sizes := make([]int64, len(parts))
	for i, p := range parts {
		sizes[i] = p.Size
	}
	return sizes
}
