package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

func TestMultiModelBackendRoutingAndRadianceRestoreReadiness(t *testing.T) {
	s, eng, _ := radianceServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)

	// Add a stopped Radiance instance that was suspended by a failed conversion job.
	inst, err := s.radiance.Add(radiance.Instance{
		ID: "main-tp4", GPUs: []int{0, 1}, Image: "radiance:1",
		Models: []radiance.ModelEntry{{Name: "glm5", File: "glm5.rad", TP: 2}},
	})
	if err != nil {
		t.Fatalf("Add radiance instance: %v", err)
	}
	eng.Images["radiance:1"] = true
	_ = s.radConvert.AddJob(radconvert.Job{
		ID:                   "conv-failed",
		Status:               radconvert.JobStatusFailed,
		SuspendedRadianceIDs: []string{inst.ID},
	})

	// Add an external endpoint answering structured JSON.
	epSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ext-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"choices":[{"message":{"content":"{\"prompts\":[\"Hello world\"]}"}}]}`))
	}))
	defer epSrv.Close()
	if _, err := s.endpoints.Put(endpoints.Endpoint{
		ID: "ext", BaseURL: epSrv.URL, APIKey: "ext-secret", Models: []string{"ext-chat"},
	}, false); err != nil {
		t.Fatalf("Put endpoint: %v", err)
	}

	// ListAssistantModels includes default helper, Radiance model, and external endpoint.
	opts := s.ListAssistantModels()
	hasRad, hasExt := false, false
	for _, o := range opts {
		if o.Ref == "radiance:main-tp4:glm5" {
			hasRad = true
		}
		if o.Ref == "endpoint:ext:ext-chat" {
			hasExt = true
		}
	}
	if !hasRad || !hasExt {
		t.Errorf("ListAssistantModels missing expected refs: %+v", opts)
	}

	// Calling external endpoint succeeds with its Bearer key.
	lines, err := radconvert.GenerateCorpus(context.Background(), s.convertLLMClient(), "endpoint:ext:ext-chat", "test", 1)
	if err != nil || len(lines) != 1 {
		t.Fatalf("GenerateCorpus via external endpoint = %v, %v", lines, err)
	}

	// Calling suspended Radiance model triggers restore and returns ErrModelRestoring instead of deadlocking.
	res := s.AssistantReadiness(context.Background(), "radiance:main-tp4:glm5")
	if res.Status != AssistantStatusRestoring || res.InstanceID != "main-tp4" {
		t.Errorf("AssistantReadiness = %+v, want restoring main-tp4", res)
	}
	_, err = (&multiModelBackend{s: s}).Prepare(context.Background(), "radiance:main-tp4:glm5")
	var restoring *ErrModelRestoring
	if !errors.As(err, &restoring) || restoring.InstanceID != "main-tp4" {
		t.Errorf("Prepare err = %v, want ErrModelRestoring{main-tp4}", err)
	}

	waitRadianceContainer(t, s, inst.ID)
}

// The page selects the first model, so a model on another machine is not
// first when there is a local one.
func TestListAssistantModelsLocalFirst(t *testing.T) {
	s := setupConvertTestServer(t)
	startTwoRadiance(t, s)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/second/stop", ""); rec.Code != http.StatusOK {
		t.Fatalf("stop: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "second", process.StateStopped)
	if _, err := s.endpoints.Put(endpoints.Endpoint{ID: "ext", BaseURL: "http://ext.test", Models: []string{"chat"}}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.registry.Add(&models.Model{ID: "qwen", ModelID: "org/qwen", Filename: "qwen.gguf", FilePath: "/nowhere/qwen.gguf"}); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, o := range s.ListAssistantModels() {
		got = append(got, o.Ref)
	}
	want := []string{"radiance:main:inkling", "radiance:main:minicpm", "default", "radiance:second:i2", "radiance:second:m2", "llama:qwen", "endpoint:ext:chat"}
	if !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

// The page asks again every two seconds while the status is "restoring",
// so an instance that cannot start must say something else.
func TestAssistantReadinessTellsWhyAnInstanceDoesNotStart(t *testing.T) {
	const ref = "radiance:main:inkling"
	noPlacement := func(_ *Server, eng *radiancetest.FakeEngine) { eng.SelfInfo.NetworkMode = "host" }
	for name, tc := range map[string]struct {
		paused bool // by a conversion job
		setup  func(*Server, *radiancetest.FakeEngine)
		want   string
	}{
		"no placement":             {setup: noPlacement, want: "bridge network"},
		"no placement, was paused": {paused: true, setup: noPlacement, want: "bridge network"},
		"GPU in use": {setup: func(s *Server, _ *radiancetest.FakeEngine) {
			s.radiance.Add(radiance.Instance{ID: "other", GPUs: []int{0}, Image: "radiance:1", Locked: true,
				Models: []radiance.ModelEntry{{Name: "x", File: "x.rad", TP: 1}}})
		}, want: "GPU 0 holds"},
	} {
		t.Run(name, func(t *testing.T) {
			s, eng, _ := radianceServer(t)
			s.initRadConvert(s.cfg.DataDir)
			t.Cleanup(s.radConvertRunner.Stop)
			if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
				t.Fatalf("add: %d %s", rec.Code, rec.Body)
			}
			if tc.paused {
				addConvertJob(t, s, "failed", radconvert.JobStatusFailed, func(j *radconvert.Job) { j.SuspendedRadianceIDs = []string{"main"} })
			}
			tc.setup(s, eng)
			got := s.AssistantReadiness(context.Background(), ref)
			if got.Status != AssistantStatusFailed || got.InstanceID != "main" || !strings.Contains(got.Reason, tc.want) {
				t.Errorf("readiness = %+v, want failed with %q", got, tc.want)
			}
			if tc.paused {
				if job, _ := s.radConvert.Job("failed"); !slices.Equal(job.SuspendedRadianceIDs, []string{"main"}) {
					t.Errorf("the job no longer lists the paused instance: %v", job.SuspendedRadianceIDs)
				}
			}
			// The first request of the page tells the reason too.
			convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/assistant/corpus", `{"model":"`+ref+`","count":1}`), 502, tc.want)
		})
	}
}

// An instance that failed is not started again at each question.
func TestAssistantReadinessOfAFailedInstance(t *testing.T) {
	s, eng, _ := radianceServer(t)
	s.initRadConvert(s.cfg.DataDir)
	t.Cleanup(s.radConvertRunner.Stop)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances", radianceMainJSON); rec.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", rec.Code, rec.Body)
	}
	failCalls(eng, "create ")
	const ref = "radiance:main:inkling"
	if got := s.AssistantReadiness(context.Background(), ref); got.Status != AssistantStatusRestoring {
		t.Fatalf("first answer = %+v", got)
	}
	waitRadianceState(t, s, "main", process.StateFailed)
	tries := eng.Called("create ")
	for range 2 {
		got := s.AssistantReadiness(context.Background(), ref)
		if got.Status != AssistantStatusFailed || !strings.Contains(got.Reason, "engine refused") {
			t.Errorf("readiness = %+v", got)
		}
	}
	if n := eng.Called("create "); n != tries {
		t.Errorf("started again: %d creates, then %d", tries, n)
	}
}

func TestAssistantBusyWhileAJobHoldsTheGPU(t *testing.T) {
	s := setupConvertTestServer(t)
	if _, err := s.radConvertCoord.AcquireGPUs(context.Background(), "conv-1", []int{0}, nil); err != nil {
		t.Fatal(err)
	}
	convertAnswer(t, radianceAPI(s, "GET", convertAPI+"/assistant/readiness?model=default", ""), 200, `"busy"`)
	convertAnswer(t, radianceAPI(s, "POST", convertAPI+"/assistant/corpus", `{"model":"default","count":1}`), 409, "conv-1")
}
