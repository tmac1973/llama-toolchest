package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/glb"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// Scripts that stand for skintokens-cli, which gets "rig <models> <input>
// <output> …". rigEcho gives the input back as the output.
const (
	rigOnGPU = "echo 'backend: gpu Fake Radeon' >&2\n"
	rigEcho  = rigOnGPU + `cp "$3" "$4"` + "\necho \"learned skeleton and skin weights written to $4\""
	rigHang  = rigOnGPU + "exec sleep 30"
)

// useRigEngine makes script the skin-tokens.cpp build of s.
func useRigEngine(t *testing.T, s *Server, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell-script fake")
	}
	bin := filepath.Join(t.TempDir(), "skintokens-cli")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	useSkinTokensBuild(t, s, bin)
}

// rigServer is a server with the instance "rig" on GPU 0, which has a
// reservation and runs script as its engine.
func rigServer(t *testing.T, script string) *Server {
	t.Helper()
	s := skinTokensServer(t)
	useRigEngine(t, s, script)
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true, ReservedMiB: 5632})
	t.Cleanup(func() { s.genMgr.Stop("rig") })
	return s
}

// rig runs the engine once for the instance "rig", as a job does.
func rig(ctx context.Context, s *Server, mesh string) (string, error) {
	inst, set, err := s.prepareRig(ctx, "rig", 0)
	if err != nil {
		return "", err
	}
	out, err := s.runRig(ctx, inst, set, []byte(mesh), 7)
	return string(out), err
}

// nothingLeft checks that no program and no file of a run is left.
func nothingLeft(t *testing.T, s *Server) {
	t.Helper()
	if s.genMgr.IsActive("rig") {
		t.Error("the program still counts as running")
	}
	if left, _ := os.ReadDir(s.rigRunsDir("rig")); len(left) != 0 {
		t.Errorf("files of a run are left: %v", left)
	}
}

func rigAction(s *Server, id, action string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	s.handleGenInstanceAction(rec, instanceReq("POST", "/", id, action, nil))
	return rec
}

func rigRow(t *testing.T, s *Server) genInstanceRow {
	t.Helper()
	for _, row := range s.genInstanceRows(s.gen) {
		if row.ID == "rig" {
			return row
		}
	}
	t.Fatal("no row for the instance")
	return genInstanceRow{}
}

