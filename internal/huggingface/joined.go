package huggingface

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/filehash"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// A file that a repository has only in parts (#1126).
//
// Publishers cut a large model into parts ("model.rad.part-00" and so on)
// that make the file when they are put one after the other. StartJoined
// downloads such a file. It adds each part to the unfinished file
// "model.rad.part", so the disk needs the size of the file only once, and it
// checks the part before the next one starts. The file gets its final name
// when all parts are in it and right.
//
// A download that goes on reads the unfinished file first, and checks each
// part in it. So the finished file never has a part that this download did
// not check, also when the publisher replaced parts in between.

// Part is one part of a file that a repository has in parts.
type Part struct {
	// Name is the part's path in the repository.
	Name string `json:"name"`
	Size int64  `json:"size"`
	// SHA256 is empty when the host gives none. Only the size of such a part
	// is checked.
	SHA256 string `json:"sha256,omitempty"`
}

// PartsChecked reports whether a SHA-256 checks each of some parts. It is
// false for none.
func PartsChecked(parts []Part) bool {
	return len(parts) > 0 && !slices.ContainsFunc(parts, func(p Part) bool { return p.SHA256 == "" })
}

// PartsOf are the parts of a file of a repository, nil for one that the
// repository has as a whole.
func PartsOf(f modelsource.RepoFile) []Part {
	var out []Part
	for _, p := range f.Parts {
		out = append(out, Part{Name: p.Path, Size: p.Size, SHA256: p.SHA256})
	}
	return out
}

func partsSize(parts []Part) int64 {
	var n int64
	for _, p := range parts {
		n += p.Size
	}
	return n
}

// StartJoined is StartToAt for a file that the repository has in parts.
// filename is the name of the whole file, and parts are in the order in which
// they make it.
func (d *Downloader) StartJoined(source, modelID, revision, filename, destRoot string, parts []Part, onDone FileDoneFunc, owner string) (string, error) {
	if len(parts) == 0 {
		return "", errors.New("no parts to download")
	}
	return d.startDl(startReq{source: source, modelID: modelID, revision: revision, filename: filename, parts: parts,
		expectedBytes: partsSize(parts), idPrefix: startToPrefix, destRoot: destRoot, onDone: onDone, owner: owner})
}

// joinedFile is an unfinished file that gets the parts of a download.
type joinedFile struct {
	f     *os.File
	parts []Part
	// next is the part that f needs next, start is where it starts in f, and
	// have is how much of it is there. hash has those bytes.
	next        int
	start, have int64
	hash        hash.Hash
	// report is told how much of the file is there and right.
	report func(part int, done, bps int64)
}

// downloadJoined downloads the parts of dl into one file, and returns its
// size.
func (d *Downloader) downloadJoined(ctx context.Context, source, downloadID, modelID, filename, modelDir string, dl *download) (int64, error) {
	finalPath := filepath.Join(modelDir, filepath.FromSlash(filename))
	partPath := finalPath + atomicfile.PartSuffix
	total := partsSize(dl.parts)
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return 0, fmt.Errorf("creating model directory: %w", err)
	}
	// As in downloadFile, an unfinished file beside a finished one is an
	// update of it, and a finished file of another size is replaced.
	if info, err := os.Stat(finalPath); err == nil && info.Size() == total {
		if _, err := os.Stat(partPath); err != nil {
			d.forgetSize(finalPath)
			return total, nil
		}
	}

	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	j := &joinedFile{f: f, parts: dl.parts, hash: sha256.New(), report: func(part int, done, bps int64) {
		dl.broadcast(DownloadStatus{
			ID:              downloadID,
			ModelID:         modelID,
			Filename:        fmt.Sprintf("%s [%d/%d]", filename, part+1, len(dl.parts)),
			BytesDownloaded: done,
			TotalBytes:      total,
			SpeedBPS:        bps,
			Status:          "downloading",
		})
	}}
	if err := j.checkPresent(ctx); err != nil {
		return 0, err
	}
	for j.next < len(j.parts) {
		if err := ctx.Err(); err != nil {
			return j.start + j.have, err
		}
		j.report(j.next, j.start+j.have, 0)
		if err := d.fetchNextPart(ctx, source, modelID, dl.revision, j); err != nil {
			return j.start + j.have, err
		}
	}

	// On the disk before the rename, so a power failure does not leave a
	// file under its final name that lacks some of its content.
	if err := f.Sync(); err != nil {
		return total, err
	}
	if err := f.Close(); err != nil {
		return total, err
	}
	if err := os.Rename(partPath, finalPath); err != nil {
		return total, err
	}
	d.mu.Lock()
	delete(d.expected, finalPath)
	delete(d.sizes, finalPath)
	d.mu.Unlock()
	if d.hashes != nil && PartsChecked(dl.parts) {
		sums := make([]filehash.Part, len(dl.parts))
		for i, p := range dl.parts {
			sums[i] = filehash.Part{Size: p.Size, SHA256: p.SHA256}
		}
		if err := d.hashes.RecordParts(finalPath, sums); err != nil {
			slog.Warn("file hashes not saved", "path", finalPath, "error", err)
		}
	}
	return total, nil
}

