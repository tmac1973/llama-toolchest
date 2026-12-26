package api

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// What the engines with their own model format share (Radiance and
// Basalt): a search of Hugging Face by the format's tag, and downloads of
// some files of a repo into the engine's folder of the models folder.

// validHubRepo accepts "Owner/name" with no path tricks.
func validHubRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && owner != "" && name != "" && !strings.Contains(name, "/") &&
		owner != "." && owner != ".." && name != "." && name != ".." && !strings.ContainsAny(repo, `\`)
}

// tagSearchTTL is how long one search's results are kept, so opening a
// card again does not ask the Hub again.
const tagSearchTTL = 5 * time.Minute

// hubTagSearch lists the repos that carry tag, from the cache when the
// search is recent.
func (s *Server) hubTagSearch(ctx context.Context, tag, query, sort string, limit int) ([]huggingface.TaggedModel, error) {
	key := strings.Join([]string{tag, sort, query}, "\x00")
	if list, ok := s.tagSearches.Get(key, tagSearchTTL); ok {
		return list, nil
	}
	search := s.hfClient.SearchTag
	if s.tagSearchFake != nil {
		search = s.tagSearchFake
	}
	list, err := search(ctx, tag, query, sort, limit)
	if err != nil {
		return nil, err
	}
	s.tagSearches.Set(key, list)
	return list, nil
}

// repoFileInPlace reports whether a downloaded file is there at its size,
// with no unfinished part beside it.
func repoFileInPlace(p string, size int64) bool {
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || (size > 0 && info.Size() != size) {
		return false
	}
	_, err = os.Stat(p + atomicfile.PartSuffix)
	return err != nil
}

// noSpaceError is a download that does not fit on the disk.
type noSpaceError struct{ error }

// missingBytes is what is still to download of the files of a repo, to
// have them under root. A download goes on from what an earlier one left.
func missingBytes(root, repo string, files []modelsource.RepoFile) int64 {
	var missing int64
	for _, f := range files {
		dest := huggingface.FilePath(root, repo, f.Path)
		if repoFileInPlace(dest, f.Size) {
			continue
		}
		missing += f.Size
		if part, err := os.Stat(dest + atomicfile.PartSuffix); err == nil && part.Size() <= f.Size {
			missing -= part.Size()
		}
	}
	return missing
}

// startRepoFiles starts the downloads of those files of a repo that are
// not under root yet. It returns the downloader's ID for each file, "" for
// one that is in place. owner is who gets them after a restart, and engine
// names it in the log. A refusal for the disk space is a noSpaceError.
func (s *Server) startRepoFiles(root, repo string, files []modelsource.RepoFile, owner downloadOwner, engine string) ([]string, error) {
	if err := s.checkDownloadSpace(missingBytes(root, repo, files)); err != nil {
		return nil, noSpaceError{err}
	}
	ids := make([]string, len(files))
	for i, f := range files {
		dest := huggingface.FilePath(root, repo, f.Path)
		if repoFileInPlace(dest, f.Size) {
			continue
		}
		s.downloader.ExpectSize(dest, f.Size)
		// onDone keeps the file out of the LLM registry: without it the
		// downloader would register it as a language model.
		id, err := s.downloader.StartTo(modelsource.SourceHuggingFace, repo, f.Path, root, f.Size,
			func(p string, n int64) { slog.Info(engine+" model file downloaded", "path", p, "bytes", n) },
			encodeDownloadOwner(owner))
		if err != nil && id == "" {
			return nil, fmt.Errorf("starting %s: %w", f.Path, err)
		}
		ids[i] = id
	}
	return ids, nil
}

// repoFilesState is how far the downloads of some files are.
type repoFilesState struct {
	Downloading bool
	// Stopped is set when the user stopped one of them a moment ago, and
	// Error is why one failed.
	Stopped bool
	Error   string
	// Done and Total are bytes.
	Done, Total int64
}

// Percent is how much is done.
func (st repoFilesState) Percent() int {
	if st.Total <= 0 {
		return 0
	}
	return int(st.Done * 100 / st.Total)
}

// repoFilesState looks up the downloads that startRepoFiles started: ids
// has the downloader's ID for each file.
func (s *Server) repoFilesState(root, repo string, files []modelsource.RepoFile, ids []string) repoFilesState {
	var out repoFilesState
	for i, f := range files {
		out.Total += f.Size
		var status string
		var st huggingface.DownloadStatus
		if ids[i] != "" {
			st, _ = s.downloader.Status(ids[i])
			status = st.Status
		}
		switch {
		case status == "downloading":
			out.Downloading = true
			out.Done += min(st.BytesDownloaded, f.Size)
		case status == "failed":
			out.Error = st.Error
		case status == "cancelled":
			out.Stopped = true
		case repoFileInPlace(huggingface.FilePath(root, repo, f.Path), f.Size):
			out.Done += f.Size
		}
	}
	return out
}