// busyLLM is a server whose loaded LLM has a request in progress and is in
// the way of the instance "rig", with eviction on. prepareRig waits until end
// is called.
func busyLLM(t *testing.T) (s *Server, f *fakeRouter, end func()) {
	t.Helper()
	s, f = roomServer(t)
	withGen(t, s)
	addSkinTokens(t, s)
	useRigEngine(t, s, rigEcho)
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	// The card's room is 28,818 MiB, and the LLM takes 20,480 of it.
	addInstance(t, s, generation.Instance{ID: "rig", ModelSetID: "skintokens-f16", Enabled: true, ReservedMiB: 12000})
	addRoomModel(t, s, "a", 18)
	loaded(t, s, f, "a")
	end, err := s.llmUse.begin(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(end)
	return s, f, end
}

// An instance can change while a job waits for room on its GPU. The job then
// gets the reason, and nothing starts.
func TestPrepareRigLooksAgainAfterTheWait(t *testing.T) {
	change := func(fn func(*generation.Instance)) func(*testing.T, *Server) {
		return func(t *testing.T, s *Server) {
			if err := s.gen.EditInstance("rig", fn); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, tc := range map[string]struct {
		change func(*testing.T, *Server)
		want   error
	}{
		"nothing changed": {func(*testing.T, *Server) {}, nil},
		"disabled": {func(t *testing.T, s *Server) {
			if rec := rigAction(s, "rig", "disable"); rec.Code != http.StatusOK {
				t.Errorf("disable: %d %s", rec.Code, rec.Body)
			}
		}, errRigDisabled},
		"another GPU": {change(func(i *generation.Instance) { i.GPU = 1 }), errRigMoved},
		"an image set": {func(t *testing.T, s *Server) {
			rec := saveInstance(s, "rig", url.Values{"model_set": {"ming-image"}, "gpu": {"0"}})
			if rec.Code != http.StatusOK {
				t.Errorf("edit: %d %s", rec.Code, rec.Body)
			}
		}, errRigOtherSet},
		"deleted": {func(t *testing.T, s *Server) {
			rec := httptest.NewRecorder()
			s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", "rig", "", nil))
			if rec.Code != http.StatusOK {
				t.Errorf("delete: %d %s", rec.Code, rec.Body)
			}
		}, errRigDeleted},
		"generation switched off": {func(_ *testing.T, s *Server) {
			s.cfgMu.Lock()
			s.cfg.GenerationEnabled = false
			s.cfgMu.Unlock()
			s.stopAllGen()
		}, errRigOff},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, end := busyLLM(t)
			type result struct {
				out string
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := rig(context.Background(), s, "mesh")
				done <- result{out, err}
			}()
			testutil.WaitFor(t, "the job to wait for the LLM", func() bool { return s.llmUse.waiting() == 1 })
			tc.change(t, s)
			end()
			got := <-done
			if !errors.Is(got.err, tc.want) {
				t.Errorf("error = %v, want %v", got.err, tc.want)
			}
			started := len(s.genMgr.RecentLogs("rig")) > 0
			if started != (tc.want == nil) || (tc.want == nil) != (got.out == "mesh") {
				t.Errorf("started = %v, result %q", started, got.out)
			}
			if tc.want == nil && len(f.unloadCalls()) != 1 {
				t.Errorf("unloads = %v", f.unloadCalls())
			}
			nothingLeft(t, s)
		})
	}
}

// A job that is cancelled while it waits for room gets the error of its
// context.
func TestPrepareRigCancelled(t *testing.T) {
	s, f, _ := busyLLM(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := rig(ctx, s, "mesh")
		done <- err
	}()
	testutil.WaitFor(t, "the job to wait for the LLM", func() bool { return s.llmUse.waiting() == 1 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v", err)
	}
	if u := f.unloadCalls(); len(u) != 0 {
		t.Errorf("unloads = %v", u)
	}
}

// A job that the instance cannot do unloads nothing.
func TestPrepareRigRefusesFirst(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*generation.Instance)
		gpu    int
		want   string
	}{
		"no reservation": {func(i *generation.Instance) { i.ReservedMiB = 0 }, 0, "has no VRAM reservation yet"},
		"disabled":       {func(i *generation.Instance) { i.Enabled = false }, 0, "the instance is disabled"},
		"other GPU":      {func(i *generation.Instance) {}, 1, "the instance moved to another GPU; send the job again"},
		"other set":      {func(i *generation.Instance) { i.ModelSetID = "ming-image" }, 0, "the instance now uses another model set; send the job again"},
	} {
		t.Run(name, func(t *testing.T) {
			s, f, end := busyLLM(t)
			end()
			if err := s.gen.EditInstance("rig", tc.change); err != nil {
				t.Fatal(err)
			}
			if _, _, err := s.prepareRig(context.Background(), "rig", tc.gpu); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if u := f.unloadCalls(); len(u) != 0 {
				t.Errorf("unloads = %v", u)
			}
		})
	}
	s := rigServer(t, rigEcho)
	s.genMgr.SetMeasuring("rig", true)
	if _, _, err := s.prepareRig(context.Background(), "rig", 0); err == nil || !strings.Contains(err.Error(), "is being measured") {
		t.Errorf("measuring: %v", err)
	}
	s.genMgr.SetMeasuring("rig", false)
	if _, _, err := s.prepareRig(context.Background(), "gone", 0); !errors.Is(err, errRigDeleted) {
		t.Errorf("unknown instance: %v", err)
	}
	// With eviction off, the reservation has to fit as it is.
	if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.ReservedMiB = 30000 }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.prepareRig(context.Background(), "rig", 0); err == nil || !strings.Contains(err.Error(), "not enough VRAM on GPU 0") {
		t.Errorf("too large: %v", err)
	}
}

// The same changes just before the start, after prepareRig. Measure also
// runs an instance that is disabled from the start.
func TestRunRigChecksAtTheStart(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Server) error
		want   string
	}{
		"disabled":    {func(s *Server) error { return s.disableRig("rig") }, errRigDisabled.Error()},
		"another GPU": {func(s *Server) error { return s.gen.EditInstance("rig", func(i *generation.Instance) { i.GPU = 1 }) }, errRigMoved.Error()},
		"another set": {func(s *Server) error {
			return s.gen.EditInstance("rig", func(i *generation.Instance) { i.ModelSetID = "ming-image" })
		}, errRigOtherSet.Error()},
		"another build": {func(s *Server) error {
			return s.gen.EditInstance("rig", func(i *generation.Instance) { i.ReservedMiB = 0 })
		}, "has no VRAM reservation yet"},
		"deleted":  {func(s *Server) error { return s.gen.DeleteInstance("rig") }, errRigDeleted.Error()},
		"off":      {func(s *Server) error { s.cfg.GenerationEnabled = false; return nil }, errRigOff.Error()},
		"shutdown": {func(s *Server) error { s.closing.Store(true); return nil }, "shutting down"},
	} {
		t.Run(name, func(t *testing.T) {
			s := rigServer(t, rigEcho)
			inst, set, err := s.prepareRig(context.Background(), "rig", 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := tc.change(s); err != nil {
				t.Fatal(err)
			}
			if _, err := s.runRig(context.Background(), inst, set, []byte("mesh"), 0); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v, want %q", err, tc.want)
			}
			if logs := s.genMgr.RecentLogs("rig"); len(logs) != 0 {
				t.Errorf("the program started: %q", logs)
			}
			nothingLeft(t, s)
		})
	}
}

