package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/endpoints"
	"github.com/tmac1973/llama-toolchest/internal/radconvert"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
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
