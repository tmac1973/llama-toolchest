// Package modelupload stores GGUF files that a user uploads from the
// browser into the models directory (#816).
//
// An upload names a model folder directly under the models directory
// ("org--repo") and a list of files, each with its path inside that
// folder. Each file is sent in chunks and written to "<file>.upload".
// That suffix keeps the file away from everything else that walks the
// models directory: the scan only takes ".gguf" files, and the Downloads
// card only lists ".part" files, whose Resume would ask Hugging Face for
// them. Finish renames every file of the upload at once, so the scan
// never sees half of a split model, and then the caller scans.
package modelupload

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/tmac1973/llama-toolchest/internal/models"
)

// Suffix marks a file that is still being uploaded.
const Suffix = ".upload"

// MaxFiles is the most files one upload may hold.
const MaxFiles = 500

// maxDepth is how many folders deep a file may sit inside the model
// folder ("Q4_K_M/MTP/x.gguf" is two).
const maxDepth = 3

// Roles of an uploaded file, guessed from its name and folder. The scan
// decides for certain after Finish; these are for the dialog.
const (
	RoleModel     = "model"
	RoleProjector = "projector"
	RoleMTP       = "mtp"
)

// Statuses of a file in a plan.
const (
	// StatusNew: nothing of the file is on the server yet.
	StatusNew = "new"
	// StatusResume: part of the file (or all of it) is in its .upload
	// file; send from Offset.
	StatusResume = "resume"
	// StatusDone: the same file, by name and size, is already in place.
	StatusDone = "done"
	// StatusConflict: a different file with this name is already in place.
	StatusConflict = "conflict"
	// StatusSkipped: part of a split model whose other parts are missing.
	StatusSkipped = "skipped"
)

// File is one file of an upload: its path inside the model folder, with
// "/" between folders, and its size in bytes.
type File struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

// PlanEntry says what will happen to one file.
type PlanEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	Role   string `json:"role"`
	Status string `json:"status"`
	// Offset is where sending starts (StatusResume), else 0.
	Offset int64 `json:"offset"`
	// Note explains a conflict or a skip.
	Note string `json:"note,omitempty"`
}

// Plan is the answer to a plan request.
type Plan struct {
	Folder  string      `json:"folder"`
	ModelID string      `json:"model_id"`
	Files   []PlanEntry `json:"files"`
	// ToSend is the number of bytes still to send.
	ToSend int64 `json:"to_send"`
}

// Partial is an unfinished upload file found on disk.
type Partial struct {
	Folder string `json:"folder"`
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
}

// OffsetError is returned by Write when the .upload file does not end
// where the chunk starts. Have is where it ends; the client sends again
// from there.
type OffsetError struct{ Have int64 }

func (e *OffsetError) Error() string {
	return fmt.Sprintf("the file on the server has %d bytes; send from there", e.Have)
}

// ErrBadRequest wraps every error that is the request's fault.
var ErrBadRequest = errors.New("bad upload request")

// badRequest is an error that is the request's fault. Its message is
// for the user, so it has no prefix; errors.Is(err, ErrBadRequest) finds it.
type badRequest struct{ msg string }

func (e *badRequest) Error() string { return e.msg }
func (e *badRequest) Unwrap() error { return ErrBadRequest }

func badf(format string, args ...any) error {
	return &badRequest{msg: fmt.Sprintf(format, args...)}
}

// Store writes uploads under one models directory.
type Store struct {
	modelsDir string

	mu    sync.Mutex
	locks map[string]*sync.Mutex // per final path
	// finishing serializes Finish, so two finishes cannot rename into
	// the same place.
	finishing sync.Mutex
}

// New returns a Store for modelsDir.
func New(modelsDir string) *Store {
	return &Store{modelsDir: modelsDir, locks: map[string]*sync.Mutex{}}
}

func (s *Store) lock(p string) func() {
	s.mu.Lock()
	l := s.locks[p]
	if l == nil {
		l = &sync.Mutex{}
		s.locks[p] = l
	}
	s.mu.Unlock()
	l.Lock()
	return l.Unlock
}

// CleanFolder checks a model folder name and returns it in its stored
// form. "org/repo" becomes "org--repo". The name must be one folder made
// of letters, digits, '.', '_' and '-', and not one of the app's own
// model folders.
func CleanFolder(name string) (string, error) {
	name = strings.TrimSpace(name)
	if strings.Count(name, "/") == 1 {
		name = strings.Replace(name, "/", "--", 1)
	}
	switch {
	case name == "":
		return "", badf("enter a model folder name")
	case len(name) > 200:
		return "", badf("the model folder name is too long")
	case strings.HasPrefix(name, "."):
		return "", badf("the model folder name cannot start with a dot")
	case models.IsAppModelsDirName(name):
		return "", badf("%s is a folder for other models; choose another name", name)
	}
	for _, r := range name {
		ok := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-'
		if !ok {
			return "", badf("the model folder name can only have letters, digits, '.', '_' and '-' (and one '/' between publisher and name)")
		}
	}
	return name, nil
}