// Two jobs wait for the same GPU, and the instance is disabled while the
// first one runs: both fail, and the second one starts nothing.
func TestDisableWithAWaitingJob(t *testing.T) {
	s := rigServer(t, `echo run >> "`+filepath.Join(t.TempDir(), "runs")+`"`+"\n"+rigHang)
	job := func() error {
		ticket, err := s.genQueue.Submit(0, "rig", generation.KindSkinTokens)
		if err != nil {
			return err
		}
		if err := ticket.Wait(context.Background()); err != nil {
			return err
		}
		defer ticket.Done()
		_, err = rig(context.Background(), s, "mesh")
		return err
	}
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- job() }()
	testutil.WaitFor(t, "the first run", func() bool { return s.genMgr.IsRunning("rig") })
	pid := s.genMgr.PID("rig")
	go func() { second <- job() }()
	testutil.WaitFor(t, "the second job to wait", func() bool { return s.genQueue.Load(0) == 2 })
	if rec := rigAction(s, "rig", "disable"); rec.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rec.Code, rec.Body)
	}
	if err := <-first; !errors.Is(err, errRigStopped) {
		t.Errorf("first job: %v", err)
	}
	if err := <-second; !errors.Is(err, errRigDisabled) {
		t.Errorf("second job: %v", err)
	}
	if now := s.genMgr.PID("rig"); now != 0 {
		t.Errorf("program %d runs, the first one was %d", now, pid)
	}
	nothingLeft(t, s)
}

// Jobs, and a user who switches the instance off and on all the time. Every
// job gives its own file back or says why not, and no program works for an
// instance that was disabled before its start.
func TestRigAndDisableRace(t *testing.T) {
	s := rigServer(t, rigEcho)
	stop, toggled := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(toggled)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			case <-time.After(time.Duration(i%7) * time.Millisecond):
			}
			if err := s.disableRig("rig"); err != nil {
				t.Error(err)
			}
			if s.genMgr.IsActive("rig") {
				t.Error("a program runs for a disabled instance")
			}
			if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.Enabled = true }); err != nil {
				t.Error(err)
			}
		}
	}()
	good := 0
	for i := range 60 {
		mesh := fmt.Sprintf("mesh %d", i)
		out, err := rig(context.Background(), s, mesh)
		switch {
		case err == nil && out == mesh:
			good++
		case errors.Is(err, errRigDisabled), errors.Is(err, errRigStopped):
		default:
			t.Errorf("job %d: %q, %v", i, out, err)
		}
		if s.genMgr.IsActive("rig") {
			t.Fatalf("job %d: its program still counts as running", i)
		}
	}
	close(stop)
	<-toggled
	t.Logf("%d of 60 jobs were done", good)
	nothingLeft(t, s)
}

// Each run has its own folder, so two runs one right after the other get
// their own files back.
func TestRunRigTwice(t *testing.T) {
	s := rigServer(t, rigEcho)
	for _, mesh := range []string{"golem", "knight", "golem again"} {
		out, err := rig(context.Background(), s, mesh)
		if err != nil || out != mesh {
			t.Errorf("%s: %q, %v", mesh, out, err)
		}
		nothingLeft(t, s)
	}
}

// Every way a run can end, and what the user reads then.
func TestRunRigErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		script, want string
	}{
		"on the CPU":         {"echo 'backend: cpu Ryzen' >&2\nexec sleep 30", "the engine found no GPU that it can use; the log on the Server page shows what it found"},
		"on the CPU, short":  {"echo 'backend: cpu Ryzen' >&2\ncp \"$3\" \"$4\"", "the engine found no GPU that it can use; the log on the Server page shows what it found"},
		"no patch":           {`cp "$3" "$4"`, "this skin-tokens.cpp build does not have toolchest's patch; build it again"},
		"ends at once":       {"exit 1", "the engine ended with status 1 and did not say why"},
		"refused mesh":       {rigOnGPU + "echo 'mesh has no triangles' >&2\nexit 1", "mesh has no triangles"},
		"wrong arguments":    {"echo 'Usage: skintokens-cli' >&2\nexit 2", "the engine ended with status 2: Usage: skintokens-cli"},
		"out of memory":      {rigOnGPU + "echo 'ggml_gallocr_reserve_n_impl: failed to allocate ROCm0 buffer of size 99' >&2\necho 'cannot allocate Qwen graph' >&2\nexit 1", "the GPU memory ran out; free memory on this GPU"},
		"out of memory, 134": {rigOnGPU + "echo 'CUDA error: out of memory' >&2\nexit 134", "the GPU memory ran out; free memory on this GPU"},
		"crash":              {rigOnGPU + "echo 'GGML_ASSERT(ok) failed' >&2\nexit 134", "the engine crashed (aborted); Engine notes on the Server page have its log"},
		"no file":            {rigOnGPU + "echo done", "the engine reported success but wrote no file"},
	} {
		t.Run(name, func(t *testing.T) {
			s := rigServer(t, tc.script)
			start := time.Now()
			if out, err := rig(context.Background(), s, "mesh"); err == nil || err.Error() != tc.want || out != "" {
				t.Errorf("%q, error = %v, want %q", out, err, tc.want)
			}
			if took := time.Since(start); took > 20*time.Second {
				t.Errorf("it took %v", took)
			}
			nothingLeft(t, s)
			// The next job can work, so the row does not say "failed".
			row := rigRow(t, s)
			if row.RigState != "ready" || row.Status.State != process.StateStopped || row.Status.Error != "" {
				t.Errorf("state = %q, %+v", row.RigState, row.Status)
			}
		})
	}
}

