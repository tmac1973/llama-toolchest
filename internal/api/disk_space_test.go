package api

import (
	"strings"
	"testing"
)

// checkDownloadSpace lets nothing and small files through, and refuses
// a file larger than the disk with the sizes in GiB.
func TestCheckDownloadSpace(t *testing.T) {
	s := hfhServer(t)
	if s.downloader.AvailableForDownload() < 0 {
		t.Skip("free disk space cannot be read here")
	}
	for _, need := range []int64{-1, 0, 1} {
		if err := s.checkDownloadSpace(need); err != nil {
			t.Errorf("need %d: %v, want nil", need, err)
		}
	}
	err := s.checkDownloadSpace(1 << 60) // 1 EiB
	if err == nil {
		t.Fatal("1 EiB fits, want a refusal")
	}
	for _, want := range []string{"Not enough disk space", "1073741824.0 GiB", "2.0 GiB spare"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q does not contain %q", err.Error(), want)
		}
	}
}
