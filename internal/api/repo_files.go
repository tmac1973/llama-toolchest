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

// What the engines with their own folder in the models folder share
// (Radiance, Basalt and Strata): a search of Hugging Face by the tag of a
// format, and downloads of some files of a repo into that folder.

// validHubRepo accepts "Owner/name" with no path tricks.
func validHubRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && owner != "" && name != "" && !strings.Contains(name, "/") &&
		owner != "." && owner != ".." && name != "." && name != ".." && !strings.ContainsAny(repo, `\`)
}

// tagSearchTTL is how long one search's results are kept, so opening a
// card again does not ask the Hub again.
const tagSearchTTL = 5 * time.Minute

// hubTagSearch lists the repos that ts looks for, from the cache when the
// same search is recent.
func (s *Server) hubTagSearch(ctx context.Context, ts huggingface.TagSearch) ([]huggingface.TaggedModel, error) {
	if list, ok := s.tagSearches.Get(ts, tagSearchTTL); ok {
		return list, nil
	}
	search := s.hfClient.SearchTag
	if s.tagSearchFake != nil {
		search = s.tagSearchFake
	}
	list, err := search(ctx, ts)
	if err != nil {
		return nil, err
	}
	s.tagSearches.Set(ts, list)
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

// wantedFile is a file to download from a Hugging Face repo.
type wantedFile struct {
	Repo string
	// Revision is a commit, "" for the newest one.
	Revision string
	// A download with a SHA256 is deleted when it does not match.
	modelsource.RepoFile
}

// dest is where the file goes under root.
func (f wantedFile) dest(root string) string { return huggingface.FilePath(root, f.Repo, f.Path) }

// id is the downloader's ID of the file. The shards of a split GGUF have the
// same one, because the downloader gets them together.
func (f wantedFile) id() string { return huggingface.StartToID(f.Repo, f.Path) }

// wantedFiles are the newest files of one repo. Only their size is checked,
// and the SHA-256 of each part of a file that the repo has in parts.
func wantedFiles(repo string, files []modelsource.RepoFile) []wantedFile {
	out := make([]wantedFile, len(files))
	for i, f := range files {
		out[i] = wantedFile{Repo: repo, RepoFile: modelsource.RepoFile{Path: f.Path, Size: f.Size, Parts: f.Parts}}
	}
	return out
}

// partBytes is what an earlier download left of a file.
func partBytes(root string, f wantedFile) int64 {
	if part, err := os.Stat(f.dest(root) + atomicfile.PartSuffix); err == nil && (f.Size == 0 || part.Size() <= f.Size) {
		return part.Size()
	}
	return 0
}

// missingBytes is what is still to download of some files, to have them
// under root. A download goes on from what an earlier one left.
func missingBytes(root string, files []wantedFile) int64 {
	var missing int64
	for _, f := range files {
		if !repoFileInPlace(f.dest(root), f.Size) {
			missing += f.Size - min(f.Size, partBytes(root, f))
		}
	}
	return missing
}

// startRepoFiles starts the downloads of those files that are not under root
// yet. It returns the downloader's ID for each file, "" for one that is in
// place. owner is who gets them after a restart, and engine names it in the
// log. done runs after each download; it can be nil. A refusal for the disk
// space is a noSpaceError.
func (s *Server) startRepoFiles(root string, files []wantedFile, owner downloadOwner, engine string, done func()) ([]string, error) {
	if err := s.checkDownloadSpace(missingBytes(root, files)); err != nil {
		return nil, noSpaceError{err}
	}
	// The shards of a set download together, so one that is in place waits
	// for the others.
	wanted := map[string]bool{}
	for _, f := range files {
		if dest := f.dest(root); !repoFileInPlace(dest, f.Size) {
			wanted[f.id()] = true
			s.downloader.ExpectSize(dest, f.Size)
			if f.SHA256 != "" {
				s.downloader.ExpectSHA256(dest, f.SHA256)
			}
		}
	}
	ids := make([]string, len(files))
	started := map[string]bool{}
	for i, f := range files {
		id := f.id()
		if !wanted[id] {
			continue
		}
		if ids[i] = id; started[id] {
			continue
		}
		started[id] = true
		// onDone keeps the file out of the LLM registry: without it the
		// downloader would register it as a language model.
		got, err := s.startRepoFile(root, f,
			func(p string, n int64) {
				slog.Info(engine+" model file downloaded", "path", p, "bytes", n)
				if done != nil {
					done()
				}
			}, encodeDownloadOwner(owner))
		if err != nil && got == "" {
			return nil, fmt.Errorf("starting %s: %w", f.Path, err)
		}
	}
	return ids, nil
}

// startRepoFile starts the download of one file to its place under root. It
// puts a file together that the repo has in parts.
func (s *Server) startRepoFile(root string, f wantedFile, done huggingface.FileDoneFunc, owner string) (string, error) {
	if parts := huggingface.PartsOf(f.RepoFile); len(parts) > 0 {
		return s.downloader.StartJoined(modelsource.SourceHuggingFace, f.Repo, f.Revision, f.Path, root, parts, done, owner)
	}
	return s.downloader.StartToAt(modelsource.SourceHuggingFace, f.Repo, f.Revision, f.Path, root, f.Size, done, owner)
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
	// Status is the downloader's status of each ID, "" for one that it does
	// not know.
	Status map[string]string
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
//
// A caller that also looks for the files on the disk must do that after this
// call. The downloader puts a file in place first and then says that it is
// complete, so a file that is complete here is on the disk. In the other
// order, a file that arrives between the two is missing on the disk and not
// downloading either.
func (s *Server) repoFilesState(root string, files []wantedFile, ids []string) repoFilesState {
	out := repoFilesState{Status: map[string]string{}}
	// A set of shards has one download, which counts the bytes of all.
	sets := map[string]int64{}
	for i, f := range files {
		out.Total += f.Size
		sets[ids[i]] += f.Size
	}
	counted := map[string]bool{}
	for i, f := range files {
		var status string
		var st huggingface.DownloadStatus
		if ids[i] != "" {
			st, _ = s.downloader.Status(ids[i])
			status = st.Status
			out.Status[ids[i]] = status
		}
		switch {
		case status == "downloading":
			out.Downloading = true
			if !counted[ids[i]] {
				counted[ids[i]] = true
				out.Done += min(st.BytesDownloaded, sets[ids[i]])
			}
		case status == "failed":
			out.Error = st.Error
		case status == "cancelled":
			out.Stopped = true
		case repoFileInPlace(f.dest(root), f.Size):
			out.Done += f.Size
		}
	}
	return out
}
