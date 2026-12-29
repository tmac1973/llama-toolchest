package containerrun

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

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

// onLine gets each line while the program runs. The call returns only
// after the last one.
func TestRunToEndLines(t *testing.T) {
	eng := radiancetest.NewFakeEngine(t.TempDir())
	started := make(chan struct{})
	eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) {
		close(started)
		return false, 0, nil
	}
	got := make(chan string, 10)
	type result struct {
		code  int
		lines []string
		err   error
	}
	ended := make(chan result, 1)
	go func() {
		code, lines, err := RunToEndLines(context.Background(), eng, containerapi.CreateSpec{Name: "prepare", Image: "radiance:1"}, func(l string) { got <- l })
		ended <- result{code, lines, err}
	}()
	<-started
	for _, line := range []string{"25%", "50%"} {
		eng.Emit("prepare", line)
		if l := <-got; l != line {
			t.Errorf("onLine got %q, want %q", l, line)
		}
	}
	select {
	case r := <-ended:
		t.Fatalf("it ended before the program: %+v", r)
	default:
	}
	eng.Emit("prepare", "done")
	eng.ExitCtr("prepare", 4)
	r := <-ended
	if r.code != 4 || r.err != nil || !slices.Equal(r.lines, []string{"25%", "50%", "done"}) {
		t.Errorf("result %+v", r)
	}
	if len(got) != 1 || <-got != "done" {
		t.Error("onLine did not get the last line once")
	}
	if n := eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
}

// noStream is an engine whose log cannot be followed.
type noStream struct {
	Engine
	// lines is how many lines a stream gives before it ends; below 0 there
	// is no stream.
	lines int
}

func (n noStream) Logs(ctx context.Context, id string, follow bool, since time.Time) (<-chan string, error) {
	if !follow {
		return n.Engine.Logs(ctx, id, follow, since)
	}
	if n.lines < 0 {
		return nil, errors.New("no log driver")
	}
	out := make(chan string, n.lines)
	for i := range n.lines {
		out <- []string{"one", "two", "three"}[i]
	}
	close(out)
	return out, nil
}

// onLine gets the lines that the stream did not have at the end, and none
// twice.
func TestRunToEndLinesWithoutStream(t *testing.T) {
	want := []string{"one", "two", "three"}
	for _, streamed := range []int{-1, 0, 1, 3} {
		eng := radiancetest.NewFakeEngine(t.TempDir())
		eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return true, 0, want }
		var got []string
		code, lines, err := RunToEndLines(context.Background(), noStream{eng, streamed}, containerapi.CreateSpec{Name: "p", Image: "radiance:1"},
			func(l string) { got = append(got, l) })
		if code != 0 || err != nil || !slices.Equal(lines, want) || !slices.Equal(got, want) {
			t.Errorf("%d lines streamed: code %d, err %v, lines %q, onLine got %q", streamed, code, err, lines, got)
		}
	}
}

// A cancelled run ends at once, calls onLine no more, and leaves no
// container.
func TestRunToEndLinesCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	eng := radiancetest.NewFakeEngine(t.TempDir())
	eng.OnStart = func(containerapi.CreateSpec) (bool, int, []string) { return false, 0, []string{"working"} }
	returned := false
	code, _, err := RunToEndLines(ctx, eng, containerapi.CreateSpec{Name: "p", Image: "radiance:1"}, func(l string) {
		if returned {
			t.Errorf("onLine got %q after the return", l)
		}
		cancel()
	})
	returned = true
	if code != -1 || !errors.Is(err, context.Canceled) {
		t.Errorf("code %d, err %v", code, err)
	}
	if n := eng.Containers(); n != 0 {
		t.Errorf("%d containers left", n)
	}
}
