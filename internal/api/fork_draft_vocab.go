package api

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/forks"
)

// avalonDraftVocabCommit is the Avalon commit that added
// --spec-draft-vocab (2026-12-08). A build of an older commit rejects
// the flag.
const avalonDraftVocabCommit = "9254f3a0e4126e6ffb50005fd9a014a5b56d9773"

// avalonDraftVocabAncestor is the commit gitIsAncestor checks. Tests
// point it at a fixture commit.
var avalonDraftVocabAncestor = avalonDraftVocabCommit

// applyDraftVocab adds --spec-draft-vocab for a set whose draft head has
// no vocabulary of its own. Extra arguments are appended after this, so
// a later --spec-draft-vocab replaces it. An unknown AVALON_DRAFT_VOCAB
// refuses the start. When the list is not with this build, auto starts
// with the whole vocabulary and a chosen list refuses the start.
func (s *Server) applyDraftVocab(model *forks.Model, spec *forks.SetSpec, inst forks.Instance, build *builder.BuildResult) error {
	if spec == nil || !spec.DraftVocab || build == nil || model == nil {
		return nil
	}
	raw, list, full, ok := forks.ResolveDraftVocab(append(os.Environ(), inst.ExtraEnv...))
	if !ok {
		return fmt.Errorf("AVALON_DRAFT_VOCAB=%s: one of %s", raw, forks.DraftVocabChoices())
	}
	if full {
		return nil
	}
	path, oldBuild := s.draftVocabFile(build, list)
	if path == "" {
		if raw == "auto" {
			slog.Warn("Avalon draft vocabulary is not used; the draft uses the whole vocabulary",
				"instance", inst.ID, "list", list, "build", build.ID)
			return nil
		}
		if oldBuild {
			return fmt.Errorf("AVALON_DRAFT_VOCAB=%s: this Avalon build is from before draft vocabularies (8 December 2026)", raw)
		}
		return fmt.Errorf("AVALON_DRAFT_VOCAB=%s: no %s.bin in this Avalon build", raw, list)
	}
	model.Args = append(slices.Clone(model.Args), "--spec-draft-vocab", path)
	slog.Info("fork draft vocabulary", "instance", inst.ID, "list", list)
	return nil
}

// draftVocabFile returns the vocabulary file for list. A copy kept next
// to this build wins. Otherwise the Avalon checkout's file is used when
// this build understands the flag. oldBuild is true when the checkout
// has the file and this build is from before the flag.
func (s *Server) draftVocabFile(build *builder.BuildResult, list string) (path string, oldBuild bool) {
	if build == nil || list == "" || strings.Contains(list, "/") || strings.Contains(list, `\`) || strings.Contains(list, "..") {
		return "", false
	}
	name := list + ".bin"
	beside := filepath.Join(filepath.Dir(build.BinaryPath), "draft-vocab", name)
	if regularFile(beside) {
		return beside, false
	}
	checkout := filepath.Join(s.cfg.DataDir, "avalon", "data", "draft-vocab", name)
	if !regularFile(checkout) {
		return "", false
	}
	if gitIsAncestor(filepath.Join(s.cfg.DataDir, "avalon"), avalonDraftVocabAncestor, build.GitSHA) {
		return checkout, false
	}
	return "", true
}

func regularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

// gitIsAncestor reports whether ancestor is an ancestor of sha in repo,
// including when they are the same commit. A missing repo or commit is
// false.
func gitIsAncestor(repo, ancestor, sha string) bool {
	if ancestor == "" || sha == "" {
		return false
	}
	return exec.Command("git", "-C", repo, "merge-base", "--is-ancestor", ancestor, sha).Run() == nil
}