// An engine that writes more lines than the log keeps still counts as one that
// works on the GPU.
func TestRunRigWithALongLog(t *testing.T) {
	s := rigServer(t, rigOnGPU+"sleep 0.2\ni=0\nwhile [ $i -lt 3000 ]; do echo \"line $i\"; i=$((i+1)); done\ncp \"$3\" \"$4\"")
	if out, err := rig(context.Background(), s, "mesh"); err != nil || out != "mesh" {
		t.Errorf("%q, %v", out, err)
	}
	if log := s.genMgr.RecentLogs("rig"); slices.ContainsFunc(log, func(l string) bool { return strings.HasPrefix(l, "backend: ") }) {
		t.Errorf("the test needs a longer log: %d lines were kept", len(log))
	}
}

// A program that ends at once is not missed, however often.
func TestRunRigThatEndsAtOnce(t *testing.T) {
	s := rigServer(t, "exit 1")
	for range 40 {
		if _, err := rig(context.Background(), s, "mesh"); err == nil || !strings.Contains(err.Error(), "status 1") {
			t.Fatalf("error = %v", err)
		}
	}
	nothingLeft(t, s)
}

func TestRunRigStopped(t *testing.T) {
	t.Run("cancelled", func(t *testing.T) {
		s := rigServer(t, rigHang)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := rig(ctx, s, "mesh")
			done <- err
		}()
		testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
		cancelled := time.Now()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
		if took := time.Since(cancelled); took > 5*time.Second {
			t.Errorf("the program ended after %v", took)
		}
		nothingLeft(t, s)
	})
	t.Run("already cancelled", func(t *testing.T) {
		s := rigServer(t, rigEcho)
		inst, set := mustInstance(t, s, "rig"), mustSet(t, s, "skintokens-f16")
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := s.runRig(ctx, inst, set, []byte("mesh"), 0); !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v", err)
		}
		if logs := s.genMgr.RecentLogs("rig"); len(logs) != 0 {
			t.Errorf("the program started: %q", logs)
		}
	})
	for name, stop := range map[string]func(*Server){
		"switched off": func(s *Server) {
			s.cfgMu.Lock()
			s.cfg.GenerationEnabled = false
			s.cfgMu.Unlock()
			s.stopAllGen()
		},
		"shutdown": func(s *Server) { s.Shutdown() },
	} {
		t.Run(name, func(t *testing.T) {
			s := rigServer(t, rigHang)
			done := make(chan error, 1)
			go func() {
				_, err := rig(context.Background(), s, "mesh")
				done <- err
			}()
			testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
			stop(s)
			if s.genMgr.IsActive("rig") {
				t.Error("the program still runs")
			}
			if err := <-done; !errors.Is(err, errRigStopped) {
				t.Errorf("error = %v", err)
			}
			nothingLeft(t, s)
		})
	}
}

// The engine gets the instance's links, its own folder and the seed.
func TestRunRigCommand(t *testing.T) {
	s := rigServer(t, rigEcho+"\necho \"$@\"\nls \"$2\"")
	if _, err := rig(context.Background(), s, "mesh"); err != nil {
		t.Fatal(err)
	}
	log := strings.Join(s.genMgr.RecentLogs("rig"), "\n")
	dir := generation.InstanceDir(s.cfg.DataDir, "rig")
	for _, want := range []string{
		"rig " + dir + "/models " + dir + "/rig/", "/in.glb ", "/out.glb --device auto --beams 4 --seed 7",
		"mesh-encoder.gguf\nskin-vae.gguf\ntokenrig.gguf",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %q:\n%s", want, log)
		}
	}
}

// Files of a run that a stop of toolchest left behind go at the next start.
func TestClearRigRuns(t *testing.T) {
	s := rigServer(t, rigEcho)
	old := filepath.Join(s.rigRunsDir("rig"), "123")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "in.glb"), []byte("mesh"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.clearRigRuns()
	nothingLeft(t, s)
}

