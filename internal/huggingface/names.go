package huggingface

import "strings"

// SafeFileID returns the URL-safe ID fragment for a GGUF filename: the
// ".gguf" suffix is dropped and slashes become "--".
func SafeFileID(filename string) string {
	return strings.ReplaceAll(strings.TrimSuffix(filename, ".gguf"), "/", "--")
}
