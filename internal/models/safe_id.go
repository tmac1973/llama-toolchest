package models

import "strings"

// SafeModelID returns the URL- and file-system-safe form of a repository
// ID such as "unsloth/Qwen3.5-27B-GGUF": slashes become "--". It names
// the per-model download folder and starts download and registry IDs.
// This is the one definition of the change; ModelIDFromSafe undoes it.
func SafeModelID(modelID string) string {
	return strings.ReplaceAll(modelID, "/", "--")
}

// ModelIDFromSafe returns the repository ID a safe ID or a model folder
// name stands for: "--" becomes "/" again. Hugging Face does not allow
// "--" in owner or repository names, so for its IDs this undoes
// SafeModelID exactly. A local name that held "--" itself does not come
// back as it was, so use the result for display and lookups, not as a
// key to write.
func ModelIDFromSafe(safe string) string {
	return strings.ReplaceAll(safe, "--", "/")
}