// The row, the tab and the buttons: an instance that can rig a model reads
// "ready" and counts as running, and there is nothing to start or stop.
func TestRigRow(t *testing.T) {
	s := rigServer(t, rigHang)
	table := func() string {
		t.Helper()
		rec := httptest.NewRecorder()
		s.handleGenInstances(rec, instanceReq("GET", "/", "", "", nil))
		return rec.Body.String()
	}
	check := func(name, state, tab string, want, lacks []string) {
		t.Helper()
		if row := rigRow(t, s); row.RigState != state {
			t.Errorf("%s: state = %q, want %q", name, row.RigState, state)
		}
		if got, _ := s.generationTab(); got.Summary != tab {
			t.Errorf("%s: tab = %q, want %q", name, got.Summary, tab)
		}
		body := table()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: the table lacks %q", name, w)
			}
		}
		for _, no := range append(lacks, ">Start</button>", ">Stop</button>", ">Restart</button>", "/start", "/stop\"", "/restart") {
			if strings.Contains(body, no) {
				t.Errorf("%s: the table has %q", name, no)
			}
		}
	}
	check("ready", "ready", "1 of 1 running",
		[]string{"The engine runs only while it rigs a model.", ">ready<", ">Edit</button>", ">Delete</button>", ">Disable</button>"}, []string{">Lock</button>"})

	done := make(chan error, 1)
	go func() {
		_, err := rig(context.Background(), s, "mesh")
		done <- err
	}()
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	check("rigging", "rigging", "1 of 1 running", []string{">rigging<", ">Disable</button>"}, []string{">Edit</button>", ">Delete</button>"})
	for _, action := range []string{"start", "stop", "restart"} {
		rec := rigAction(s, "rig", action)
		if rec.Code != http.StatusBadRequest || strings.TrimSpace(rec.Body.String()) != "a rigging instance runs only while it rigs a model; there is nothing to start or stop" {
			t.Errorf("%s: %d %s", action, rec.Code, rec.Body)
		}
	}
	works := "the instance is rigging a model; wait for the job or cancel it"
	rec := httptest.NewRecorder()
	s.handleGenInstanceEditForm(rec, instanceReq("GET", "/", "rig", "", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), works) {
		t.Errorf("edit form: %d %s", rec.Code, rec.Body)
	}
	if rec := saveInstance(s, "rig", url.Values{"model_set": {"skintokens-f16"}, "gpu": {"0"}}); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), works) {
		t.Errorf("edit: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", "rig", "", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), works) {
		t.Errorf("delete: %d %s", rec.Code, rec.Body)
	}
	if !s.genMgr.IsRunning("rig") {
		t.Error("one of the refused actions stopped the run")
	}
	if rec := rigAction(s, "rig", "disable"); rec.Code != http.StatusOK {
		t.Errorf("disable: %d %s", rec.Code, rec.Body)
	}
	<-done
	check("disabled", "ready", "0 of 0 running", []string{">disabled<", ">Enable</button>"}, nil)

	if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.Enabled, i.ReservedMiB = true, 0 }); err != nil {
		t.Fatal(err)
	}
	check("not measured", "not measured", "0 of 1 running", []string{">not measured<", "/api/gen/instances/rig/measure"}, []string{">ready<"})
	if got := strings.Count(table(), "/api/gen/instances/rig/measure"); got != 2 {
		t.Errorf("%d Measure buttons, want the first button and the one in the menu", got)
	}

	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	if body := table(); !strings.Contains(body, "the reservation also counts while the instance is idle") {
		t.Error("the tooltip of Lock does not say what it does for a rigging instance")
	}
}

// Only a crash leaves an engine note: not a good run, not a stop, and not a
// 3D model that the engine refuses.
func TestRigNotes(t *testing.T) {
	s := rigServer(t, rigEcho)
	openTestNotes(t, s)
	if _, err := rig(context.Background(), s, "mesh"); err != nil {
		t.Fatal(err)
	}
	useRigEngine(t, s, rigOnGPU+"echo 'mesh has no triangles' >&2\nexit 1")
	if _, err := rig(context.Background(), s, "mesh"); err == nil {
		t.Error("the refused mesh gave no error")
	}
	useRigEngine(t, s, rigHang)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := rig(ctx, s, "mesh"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v", err)
	}
	if sum := allNotes(s); sum.Totals.Loads+sum.Totals.Unloads+sum.Totals.Crashes+sum.Totals.FailedLoads != 0 {
		t.Errorf("notes without a crash = %+v", sum.Totals)
	}
	if open := s.genOpenInstances(); len(open) != 0 {
		t.Errorf("open = %+v", open)
	}

	useRigEngine(t, s, rigOnGPU+"echo 'GGML_ASSERT(ok) failed' >&2\nexit 134")
	if _, err := rig(context.Background(), s, "mesh"); err == nil {
		t.Error("the crash gave no error")
	}
	sum := allNotes(s)
	if sum.Totals.Crashes != 1 || sum.Totals.FailedLoads != 0 || len(sum.Failures) != 1 {
		t.Fatalf("notes = %+v", sum.Totals)
	}
	if f := sum.Failures[0]; f.Source != "skintokens-cli" || f.ModelID != "rig" || f.ExitStatus != 134 || f.Build != skinTokensBuildID {
		t.Errorf("crash = %+v", f)
	}
}

