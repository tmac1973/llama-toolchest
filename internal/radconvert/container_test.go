package radconvert

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// faultyEngine is a FakeEngine whose List and Logs can fail.
type faultyEngine struct {
	*radiancetest.FakeEngine
	listErr error
	logs    func(ctx context.Context) (<-chan string, error)
}

func (f *faultyEngine) List(ctx context.Context, key string) ([]containerapi.ContainerSummary, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.FakeEngine.List(ctx, key)
}

func (f *faultyEngine) Logs(ctx context.Context, id string, follow bool, since time.Time) (<-chan string, error) {
	if f.logs != nil {
		return f.logs(ctx)
	}
	return f.FakeEngine.Logs(ctx, id, follow, since)
}

var _ radiance.Engine = (*faultyEngine)(nil)

// blockCreate holds each create until its context ends, and tells when one
// came in.
func blockCreate(eng *radiancetest.FakeEngine) <-chan struct{} {
	creating := make(chan struct{}, 1)
	eng.OnCall = func(ctx context.Context, call string) error {
		if strings.HasPrefix(call, "create ") {
			creating <- struct{}{}
			<-ctx.Done()
		}
		return nil
	}
	return creating
}

func TestCancelDuringCreateLeavesNoContainer(t *testing.T) {
	g := newRunnerRig(t)
	creating := blockCreate(g.eng)
	g.Start()
	id := g.enqueue(g.job()).ID
	<-creating
	if err := g.Cancel(id); err != nil {
		t.Fatal(err)
	}
	g.waitFor(id, JobStatusCanceled)
	g.waitIdle()
	if g.eng.Called("create ") != 1 || g.eng.Containers() != 0 {
		t.Errorf("%d creates, %d containers left", g.eng.Called("create "), g.eng.Containers())
	}
}

func TestContainerThatCannotBeRemovedIsReported(t *testing.T) {
	g := newRunnerRig(t)
	g.eng.OnCall = func(_ context.Context, call string) error {
		if strings.HasPrefix(call, "remove ") {
			return errors.New("device busy")
		}
		return nil
	}
	g.Start()
	id := g.enqueue(g.job()).ID
	g.waitFor(id, JobStatusCompleted)
	if log := g.jobLog(id); !strings.Contains(log, "Could not remove the container llama-toolchest-radconv-"+id) || !strings.Contains(log, "device busy") {
		t.Errorf("log:\n%s", log)
	}
	g.waitIdle()

	// The next start of toolchest says so too, and goes on.
	job := g.job()
	job.ID, job.Status, job.SuspendedRadianceIDs = "conv-2", JobStatusRunning, []string{"main"}
	if err := g.store.AddJob(job); err != nil {
		t.Fatal(err)
	}
	if err := g.RecoverOnStartup(context.Background()); err == nil || !strings.Contains(err.Error(), "device busy") {
		t.Errorf("RecoverOnStartup: %v", err)
	}
	if got := g.saved("conv-2"); got.Status != JobStatusFailed || len(got.SuspendedRadianceIDs) != 0 {
		t.Errorf("recovery stopped at the container: %+v", got)
	}
}

func TestRecoverOnStartupReportsAnUnreachableEngine(t *testing.T) {
	g := newRunnerRig(t)
	job := g.job()
	job.ID, job.Status = "conv-1", JobStatusRunning
	if err := g.store.AddJob(job); err != nil {
		t.Fatal(err)
	}
	g.newRunner(&faultyEngine{FakeEngine: g.eng, listErr: errors.New("no socket")}, nil)
	if err := g.RecoverOnStartup(context.Background()); err == nil || !strings.Contains(err.Error(), "no socket") {
		t.Errorf("RecoverOnStartup: %v", err)
	}
	if got := g.saved("conv-1"); got.Status != JobStatusFailed {
		t.Errorf("job = %s, want failed", got.Status)
	}
}

func TestUnreadableOutputIsReported(t *testing.T) {
	g := newRunnerRig(t)
	g.newRunner(&faultyEngine{FakeEngine: g.eng, logs: func(context.Context) (<-chan string, error) {
		return nil, errors.New("log driver none")
	}}, nil)
	g.setOnStart(g.failing("", 4))
	g.Start()
	id := g.enqueue(g.job()).ID
	if got := g.waitFor(id, JobStatusFailed); !strings.HasSuffix(got.Error, "exited with code 4") {
		t.Errorf("error = %q", got.Error)
	}
	if log := g.jobLog(id); !strings.Contains(log, "Could not read the output") || !strings.Contains(log, "log driver none") {
		t.Errorf("log:\n%s", log)
	}
}

// A process that the program left behind can keep the output open.
func TestEndlessOutputDoesNotHoldTheJob(t *testing.T) {
	old := logDrainTimeout
	logDrainTimeout = 20 * time.Millisecond
	t.Cleanup(func() { logDrainTimeout = old })
	g := newRunnerRig(t)
	streamed := make(chan struct{})
	g.newRunner(&faultyEngine{FakeEngine: g.eng, logs: func(ctx context.Context) (<-chan string, error) {
		lines := make(chan string)
		go func() {
			defer close(streamed)
			for i := 0; ; i++ {
				select {
				case lines <- fmt.Sprintf("line %d", i):
				case <-ctx.Done():
					return
				}
			}
		}()
		return lines, nil
	}}, nil)
	g.setOnStart(g.failing("", 5))
	g.Start()
	id := g.enqueue(g.job()).ID
	if got := g.waitFor(id, JobStatusFailed); !strings.Contains(got.Error, "exited with code 5:\nline ") {
		t.Errorf("error = %q, want the last lines", got.Error)
	}
	select {
	case <-streamed:
	case <-time.After(testutil.EventuallyTimeout):
		t.Error("the output is still read after the end of the job")
	}
}

func TestLogThatCannotBeSavedIsReported(t *testing.T) {
	g := newRunnerRig(t)
	id := g.enqueue(g.job()).ID
	if err := os.MkdirAll(JobLogPath(g.dataDir, id), 0o755); err != nil {
		t.Fatal(err)
	}
	g.Start()
	g.waitFor(id, JobStatusCompleted)
	if log := g.jobLog(id); !strings.Contains(log, "This log is not saved to a file") || !strings.Contains(log, "wrote .rad") {
		t.Errorf("log:\n%s", log)
	}
}

func TestOutputTail(t *testing.T) {
	var tail outputTail
	for i := range 30 {
		tail.add(fmt.Sprintf("layer %d", i))
	}
	if msg := tail.exitError("c", 1).Error(); strings.Contains(msg, "layer 14\n") || !strings.HasSuffix(msg, "layer 28\nlayer 29") {
		t.Errorf("without a reason: %q, want the last 15 lines", msg)
	}
	for _, line := range []string{"  model DID NOT FIT", "  needs 3 GiB more", "layer 30"} {
		tail.add(line)
	}
	if msg := tail.exitError("c", 1).Error(); msg != "container c exited with code 1:\nmodel DID NOT FIT\nneeds 3 GiB more" {
		t.Errorf("with a reason: %q", msg)
	}
	if msg := (&outputTail{}).exitError("c", 1).Error(); msg != "container c exited with code 1" {
		t.Errorf("without output: %q", msg)
	}
}
