package huggingface

import (
	"fmt"
	"regexp"
	"strings"
)

// SafeFileID returns the URL-safe ID fragment for a GGUF filename: the
// ".gguf" suffix is dropped and slashes become "--".
func SafeFileID(filename string) string {
	return strings.ReplaceAll(strings.TrimSuffix(filename, ".gguf"), "/", "--")
}

var repoIDRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*/[A-Za-z0-9_][A-Za-z0-9._-]*$`)

// checkRepoID refuses an ID that is not "owner/name" in the characters
// Hugging Face allows, so that an ID can go into a URL or a command line
// as it is. Old one-part IDs ("gpt2") are refused too: Hugging Face only
// redirects them to a repository that has an owner.
func checkRepoID(repoID string) error {
	if !repoIDRe.MatchString(repoID) {
		return fmt.Errorf("repository ID %q must be in 'owner/name' form, with only letters, digits, '-', '_' and '.'", repoID)
	}
	return nil
}
