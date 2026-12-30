//go:build !windows

package coredump

import (
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

// A program started after Allow gets the limit: 0 while dumps are off, the
// hard limit while they are on. Turning them off keeps the hard limit, or
// they could not be turned on again.
func TestAllowReachesStartedPrograms(t *testing.T) {
	var before syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_CORE, &before); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		allowed.Store(false)
		syscall.Setrlimit(syscall.RLIMIT_CORE, &before)
	})
	limits := func() (soft, hard string) {
		t.Helper()
		out, err := exec.Command("sh", "-c", "ulimit -Sc; ulimit -Hc").Output()
		if err != nil {
			t.Fatal(err)
		}
		f := strings.Fields(string(out))
		if len(f) != 2 {
			t.Fatalf("ulimit printed %q", out)
		}
		return f[0], f[1]
	}
	_, hard := limits()

	for _, on := range []bool{false, true, false} {
		if err := Allow(on); err != nil {
			t.Fatalf("Allow(%v): %v", on, err)
		}
		want := "0"
		if on {
			want = hard
		}
		if soft, h := limits(); soft != want || h != hard {
			t.Errorf("Allow(%v): a started program has limits %s/%s, want %s/%s", on, soft, h, want, hard)
		}
		if Allowed() != on {
			t.Errorf("Allowed() = %v after Allow(%v)", Allowed(), on)
		}
	}
}