// checkPresent reads what an earlier download left in the file, and finds
// where this one goes on: at the first part that is not complete or not
// right. What is there from a wrong part on is cut off.
func (j *joinedFile) checkPresent(ctx context.Context) error {
	info, err := j.f.Stat()
	if err != nil {
		return err
	}
	size := info.Size()
	for j.next < len(j.parts) && j.start < size {
		p := j.parts[j.next]
		there := min(p.Size, size-j.start)
		j.hash.Reset()
		if _, err := copyBody(ctx, j.hash, io.NewSectionReader(j.f, j.start, there), func(read, _ int64) {
			j.report(j.next, j.start+read, 0)
		}); err != nil {
			return err
		}
		if there < p.Size {
			j.have = there
			break
		}
		if !j.matches(p) {
			slog.Info("a part on the disk is not the repository's; downloading from there again", "path", j.f.Name(), "part", p.Name)
			return j.drop()
		}
		j.advance(p)
	}
	return j.f.Truncate(j.start + j.have)
}

// matches reports whether the hashed bytes are part p.
func (j *joinedFile) matches(p Part) bool {
	return p.SHA256 == "" || strings.EqualFold(hex.EncodeToString(j.hash.Sum(nil)), p.SHA256)
}

// advance goes on to the part after p, which is complete.
func (j *joinedFile) advance(p Part) {
	j.next++
	j.start += p.Size
	j.have = 0
	j.hash.Reset()
}

// drop cuts off what is there of the next part.
func (j *joinedFile) drop() error {
	j.have = 0
	j.hash.Reset()
	return j.f.Truncate(j.start)
}

// fetchNextPart downloads what is missing of the next part, and checks the
// part. A part that is not right is cut off again. One whose transfer stopped
// stays, and the next attempt goes on from there.
func (d *Downloader) fetchNextPart(ctx context.Context, source, modelID, revision string, j *joinedFile) error {
	part := j.parts[j.next]
	p := d.provider(source)
	resp, err := openFile(ctx, p, p.fileURL(modelID, revision, part.Name), j.have)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := fileStatusError(resp, source, modelID, p); err != nil {
		return err
	}
	// As in downloadFile, the status alone does not say whether this is the
	// whole part or the rest of it.
	if j.have > 0 && !modelsource.ResponseIsPartial(resp) {
		if err := j.drop(); err != nil {
			return err
		}
	}
	if _, err := j.f.Seek(j.start+j.have, io.SeekStart); err != nil {
		return err
	}
	before := j.start + j.have
	// One byte more than the part has shows that the host sends too much.
	body := io.LimitReader(resp.Body, part.Size-j.have+1)
	n, err := copyBody(ctx, io.MultiWriter(j.f, j.hash), body, func(copied, bps int64) {
		j.report(j.next, before+copied, bps)
	})
	j.have += n
	if err != nil {
		return err
	}
	problem := ""
	switch {
	case j.have > part.Size:
		problem = fmt.Sprintf("%s is larger than the %d bytes that the repository lists", part.Name, part.Size)
	case j.have < part.Size:
		problem = fmt.Sprintf("%s is %d bytes, but the repository lists %d", part.Name, j.have, part.Size)
	case !j.matches(part):
		problem = part.Name + " does not match the repository's checksum"
	}
	if problem != "" {
		if err := j.drop(); err != nil {
			return err
		}
		return errors.New(problem + "; this part was deleted, and the parts before it were kept")
	}
	j.advance(part)
	return nil
}
