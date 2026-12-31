package containerrun

import (
	"errors"
	"strings"
	"testing"
)

func TestCDIHint(t *testing.T) {
	hint := CDIHint("ACE Music")
	h := hint(errors.New("start container: unresolvable CDI devices nvidia.com/gpu=2"))
	if !strings.Contains(h, "nvidia-ctk cdi generate") || !strings.Contains(h, "start the ACE Music instance again") {
		t.Errorf("CDI hint = %q", h)
	}
	if h := hint(errors.New(`could not select device driver "cdi" with capabilities: []`)); !strings.Contains(h, "--cdi.enabled") {
		t.Error("no hint for Docker without CDI")
	}
	for _, other := range []string{
		"port is already allocated",
		// Podman 5.4 with crun, for a container with a read-only root.
		"start container: container engine: crun: {\"msg\":\"error executing hook `/usr/bin/nvidia-cdi-hook` (exit code: 1)\"}: OCI runtime error (HTTP 500)",
	} {
		if h := hint(errors.New(other)); h != "" {
			t.Errorf("hint for %q: %q", other, h)
		}
	}
	if h := hint(nil); h != "" {
		t.Errorf("hint for no error: %q", h)
	}
}
