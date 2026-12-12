package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/monitor"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// contentionServer is a one-GPU machine with toolchest memory mode, a
// Radiance instance "main" running on GPU 0 (idle stop idleMin minutes,
// 0 for none), and an 11 GiB LLM "big" that needs room on GPU 0.
func contentionServer(t *testing.T, idleMin int) (*Server, *testClock, *models.Model) {
	t.Helper()
	s, _, _ := radianceServer(t)
	gpus := []monitor.GPUInfo{{Index: 0, Arch: "gfx1201", UniqueID: "00000000000000aa", VRAMTotalMiB: 32624, VRAMUsedMiB: 31000}}
	s.testGPUReadings = func() []monitor.GPUInfo { return gpus }
	s.testHardware = &models.Hardware{GPUs: []models.GPUSpec{{Index: 0, VRAMTotalMiB: 32624}}}
	s.memoryMode.Store(int32(memoryToolchest))
	clock := newTestClock()
	s.wholeUse.now = clock.now
	body := radianceMainJSON
	if idleMin > 0 {
		body = strings.Replace(body, `"gpus":[0],`, `"gpus":[0],"idle_stop_min":`+strconv.Itoa(idleMin)+`,`, 1)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", body); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusAccepted {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	s.idleStopOnce() // starts the run's idle clock
	t.Cleanup(func() { s.radianceMgr.Stop("main") })
	big := &models.Model{ID: "big", ModelID: "org/big", Filename: "big.gguf", SizeBytes: 11 << 30}
	if err := s.registry.Add(big); err != nil {
		t.Fatal(err)
	}
	return s, clock, big
}

func loadBig(t *testing.T, s *Server, big *models.Model) error {
	t.Helper()
	release, err := s.makeRoomForLLM(context.Background(), big)
	release()
	return err
}

// An LLM load stops an idle Radiance instance with idle stop that holds
// the GPU it needs, once the instance has been idle 2 minutes.
func TestLLMLoadStopsIdleRadiance(t *testing.T) {
	s, clock, big := contentionServer(t, 30)

	clock.add(time.Minute)
	var fitErr *genLLMFitError
	if err := loadBig(t, s, big); !errors.As(err, &fitErr) {
		t.Fatalf("1 minute idle: err = %v, want the reservation refusal", err)
	}
	if s.radianceStatus("main").State != process.StateRunning {
		t.Fatal("stopped after 1 idle minute")
	}

	clock.add(2 * time.Minute)
	if err := loadBig(t, s, big); err != nil {
		t.Fatalf("3 minutes idle: %v", err)
	}
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Errorf("the instance is %s, want stopped", st)
	}
	// Stopped for room, not by the user: the next request wakes it.
	if !s.wakeable(s.radianceWhole(mustRadiance(t, s, "main"))) {
		t.Error("not wakeable after a stop for room")
	}
}

// Contention never stops an instance without idle stop, a locked one,
// one with a request in flight, or one in eviction modes other than
// toolchest.
func TestLLMLoadKeepsProtectedRadiance(t *testing.T) {
	cases := map[string]func(t *testing.T) (*Server, *testClock, *models.Model){
		"no idle stop": func(t *testing.T) (*Server, *testClock, *models.Model) {
			return contentionServer(t, 0)
		},
		"locked": func(t *testing.T) (*Server, *testClock, *models.Model) {
			s, c, m := contentionServer(t, 30)
			if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/lock", ""); rec.Code != http.StatusOK {
				t.Fatalf("lock: %d %s", rec.Code, rec.Body)
			}
			return s, c, m
		},
		"busy": func(t *testing.T) (*Server, *testClock, *models.Model) {
			s, c, m := contentionServer(t, 30)
			end := s.wholeUse.begin(radianceKey("main"))
			t.Cleanup(end)
			return s, c, m
		},
		"eviction off": func(t *testing.T) (*Server, *testClock, *models.Model) {
			s, c, m := contentionServer(t, 30)
			s.memoryMode.Store(int32(memoryCount))
			return s, c, m
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			s, clock, big := setup(t)
			clock.add(time.Hour)
			if err := loadBig(t, s, big); err == nil {
				t.Error("the load fits")
			}
			if s.radianceStatus("main").State != process.StateRunning {
				t.Error("the instance was stopped")
			}
		})
	}
}

// With taking turns on, a job for a stopped backend stops an idle
// Radiance instance on its GPU, after the other backends and LLMs.
func TestGenJobStopsIdleRadiance(t *testing.T) {
	s, clock, _ := contentionServer(t, 30)
	s.cfg.GenerationEnabled = true
	s.cfg.GenEvict, s.cfg.Eviction = true, config.EvictionToolchest
	s.gen = generation.Load(s.cfg.DataDir)
	if err := s.gen.AddModelSet(generation.ModelSet{ID: "ming-image", Name: "Ming-Image", Kind: generation.KindSD, Complete: true,
		Components: []generation.Component{{Slot: "diffusion_model", Path: "/m/dit.gguf"}}}); err != nil {
		t.Fatal(err)
	}
	addInstance(t, s, generation.Instance{ID: "ming", Port: 8089, Enabled: true, ReservedMiB: 8000})
	inst, _ := s.gen.Instance("ming")
	if err := s.genFitCheck(inst, inst.ReservedMiB); err == nil {
		t.Fatal("the backend fits beside the Radiance instance")
	}

	clock.add(time.Minute)
	if err := s.makeRoomForGen(context.Background(), inst); err == nil {
		t.Fatal("room made after 1 idle minute")
	}
	clock.add(2 * time.Minute)
	if err := s.makeRoomForGen(context.Background(), inst); err != nil {
		t.Fatalf("3 idle minutes: %v", err)
	}
	if st := s.radianceStatus("main").State; st != process.StateStopped {
		t.Errorf("the instance is %s, want stopped", st)
	}
}

// The check before a load (neverFits) refuses a model that a Radiance
// instance is in the way of only while contention may not stop it, so a
// real load reaches makeRoomForLLM.
func TestNeverFitsLeavesStoppableRadiance(t *testing.T) {
	s, clock, big := contentionServer(t, 30)
	if _, err := s.registry.GetConfig(big.ID); err != nil {
		t.Fatal(err)
	}

	clock.add(time.Minute)
	var fitErr *genLLMFitError
	if _, err := s.neverFits(big); !errors.As(err, &fitErr) {
		t.Fatalf("1 minute idle: err = %v, want the reservation refusal", err)
	}
	clock.add(2 * time.Minute)
	if _, err := s.neverFits(big); err != nil {
		t.Fatalf("3 minutes idle: %v", err)
	}
}
