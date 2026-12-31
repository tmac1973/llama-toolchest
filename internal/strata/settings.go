package strata

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/tmac1973/llama-toolchest/internal/shellwords"
)

// Why a setting may not be set.
const (
	setByToolchest = "llama-toolchest sets it"
	setByModel     = "the chosen model sets it"
	notAllowed     = "llama-toolchest does not allow it"
)

// reservedOptions are the options of Strata's setup that SetupArgs may not
// have: those that toolchest sets, and those that change where files are,
// download, update or build something, or open a page. In a fixed order, so
// that the message for an abbreviation is always the same.
var reservedOptions = []struct{ name, why string }{
	{"--context", "use the context field"},
	{"--parallel", "use the field for requests at once"},
	{"--vision", "use the image input field"},
	{"--kv", "use the KV cache field"},
	{"--mtp", "use the draft model field"},
	{"--mtp-sidecar", "use the draft model field"},
	{"--gpu", "use the GPU field"},
	{"--gpus", "use the GPU field"},
	{"--gpu-roles", "use the GPU field"},
	{"--model", setByModel},
	{"--family", setByModel},
	{"--gguf-dir", setByModel},
	{"--gguf-file", setByModel},
	{"--models-dir", setByModel},
	{"--custom-label", setByModel},
	{"--yes", setByToolchest},
	{"--no-start", setByToolchest},
	{"--data-dir", setByToolchest},
	{"--host", setByToolchest},
	{"--port", setByToolchest},
	{"--api-key", setByToolchest},
	{"--setup", notAllowed},
	{"--set-default-data-dir", notAllowed},
	{"--move-data", notAllowed},
	{"--move-to-main", notAllowed},
	{"--build", notAllowed},
	{"--source", notAllowed},
	{"--set-source", notAllowed},
	{"--skip-build", notAllowed},
	{"--prebuilt", notAllowed},
	{"--prepared-beside-files", notAllowed},
	{"--update", notAllowed},
	{"--update-tier", notAllowed},
	{"--rollback-engine", notAllowed},
	{"--feed", notAllowed},
	{"--browser", notAllowed},
	{"--no-browser", notAllowed},
	{imageOptions, notAllowed},
}

// imageOptions starts the options for making images, which download models.
const imageOptions = "--image"

// SplitSetupArgs splits an instance's SetupArgs into words, with quotes as
// in a shell, and refuses the reserved options. It refuses an abbreviation
// of one too, because Strata's option parser accepts it.
func SplitSetupArgs(line string) ([]string, error) {
	args, err := shellwords.Split(line)
	if err != nil {
		return nil, err
	}
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if !strings.HasPrefix(name, "--") || name == "--" {
			continue
		}
		if why := reservedOption(name); why != "" {
			return nil, fmt.Errorf("%s may not be set: %s", name, why)
		}
	}
	return args, nil
}

func reservedOption(name string) string {
	for _, o := range reservedOptions {
		if name == o.name {
			return o.why
		}
	}
	if strings.HasPrefix(name, imageOptions) {
		return notAllowed
	}
	for _, o := range reservedOptions {
		if strings.HasPrefix(o.name, name) {
			return fmt.Sprintf("it can be short for %s, and %s", o.name, o.why)
		}
	}
	return ""
}

// envPrefix starts the name of every variable of Strata.
const envPrefix = "STRATA_"

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// reservedEnv are the variables that Env may not have, with the reason.
var reservedEnv = map[string]string{
	"STRATA_API_KEY":         setByToolchest,
	"STRATA_NO_ACQUIRE":      setByToolchest,
	"STRATA_NO_AUTO_UPDATE":  setByToolchest,
	"STRATA_UPDATE_CHECK":    setByToolchest,
	"STRATA_CONTROL_INSTALL": setByToolchest,
	"STRATA_NEED_ENGINE":     setByToolchest,
	"STRATA_HOME":            notAllowed,
}

// checkEnv refuses a variable that is not one of Strata's, that toolchest
// sets, or that changes where Strata's files are.
func checkEnv(env []string) error {
	for _, e := range env {
		name, value, ok := strings.Cut(e, "=")
		if !ok || !envName.MatchString(name) || strings.ContainsAny(value, "\x00\r\n") {
			return fmt.Errorf("%q must have the form %sNAME=value", e, envPrefix)
		}
		if !strings.HasPrefix(name, envPrefix) {
			return fmt.Errorf("%s may not be set: only variables that start with %s are allowed", name, envPrefix)
		}
		why := reservedEnv[name]
		if strings.HasSuffix(name, "_DIR") {
			why = notAllowed
		}
		if why != "" {
			return fmt.Errorf("%s may not be set: %s", name, why)
		}
	}
	return nil
}
