package api

// Helpers for the downloads of a model set (generation, fork and Radiance
// sets): each set keeps the downloader IDs of its files, and these read or
// stop them.

// setDownloadState is what a set's downloads report.
type setDownloadState struct {
	// Running is true while one of the downloads runs, or while its file is
	// recorded in the set; Bytes is what the running ones have written so far.
	Running bool
	Bytes   int64
	// FailedError is the error of a failed download, if there is one.
	FailedError string
}

// downloadState reads the downloads with these IDs. An ID the downloader
// no longer knows is left out. A caller that also reads whether the set is
// complete must do that after this call: a set whose downloads do not run any
// more is then recorded as complete.
func (s *Server) downloadState(ids []string) setDownloadState {
	var st setDownloadState
	for _, id := range ids {
		running := s.downloader.Running(id) // before Status, which then has the error
		d, ok := s.downloader.Status(id)
		if !ok {
			continue
		}
		switch {
		case running || d.Status == "downloading":
			st.Running = true
			st.Bytes += d.BytesDownloaded
		case d.Status == "failed":
			st.FailedError = d.Error
		}
	}
	return st
}

// cancelRunning stops each of the downloads with these IDs that still
// runs.
func (s *Server) cancelRunning(ids []string) {
	for _, id := range ids {
		if d, ok := s.downloader.Status(id); ok && d.Status == "downloading" {
			s.downloader.Cancel(id)
		}
	}
}

// freeDownloadGB is the free space a new download may use, in GB, or -1
// when it is not known.
func (s *Server) freeDownloadGB() float64 {
	if avail := s.downloader.AvailableForDownload(); avail >= 0 {
		return float64(avail) / 1e9
	}
	return -1
}

// setProgress is a set's size and the part of it on disk, in GB, and the
// percent done. done above total counts as total.
func setProgress(done, total int64) (doneGB, totalGB float64, percent int) {
	done = min(done, total)
	if total > 0 {
		percent = int(done * 100 / total)
	}
	return float64(done) / 1e9, float64(total) / 1e9, percent
}
