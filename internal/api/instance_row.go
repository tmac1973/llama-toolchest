package api

import "github.com/tmac1973/llama-toolchest/internal/process"

// instanceRow is what the rows of the Radiance, Basalt and fork instance
// tables share (partials/instance_row.html).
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
	// OneGPU and OneModel are set when an instance never uses more than one
	// GPU, or never has more than one model loaded.
	OneGPU, OneModel bool
	// StartTip and StartingTip are the tooltips of the Start button and of
	// the state while it starts.
	StartTip, StartingTip string
}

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

// instanceSaveView is the progress of a save from the Radiance or the
// Basalt dialog.
type instanceSaveView struct {
	// Engine is "radiance" or "basalt", as in the save's address.
	Engine string
	Token  string
	// Phase is what the save does now: "image", "check", "apply" (Basalt),
	// "reload" (Radiance) or "done".
	Phase string
	// Line is the last line of the pull of Image, ImageSize about how large
	// an image is ("" to say nothing), and CheckText the text of the check.
	Line, Image, ImageSize, CheckText string
	// ID is the saved instance, Message what was done after the save, and
	// AskRestart asks to restart a running instance to apply it.
	ID, Message string
	AskRestart  bool
}

// Busy reports whether the save is in a phase that both engines have.
func (v instanceSaveView) Busy() bool {
	return v.Phase == "image" || v.Phase == "check" || v.Phase == "apply"
}