// A running instance of this kind is a busy one: the job goes to the GPU with
// the fewest jobs.
func TestRigChoosesTheIdleGPU(t *testing.T) {
	s := rigServer(t, rigHang)
	addInstance(t, s, generation.Instance{ID: "rig-2", ModelSetID: "skintokens-f16", GPU: 1, Enabled: true, ReservedMiB: 5632})
	insts := []generation.Instance{mustInstance(t, s, "rig"), mustInstance(t, s, "rig-2")}
	if got := s.readiestInstance(insts); got.ID != "rig" {
		t.Errorf("both idle: %s, want the lowest ID", got.ID)
	}
	ticket, err := s.genQueue.Submit(0, "rig", generation.KindSkinTokens)
	if err != nil {
		t.Fatal(err)
	}
	defer ticket.Done()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		rig(ctx, s, "mesh")
	}()
	testutil.WaitFor(t, "the run", func() bool { return s.genMgr.IsRunning("rig") })
	if got := s.readiestInstance(insts); got.ID != "rig-2" {
		t.Errorf("rig is busy: %s, want the idle one", got.ID)
	}
	cancel()
	<-done
}

// With eviction on, an idle instance gives its memory to an LLM, unless it is
// locked. With eviction off, its reservation always counts.
func TestIdleRigAndLLMs(t *testing.T) {
	s := rigServer(t, rigEcho)
	reserved := func() int {
		if v := s.genFitVRAMByGPU("")[0]; v != nil {
			return v.Reserved
		}
		return 0
	}
	if got := reserved(); got != 5632 {
		t.Errorf("eviction off: %d MiB count", got)
	}
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	if got := reserved(); got != 0 {
		t.Errorf("eviction on: %d MiB count", got)
	}
	if rec := rigAction(s, "rig", "keep-running"); rec.Code != http.StatusOK {
		t.Fatalf("lock: %d %s", rec.Code, rec.Body)
	}
	if got := reserved(); got != 5632 {
		t.Errorf("locked: %d MiB count", got)
	}
}

// fakeBone is a joint of a made-up skeleton. Its parent comes before it; the
// root has the parent -1.
type fakeBone struct {
	parent int
	at     [3]float64
}

