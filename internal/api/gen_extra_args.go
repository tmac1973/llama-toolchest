package api

// The <sd_cpp_extra_args> block: JSON in an image request's prompt with
// sd-server's own settings, such as init_image and strength. sd-server
// takes the first block and removes them all.
//
// It finds the blocks with a std::regex, which in older versions of
// libstdc++ (seen with GCC 14, not with GCC 16) recurses for every
// character. A long block, such as a photo in base64, then overflows the
// 8 MiB stack of sd-server's HTTP thread, and sd-server crashes (SIGSEGV)
// for every client of the instance.
// leejet/stable-diffusion.cpp#2576 replaces the regex. Until builds with
// it are the oldest ones in use, toolchest refuses a long block.

import (
	"encoding/json"
	"regexp"
	"strings"
)

const (
	extraArgsOpen  = "<sd_cpp_extra_args>"
	extraArgsClose = "</sd_cpp_extra_args>"
)

// maxExtraArgs is the longest <sd_cpp_extra_args> block, in bytes between
// the tags, that toolchest sends to sd-server. A small program with
// sd-server's function, built with GCC 14.2 at -O3, crashed above 47,576
// bytes (176 bytes of stack per character). A transparent 2048x2048 start
// image, for Ming-Image, takes about 22,000.
const maxExtraArgs = 32 << 10

// extraArgsRE matches sd-server's <sd_cpp_extra_args> block in a prompt.
var extraArgsRE = regexp.MustCompile(`(?s)` + extraArgsOpen + `.*?` + extraArgsClose)

// extraArgsRefusal is the error for a prompt with a block that can crash
// sd-server; nil when the prompt is safe to send.
func extraArgsRefusal(prompt string) *requestError {
	n := longestExtraArgs(prompt)
	if n <= maxExtraArgs {
		return nil
	}
	return badRequest("extra_args_too_long",
		"the %s block in the prompt is %d bytes long; sd-server can crash on more than %d. Use a smaller start image in it, and end the block with %s",
		extraArgsOpen, n, maxExtraArgs, extraArgsClose)
}

// longestExtraArgs is the length of the longest <sd_cpp_extra_args> block
// in a prompt. A block with no closing tag runs to the end of the prompt:
// sd-server searches that far for the tag, and crashes in the same way.
func longestExtraArgs(prompt string) int {
	longest := 0
	for {
		_, rest, found := strings.Cut(prompt, extraArgsOpen)
		if !found {
			return longest
		}
		var block string
		block, prompt, _ = strings.Cut(rest, extraArgsClose)
		longest = max(longest, len(block))
	}
}

// callerExtraArgs is the JSON object in the prompt's first
// <sd_cpp_extra_args> block, or nil when there is none or it is not an
// object (sd-server then refuses the block itself).
func callerExtraArgs(prompt string) map[string]any {
	m := extraArgsRE.FindString(prompt)
	if m == "" {
		return nil
	}
	var args map[string]any
	if json.Unmarshal([]byte(m[len(extraArgsOpen):len(m)-len(extraArgsClose)]), &args) != nil {
		return nil
	}
	return args
}
