package strata

import (
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path"
	"path/filepath"

	"github.com/tmac1973/llama-toolchest/internal/containerrun"
	"github.com/tmac1973/llama-toolchest/internal/managed"
)

// Preview asks the Strata of an image what files would be that are not on
// this machine yet. Only their names and sizes are known, and that is enough:
// Strata recognises a build by the exact sizes of its files, so it also
// recognises a fine-tune that has the layout of a published build. In each
// group, File.Path is any path that ends with the file's name.
//
// It is a forecast. A real scan reads the files too, so it can also find a
// build that this one does not. The tokenizer is not part of the answer.
func (s *Scanner) Preview(ctx context.Context, eng containerrun.Engine, place managed.Place, image string, groups []Group) ([]Found, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	ask := make([]int, len(groups))
	for i := range ask {
		ask[i] = i
	}
	answers, err := runScan(ctx, eng, place, image, groups, ask, writeStandIns)
	if err != nil {
		return nil, err
	}
	found := make([]Found, len(groups))
	for i, a := range answers {
		found[i] = a.found
	}
	return found, nil
}

// writeStandIns makes the folder dir with a stand-in for each file of a
// group. It has the name and the size of the file, and only the first bytes,
// which say what kind of file it is. So it takes almost no space.
func writeStandIns(dir string, g Group) error {
	if err := checkLinkNames(g, scanName); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil { // whatever the umask is
		return err
	}
	for _, f := range g {
		if err := writeStandIn(filepath.Join(dir, path.Base(f.Path)), f.Size); err != nil {
			return fmt.Errorf("the check of %s before its download: %w", path.Base(f.Path), err)
		}
	}
	return nil
}

func writeStandIn(file string, size int64) error {
	head := []byte("STRATA\x00\x01")
	if path.Ext(file) == ggufSuffix {
		// Version 3, without tensors and without metadata.
		head = binary.LittleEndian.AppendUint32([]byte("GGUF"), 3)
		head = append(head, make([]byte, 16)...)
	}
	if err := os.WriteFile(file, head, 0o644); err != nil {
		return err
	}
	if err := os.Chmod(file, 0o644); err != nil {
		return err
	}
	// The rest of the file is a hole, which the disk does not store.
	return os.Truncate(file, max(size, int64(len(head))))
}
