package containerrun

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// The container is removed however its run ends, and so is one of the same
// name that was there before.
func TestRunToEnd(t *testing.T) {
	spec := containerapi.CreateSpec{Name: "check", Image: "radiance:1"}
	for _, tc := range []struct {
		name string
		// ends says that the program ends by itself, with exit code 3.
		ends bool
		// at is the engine call during which the caller's context ends, or
		// that gives failWith.
		at       string
		failWith error
		code     int
		err      string
	}{
		{name: "to its end", ends: true, code: 3},
		{name: "cancelled during the create", at: "create ", code: -1, err: "create container: context canceled"},
		{name: "cancelled while it runs", at: "start ", code: -1, err: "context canceled"},
		{name: "a refused start", at: "start ", failWith: errors.New("no such device"), code: -1, err: "start container: no such device"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			eng := radiancetest.NewFakeEngine(t.TempDir())
			if _, err := eng.Create(ctx, spec); err != nil {
				t.Fatal(err)
			}
			eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return tc.ends, 3, []string{"one", "two"} }
			eng.OnCall = func(_ context.Context, call string) error {
				if tc.at == "" || !strings.HasPrefix(call, tc.at) {
					return nil
				}
				if tc.failWith == nil {
					cancel()
				}
				return tc.failWith
			}
			code, lines, err := RunToEnd(ctx, eng, spec)
			if code != tc.code || (err == nil) != (tc.err == "") || err != nil && err.Error() != tc.err {
				t.Errorf("code %d, err %v; want %d, %q", code, err, tc.code, tc.err)
			}
			if tc.ends && !slices.Equal(lines, []string{"one", "two"}) {
				t.Errorf("output %q", lines)
			}
			if n := eng.Containers(); n != 0 {
				t.Errorf("%d containers left", n)
			}
		})
	}
}
