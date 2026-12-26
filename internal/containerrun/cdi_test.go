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
	if h := hint(errors.New(`could not select device driver "cdi" with capabilities: []`)); h == "" {
		t.Error("no hint for Docker without CDI")
	}
	if h := hint(errors.New("port is already allocated")); h != "" || hint(nil) != "" {
		t.Errorf("hint for another error: %q", h)
	}
}