// rigged is the engine's answer for the file that it got: the same mesh, with
// one joint that every vertex follows.
func rigged(t *testing.T, in []byte) []byte {
	t.Helper()
	out, err := riggedWith(in, []fakeBone{{parent: -1}})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// riggedWith is rigged with a skeleton. Each vertex follows one joint, and the
// next vertex the next joint.
func riggedWith(in []byte, bones []fakeBone) ([]byte, error) {
	doc, bin, err := unpackGLB(in)
	if err != nil {
		return nil, err
	}
	vertices := int(doc["accessors"].([]any)[0].(map[string]any)["count"].(float64))
	add := func(data []byte, kind string, component, count int) int {
		views := append(doc["bufferViews"].([]any), map[string]any{"buffer": 0, "byteOffset": len(bin), "byteLength": len(data)})
		accessors := append(doc["accessors"].([]any), map[string]any{"bufferView": len(views) - 1, "componentType": component, "count": count, "type": kind})
		doc["bufferViews"], doc["accessors"] = views, accessors
		bin = append(bin, data...)
		return len(accessors) - 1
	}
	var matrices, joints, weights []byte
	nodes := []any{map[string]any{"mesh": 0, "skin": 0}}
	list := make([]int, len(bones))
	for i, b := range bones {
		offset := b.at
		if b.parent >= 0 {
			for k, x := range bones[b.parent].at {
				offset[k] -= x
			}
			parent := nodes[b.parent+1].(map[string]any)
			children, _ := parent["children"].([]int)
			parent["children"] = append(children, i+1)
		}
		nodes = append(nodes, map[string]any{"name": fmt.Sprintf("bone_%d", i), "translation": offset})
		list[i] = i + 1
		matrix := [16]float32{0: 1, 5: 1, 10: 1, 12: -float32(b.at[0]), 13: -float32(b.at[1]), 14: -float32(b.at[2]), 15: 1}
		matrices, _ = binary.Append(matrices, binary.LittleEndian, matrix)
	}
	for v := range vertices {
		joints, _ = binary.Append(joints, binary.LittleEndian, [4]uint16{uint16(v % len(bones))})
		weights, _ = binary.Append(weights, binary.LittleEndian, [4]float32{1})
	}
	inverse := add(matrices, "MAT4", 5126, len(bones))
	attributes := doc["meshes"].([]any)[0].(map[string]any)["primitives"].([]any)[0].(map[string]any)["attributes"].(map[string]any)
	attributes["JOINTS_0"], attributes["WEIGHTS_0"] = add(joints, "VEC4", 5123, vertices), add(weights, "VEC4", 5126, vertices)
	doc["nodes"] = nodes
	doc["skins"] = []any{map[string]any{"joints": list, "inverseBindMatrices": inverse}}
	doc["scenes"] = []any{map[string]any{"nodes": []int{0, 1}}}
	return packGLB(doc, bin)
}

// unpackGLB reads the two parts of a GLB file.
func unpackGLB(b []byte) (doc map[string]any, bin []byte, err error) {
	if len(b) < 20 || len(b) < 28+int(binary.LittleEndian.Uint32(b[12:])) {
		return nil, nil, errors.New("not a GLB file with two parts")
	}
	size := int(binary.LittleEndian.Uint32(b[12:]))
	err = json.Unmarshal(b[20:20+size], &doc)
	return doc, slices.Clone(b[28+size:]), err
}

// packGLB writes a GLB file. The length of bin is a multiple of 4.
func packGLB(doc map[string]any, bin []byte) ([]byte, error) {
	doc["buffers"] = []any{map[string]any{"byteLength": len(bin)}}
	text, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	for len(text)%4 != 0 {
		text = append(text, ' ')
	}
	out := []byte("glTF")
	for _, n := range []int{2, 28 + len(text) + len(bin), len(text)} {
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	}
	out = append(append(out, "JSON"...), text...)
	out = binary.LittleEndian.AppendUint32(out, uint32(len(bin)))
	return append(append(out, "BIN\x00"...), bin...), nil
}

// measureRigTest presses Measure on the instance "rig" and returns the
// instance and what its row says afterwards. The card shows peak MiB more
// while the program works. during runs while it works.
func measureRigTest(t *testing.T, s *Server, peak int, during func()) (generation.Instance, measureOutcome) {
	t.Helper()
	s.testGPUReadings = func() []monitor.GPUInfo {
		used := 1300
		if s.genMgr.IsActive("rig") {
			used += peak
		}
		return []monitor.GPUInfo{{Index: 0, VRAMTotalMiB: 32624, VRAMUsedMiB: used}}
	}
	rec := httptest.NewRecorder()
	s.handleGenMeasure(rec, instanceReq("POST", "/", "rig", "", url.Values{"start": {"1"}}))
	if rec.Code != http.StatusOK {
		t.Fatalf("measure: %d %s", rec.Code, rec.Body)
	}
	if during != nil {
		testutil.WaitFor(t, "the test run", func() bool { return s.genMgr.IsRunning("rig") })
		during()
	}
	testutil.WaitFor(t, "the end of Measure", func() bool { return !s.genMgr.IsMeasuring("rig") })
	return mustInstance(t, s, "rig"), s.genMeasure.get("rig")
}

// rigAnswer is an engine that gives the right file for Measure's test model.
func rigAnswer(t *testing.T) (script string) {
	t.Helper()
	mesh, err := glb.ParseMesh(generation.SkinTokensMeasureMesh)
	if err != nil {
		t.Fatal(err)
	}
	answer := filepath.Join(t.TempDir(), "answer.glb")
	if err := os.WriteFile(answer, rigged(t, mesh.EngineFile()), 0o644); err != nil {
		t.Fatal(err)
	}
	return rigOnGPU + "sleep 1\ncp '" + answer + "' \"$4\""
}

// Measure rigs the test model, sets the reservation that its peak suggests,
// also in place of another one, and starts nothing afterwards.
func TestMeasureRig(t *testing.T) {
	for name, reserved := range map[string]int{"first": 0, "again": 12000} {
		t.Run(name, func(t *testing.T) {
			s := rigServer(t, "")
			useRigEngine(t, s, rigAnswer(t))
			if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.ReservedMiB = reserved }); err != nil {
				t.Fatal(err)
			}
			inst, outcome := measureRigTest(t, s, 4403, nil)
			if outcome.Err != "" {
				t.Fatalf("measure: %s", outcome.Err)
			}
			if inst.ReservedMiB != 5632 || inst.MeasuredPeakMiB != 4403 || !inst.MeasureEstimated || inst.MeasuredSuggestedMiB != 0 || inst.MeasuredAt.IsZero() {
				t.Errorf("instance = %+v", inst)
			}
			if want := "Peak 4.3 GiB (estimated from the whole GPU's use). Reservation set to 5.5 GiB, because the engine needs more for a moment at its start, and other models can need more."; outcome.Note != want {
				t.Errorf("note = %q, want %q", outcome.Note, want)
			}
			row := rigRow(t, s)
			if row.RigState != "ready" || row.SuggestedMiB != 5632 || row.MeasuredStale {
				t.Errorf("row: state %q, suggested %d, stale %v", row.RigState, row.SuggestedMiB, row.MeasuredStale)
			}
			nothingLeft(t, s)
		})
	}
}

