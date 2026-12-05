package api

import (
	"fmt"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// checkDownloadSpace refuses a download of need bytes that does not fit in
// the space a new download may use: free space, less the safety margin
// and the downloads in progress. When free space cannot be read, it lets
// the download start. Handlers send its error with
// http.StatusInsufficientStorage, or show it in the panel that asked.
func (s *Server) checkDownloadSpace(need int64) error {
	return s.checkSpace(need, "download")
}

// checkSpace is checkDownloadSpace for anything that writes model files;
// what names it in the message ("download", "upload").
func (s *Server) checkSpace(need int64, what string) error {
	avail := s.downloader.AvailableForDownload()
	if need <= 0 || avail < 0 || need <= avail {
		return nil
	}
	return fmt.Errorf("Not enough disk space: the %s needs %s and %s is free, after keeping %s spare and room for downloads in progress.",
		what, sizeText(need), sizeText(avail), sizeText(huggingface.DiskSafetyMarginBytes))
}
