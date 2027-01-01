package api

import (
	"cmp"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/process"
)

// instanceRow is what the rows of the Radiance, Basalt, Strata and fork
// instance tables share (partials/instance_row.html).
type instanceRow struct {
	// Engine is the row's data-engine, and Kind the engine's name in a
	// message: "Delete Radiance instance main?".
	Engine, Kind string
	ID           string
	// URL is the instance in the API, Query goes after each action, and
	// Target is what an action's answer replaces.
	URL, Query, Target string
	AutoStart, Locked  bool
	IdleStopMin        int
	Status             process.Status
	// Wakes is set while the instance is stopped and a request would start
	// it (idle stop on, not stopped with the Stop button).
	Wakes bool
	// WakeHold is how long that request waits; 0 is wakeHold.
	WakeHold time.Duration
	// OneGPU and OneModel are set when an instance never uses more than one
	// GPU, or never has more than one model loaded.
	OneGPU, OneModel bool
	// StartTip and StartingTip are the tooltips of the Start button and of
	// the state while it starts.
	StartTip, StartingTip string
	// StartingText replaces "starting…" while it starts, and DeleteNote says
	// what else a delete does; "" for neither.
	StartingText, DeleteNote string
}

// WakeMinutes is WakeHold in minutes.
func (r instanceRow) WakeMinutes() int { return int(cmp.Or(r.WakeHold, wakeHold).Minutes()) }

// Active reports whether the instance is starting or running.
func (r instanceRow) Active() bool { return activeState(r.Status) }

// ItsGPUs is "its GPUs", or "its GPU".
func (r instanceRow) ItsGPUs() string {
	if r.OneGPU {
		return "its GPU"
	}
	return "its GPUs"
}

// activeState reports whether an instance is starting or running.
func activeState(st process.Status) bool {
	return st.State == process.StateStarting || st.State == process.StateRunning
}

// instanceSaveView is the progress of a save from the dialog of Radiance or
// of a managed engine.
type instanceSaveView struct {
	// Engine is "radiance", "basalt" or "strata", as in the save's address.
	Engine string
	Token  string
	// Phase is what the save does now: "image", "plugins" (Radiance),
	// "check", "prepare" (Strata), "apply" (not Radiance), "reload"
	// (Radiance) or "done".
	Phase string
	// Line is the last line of the pull of Image or of the preparation, or
	// the progress of the download of Plugins (a label). Output has all the
	// lines (Strata). ImageSize is about how large an image is ("" to say
	// nothing), and CheckText and PrepareText are the texts of these phases.
	Line, Image, ImageSize, Plugins, CheckText, PrepareText string
	// Note is one more sentence for the "prepare" phase, "" for none.
	Note string

	Output []string
	// ID is the saved instance, Message what was done after the save, and
	// AskRestart asks to restart a running instance to apply it.
	ID, Message string
	AskRestart  bool
}

// Busy reports whether the save is in a phase that instance_save_busy shows.
func (v instanceSaveView) Busy() bool {
	return v.Phase == "image" || v.Phase == "plugins" || v.Phase == "check" || v.Phase == "prepare" || v.Phase == "apply"
}