func TestMeasureRigFails(t *testing.T) {
	for name, tc := range map[string]struct {
		script string
		peak   int
		during func(*testing.T, *Server)
		want   string
		runs   int
	}{
		"no file":    {script: rigOnGPU + "sleep 0.5", peak: 4403, want: "the test model could not be rigged: the engine reported success but wrote no file", runs: 1},
		"wrong file": {script: rigOnGPU + "sleep 0.5\n" + `cp "$3" "$4"`, peak: 4403, want: "the engine's file for the test model is wrong: ", runs: 1},
		"CPU":        {script: "echo 'backend: cpu Ryzen'\nexec sleep 30", peak: 0, want: "the test model could not be rigged: the engine found no GPU that it can use", runs: 1},
		"no reading": {peak: 40, want: "could not read the GPU memory during the test; set a reservation of 5.5 GiB by hand", runs: 2},
		"too long":   {script: rigHang, peak: 4403, want: "the test was not ready after 10 minutes", runs: 1},
		"disabled": {script: rigHang, peak: 4403, during: func(t *testing.T, s *Server) {
			if rec := rigAction(s, "rig", "disable"); rec.Code != http.StatusOK {
				t.Errorf("disable: %d %s", rec.Code, rec.Body)
			}
		}, want: "the instance was stopped during the test", runs: 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := rigServer(t, "")
			count := filepath.Join(t.TempDir(), "runs")
			counted := "echo run >> '" + count + "'\n"
			useRigEngine(t, s, counted+cmp.Or(tc.script, rigAnswer(t)))
			if name == "too long" {
				s.testMeasureTimeout = 2 * time.Second
			}
			if err := s.gen.EditInstance("rig", func(i *generation.Instance) { i.ReservedMiB = 0 }); err != nil {
				t.Fatal(err)
			}
			var during func()
			if tc.during != nil {
				during = func() {
					// The instance counts as running before the script's first
					// line has run.
					testutil.WaitFor(t, "the engine's first line", func() bool {
						b, _ := os.ReadFile(count)
						return len(b) > 0
					})
					tc.during(t, s)
				}
			}
			inst, outcome := measureRigTest(t, s, tc.peak, during)
			if !strings.Contains(outcome.Err, tc.want) {
				t.Errorf("error = %q, want %q", outcome.Err, tc.want)
			}
			if inst.ReservedMiB != 0 || inst.MeasuredPeakMiB != 0 || inst.Enabled != (tc.during == nil) {
				t.Errorf("instance = %+v", inst)
			}
			if b, _ := os.ReadFile(count); bytes.Count(b, []byte("run")) != tc.runs {
				t.Errorf("runs = %q, want %d", b, tc.runs)
			}
			nothingLeft(t, s)
		})
	}
}

// Measure is refused when the card has no room for the test, before anything
// starts, and while a job has the GPU. Edit, Delete and a job are refused
// while it runs.
func TestMeasureRigRefused(t *testing.T) {
	s := rigServer(t, rigHang)
	s.testHardware.GPUs[0].OtherUsedMiB = 27000
	_, outcome := measureRigTest(t, s, 0, nil)
	if !strings.Contains(outcome.Err, "not enough VRAM on GPU 0") || !strings.Contains(outcome.Err, "rig needs 5.5 GiB") {
		t.Errorf("full card: %q", outcome.Err)
	}
	if logs := s.genMgr.RecentLogs("rig"); len(logs) != 0 {
		t.Errorf("the program started: %q", logs)
	}

	s.testHardware.GPUs[0].OtherUsedMiB = 1300
	ticket, err := s.genQueue.Submit(0, "rig", generation.KindSkinTokens)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	s.handleGenMeasure(rec, instanceReq("POST", "/", "rig", "", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "measuring needs GPU 0 to itself") {
		t.Errorf("with a job: %d %s", rec.Code, rec.Body)
	}
	ticket.Done()

	measureRigTest(t, s, 4403, func() {
		if _, err := rig(context.Background(), s, "mesh"); err == nil || !strings.Contains(err.Error(), "is being measured") {
			t.Errorf("a job during Measure: %v", err)
		}
		rec := httptest.NewRecorder()
		s.handleGenDeleteInstance(rec, instanceReq("DELETE", "/", "rig", "", nil))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "the instance is being measured") {
			t.Errorf("delete during Measure: %d %s", rec.Code, rec.Body)
		}
		rigAction(s, "rig", "disable")
	})
}

// The peak that Measure reads is the card's, so another backend on it is
// stopped first when eviction is on.
func TestMeasureRigMakesRoom(t *testing.T) {
	s := rigServer(t, "")
	useRigEngine(t, s, rigAnswer(t))
	runFakeInstance(t, s, "other", "ming-image", 0, newFakeBackend(t, 0))
	rec := httptest.NewRecorder()
	s.handleGenMeasure(rec, instanceReq("POST", "/", "rig", "", nil))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "stop other first") {
		t.Errorf("eviction off: %d %s", rec.Code, rec.Body)
	}
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	inst, outcome := measureRigTest(t, s, 4000, nil)
	if outcome.Err != "" || inst.ReservedMiB != 5632 {
		t.Errorf("eviction on: %q, %d MiB", outcome.Err, inst.ReservedMiB)
	}
	if s.genMgr.IsActive("other") {
		t.Error("the other backend still runs")
	}
}