// CleanPath checks a file's path inside the model folder: relative, with
// "/" between folders, no "." or ".." parts, at most maxDepth folders
// deep, and ending in ".gguf".
func CleanPath(p string) (string, error) {
	if p == "" {
		return "", badf("a file has no name")
	}
	if strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return "", badf("%q is not a relative path", p)
	}
	if path.Clean(p) != p {
		return "", badf("%q is not a clean path", p)
	}
	parts := strings.Split(p, "/")
	if len(parts) > maxDepth+1 {
		return "", badf("%q is too many folders deep", p)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", badf("%q has a part that is not allowed", p)
		}
		for _, r := range part {
			if r < 0x20 || r == 0x7f {
				return "", badf("%q has a control character", p)
			}
		}
	}
	if !strings.HasSuffix(strings.ToLower(p), ".gguf") {
		return "", badf("%q is not a .gguf file", p)
	}
	return p, nil
}

// Role guesses what a file is from its path.
func Role(p string) string {
	base := path.Base(p)
	if models.IsMMProjFile(base) {
		return RoleProjector
	}
	for _, dir := range strings.Split(path.Dir(p), "/") {
		if strings.EqualFold(dir, "MTP") {
			return RoleMTP
		}
	}
	return RoleModel
}

// target returns the final path of rel in folder, after checking that no
// part of it under the models directory is a symbolic link: a link could
// lead the write out of the models directory.
func (s *Store) target(folder, rel string) (string, error) {
	folder, err := CleanFolder(folder)
	if err != nil {
		return "", err
	}
	rel, err = CleanPath(rel)
	if err != nil {
		return "", err
	}
	full := filepath.Join(s.modelsDir, folder, filepath.FromSlash(rel))
	cur := s.modelsDir
	for _, part := range append([]string{folder}, strings.Split(rel, "/")...) {
		cur = filepath.Join(cur, part)
		if fi, err := os.Lstat(cur); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
			return "", badf("%s is a link; uploads do not follow links", filepath.Join(folder, filepath.FromSlash(rel)))
		}
	}
	if fi, err := os.Lstat(full + Suffix); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		return "", badf("the upload file for %s is a link", rel)
	}
	return full, nil
}

func fileSize(p string) (int64, bool) {
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return 0, false
	}
	return fi.Size(), true
}

// Plan checks an upload and says, for each file, whether it is new, can
// resume, is already there, clashes with a file already there, or is
// skipped because it is one part of a split model whose other parts are
// neither in the upload nor on disk.
func (s *Store) Plan(folder string, files []File) (*Plan, error) {
	folder, err := CleanFolder(folder)
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, badf("no .gguf files to upload")
	}
	if len(files) > MaxFiles {
		return nil, badf("an upload can have at most %d files", MaxFiles)
	}
	plan := &Plan{Folder: folder, ModelID: strings.ReplaceAll(folder, "--", "/")}
	inUpload := map[string]bool{}
	for _, f := range files {
		rel, err := CleanPath(f.Path)
		if err != nil {
			return nil, err
		}
		if f.Size <= 0 {
			return nil, badf("%s is empty", rel)
		}
		if inUpload[rel] {
			return nil, badf("%s is in the upload twice", rel)
		}
		inUpload[rel] = true
	}

	for _, f := range files {
		full, err := s.target(folder, f.Path)
		if err != nil {
			return nil, err
		}
		e := PlanEntry{Path: f.Path, Size: f.Size, Role: Role(f.Path), Status: StatusNew}
		if missing := missingShards(f.Path, inUpload, func(rel string) bool {
			_, ok := fileSize(filepath.Join(s.modelsDir, folder, filepath.FromSlash(rel)))
			return ok
		}); missing != "" {
			e.Status, e.Note = StatusSkipped, missing
		} else if have, ok := fileSize(full); ok {
			if have == f.Size {
				e.Status = StatusDone
			} else {
				e.Status, e.Note = StatusConflict, "a different file with this name is already there"
			}
		} else if have, ok := fileSize(full + Suffix); ok && have <= f.Size {
			e.Status, e.Offset = StatusResume, have
		}
		if e.Status == StatusNew || e.Status == StatusResume {
			plan.ToSend += e.Size - e.Offset
		}
		plan.Files = append(plan.Files, e)
	}
	return plan, nil
}

