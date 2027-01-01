package api

import (
	"cmp"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/evaluate"
)

// What the downloads and the search results of Radiance, Basalt and Strata models
// share (partials/model_download.html).

// The states of a model's download, in the pages and in the API.
const (
	downloadMissing = "missing"
	downloadRunning = "downloading"
	// downloadUnpacking: the file is there, and toolchest unpacks it. Only
	// Radiance's plugin sets have this state.
	downloadUnpacking = "unpacking"
	// downloadUnfinished: a part of it is on disk, and nothing downloads
	// the rest: paused, or stopped by a restart.
	downloadUnfinished = "unfinished"
	downloadFailed     = "failed"
	downloadDone       = "done"
)

// percentOnDisk is how much of size is there, 0 when size is not known.
func percentOnDisk(there, size int64) int {
	if size <= 0 {
		return 0
	}
	return int(min(100, there*100/size))
}

// modelDownload is a download's state, for the model_download partial.
type modelDownload struct {
	// Engine is "radiance", "basalt" or "strata", as in the addresses.
	Engine  string
	State   string
	Percent int
	Error   string
	// SizeBytes is the size of the download, 0 when not known, and OnDisk
	// what is there of an unfinished one.
	SizeBytes, OnDisk int64
	// StatusURL is where the partial polls its state, and PostURL where the
	// button posts, "" for the engine's model download.
	StatusURL, PostURL string
	// Vals is what the button posts, Tip its tooltip, and ShowSize adds the
	// size to its text.
	Vals, Tip string
	ShowSize  bool
	// DoneTip is the tooltip of a model that is there, and DoneURL where
	// its text leads, "" for no link.
	DoneTip, DoneURL string
}

// Label is the button's text.
func (d modelDownload) Label() string {
	switch {
	case d.State == downloadFailed:
		return "Retry"
	case d.State == downloadUnfinished:
		return "Resume"
	case d.ShowSize && d.SizeBytes > 0:
		return "Download (" + evaluate.FormatBytes(d.SizeBytes) + ")"
	}
	return "Download"
}

// StartURL is where the button posts.
func (d modelDownload) StartURL() string {
	return cmp.Or(d.PostURL, "/api/"+d.Engine+"/models/download")
}

// Polls reports whether the state changes by itself.
func (d modelDownload) Polls() bool {
	return d.State == downloadRunning || d.State == downloadUnpacking
}

// hubDay is the day a repo last changed, for a search result.
func hubDay(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

// hubRowFiles is the button of a search result that lists what the repo
// has, and the place for that list (the partials hub_row_files and
// hub_row_button).
type hubRowFiles struct {
	Engine string
	Index  int
	Repo   string
	// Label is the button's text, Tip its tooltip and ErrorLabel the title
	// of a refusal.
	Label, Tip, ErrorLabel string
}