// missingShards returns a note when rel is one part of a split model and
// another part is neither in the upload nor on disk, else "".
func missingShards(rel string, inUpload map[string]bool, onDisk func(string) bool) string {
	dir, name := path.Split(rel)
	base, _, total, ok := models.ShardPart(name)
	if !ok {
		return ""
	}
	var missing []string
	for i := 1; i <= total; i++ {
		other := fmt.Sprintf("%s%s-%05d-of-%05d.gguf", dir, base, i, total)
		if !inUpload[other] && !onDisk(other) {
			missing = append(missing, fmt.Sprint(i))
		}
	}
	if len(missing) == 0 {
		return ""
	}
	return fmt.Sprintf("part %s of %d is missing", strings.Join(missing, ", "), total)
}

// Write appends a chunk to rel's .upload file. offset is where the chunk
// starts and total the whole file's size. A chunk at offset 0 starts the
// file again. It returns the file's new size.
func (s *Store) Write(folder, rel string, offset, total int64, body io.Reader) (int64, error) {
	full, err := s.target(folder, rel)
	if err != nil {
		return 0, err
	}
	if total <= 0 || offset < 0 || offset > total {
		return 0, badf("the offset or total size is wrong")
	}
	unlock := s.lock(full)
	defer unlock()

	if have, ok := fileSize(full); ok {
		if have == total {
			return 0, badf("%s is already there", rel)
		}
		return 0, badf("a different file named %s is already there", rel)
	}
	part := full + Suffix
	if err := os.MkdirAll(filepath.Dir(part), 0o755); err != nil {
		return 0, err
	}
	flags := os.O_WRONLY | os.O_CREATE
	if offset == 0 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return 0, err
	}
	if fi.Size() != offset {
		return 0, &OffsetError{Have: fi.Size()}
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	n, err := io.Copy(f, io.LimitReader(body, total-offset+1))
	if offset+n > total {
		_ = f.Truncate(offset)
		return 0, badf("%s is larger than its stated size", rel)
	}
	if err != nil {
		// Keep what arrived: the client resumes from the file's size.
		return offset + n, err
	}
	return offset + n, nil
}

// Finish checks that every file is complete, then renames each .upload
// file to its final name. Files that are already in place with the same
// size are left as they are. Nothing is renamed unless every file is
// ready. It returns the number of files it renamed.
func (s *Store) Finish(folder string, files []File) (int, error) {
	s.finishing.Lock()
	defer s.finishing.Unlock()
	type move struct{ from, to string }
	var moves []move
	for _, f := range files {
		full, err := s.target(folder, f.Path)
		if err != nil {
			return 0, err
		}
		if have, ok := fileSize(full); ok {
			if have == f.Size {
				continue
			}
			return 0, badf("a different file named %s is already there", f.Path)
		}
		have, ok := fileSize(full + Suffix)
		if !ok || have != f.Size {
			return 0, badf("%s is not completely uploaded", f.Path)
		}
		moves = append(moves, move{full + Suffix, full})
	}
	for i, m := range moves {
		if fh, err := os.Open(m.from); err == nil {
			_ = fh.Sync()
			fh.Close()
		}
		if err := os.Rename(m.from, m.to); err != nil {
			return i, err
		}
	}
	return len(moves), nil
}

// Discard deletes the .upload files of the given paths in folder. A path
// with no .upload file is not an error.
func (s *Store) Discard(folder string, paths []string) error {
	for _, p := range paths {
		full, err := s.target(folder, p)
		if err != nil {
			return err
		}
		unlock := s.lock(full)
		err = os.Remove(full + Suffix)
		unlock()
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		s.removeEmptyDirs(filepath.Dir(full))
	}
	return nil
}

// removeEmptyDirs removes dir and its parents while they are empty, up
// to the models directory, which stays. A discarded upload then leaves
// no empty model folder behind. os.Remove fails on a folder that is not
// empty, which ends the walk.
func (s *Store) removeEmptyDirs(dir string) {
	for {
		rel, err := filepath.Rel(s.modelsDir, dir)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			return
		}
		if os.Remove(dir) != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// Partials lists every unfinished upload file in the models directory,
// outside the app's own model folders.
func (s *Store) Partials() []Partial {
	var out []Partial
	root := s.modelsDir
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return nil
		}
		if d.IsDir() {
			if p != root && !strings.Contains(rel, string(filepath.Separator)) && models.IsAppModelsDirName(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), Suffix) || !d.Type().IsRegular() {
			return nil
		}
		parts := strings.SplitN(filepath.ToSlash(rel), "/", 2)
		if len(parts) < 2 {
			return nil
		}
		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		out = append(out, Partial{Folder: parts[0], Path: strings.TrimSuffix(parts[1], Suffix), Bytes: info.Size()})
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Folder != out[j].Folder {
			return out[i].Folder < out[j].Folder
		}
		return out[i].Path < out[j].Path
	})
	return out
}
