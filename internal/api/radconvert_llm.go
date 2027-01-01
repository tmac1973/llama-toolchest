package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/llmcall"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// AssistantReadinessStatus constants.
const (
	AssistantStatusReady         = "ready"
	AssistantStatusRestoring     = "restoring"
	AssistantStatusBusy          = "busy"
	AssistantStatusMissingHelper = "missing_helper"
	// AssistantStatusFailed is a Radiance instance that did not start.
	AssistantStatusFailed = "failed"
)

// ErrModelRestoring is returned by multiModelBackend.Prepare when a Radiance
// assistant model's instance is currently restoring from a GPU swap window.
type ErrModelRestoring struct {
	InstanceID string
}

func (e *ErrModelRestoring) Error() string {
	return fmt.Sprintf("Radiance instance %s is restoring; retry once ready", e.InstanceID)
}

// AssistantModelOption describes one selectable chat model for the converter's
// LLM assistant. Model references use one canonical colon-delimited grammar:
//   - "default" (built-in 4B helper model)
//   - "radiance:<instID>:<modelName>"
//   - "llama:<modelID>"
//   - "endpoint:<epID>:<modelName>"
type AssistantModelOption struct {
	Ref       string `json:"ref"`
	Label     string `json:"label"`
	Engine    string `json:"engine"`    // Helper | Radiance | llama.cpp | Endpoint
	Readiness string `json:"readiness"` // resident | restoring | loads on use | not installed
}

// AssistantReadinessResult is returned by AssistantReadiness and
// GET /api/radiance/convert/assistant/readiness.
type AssistantReadinessResult struct {
	Status     string `json:"status"` // one of the AssistantStatus… constants
	InstanceID string `json:"instance,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

// ListAssistantModels enumerates all chat models toolchest can call for
// conversion assistance: the running Radiance models, the built-in helper
// model, the other Radiance models, the llama-server chat models, and the
// external endpoints. A model whose server says that it does not chat (an
// embedding model) is left out. The endpoints are last, because the page
// selects the first model: text leaves this machine only when the user
// selects one.
func (s *Server) ListAssistantModels() []AssistantModelOption {
	var resident, other []AssistantModelOption

	// Radiance instances: running/resident models come first so Radiance-only
	// hosts default directly to a hot Radiance model without cold-loading llama.cpp.
	if s.radianceEnabled() && s.radiance != nil {
		for _, inst := range s.radiance.Instances() {
			st := s.radianceStatus(inst.ID).State
			readiness := "loads on use"
			isResident := false
			switch st {
			case process.StateRunning:
				readiness = "resident"
				isResident = true
			case process.StateStarting:
				readiness = "restoring"
			}
			for _, m := range inst.Models {
				if !s.upstreamChats(radianceKey(inst.ID), m.Name) {
					continue
				}
				opt := AssistantModelOption{
					Ref:       "radiance:" + inst.ID + ":" + m.Name,
					Label:     fmt.Sprintf("%s (%s)", m.Name, inst.ID),
					Engine:    "Radiance",
					Readiness: readiness,
				}
				if isResident {
					resident = append(resident, opt)
				} else {
					other = append(other, opt)
				}
			}
		}
	}

	// Default built-in llama.cpp helper model.
	var helperOpt AssistantModelOption
	if h := s.helperModel(); h != nil {
		helperOpt = AssistantModelOption{
			Ref:       "default",
			Label:     fmt.Sprintf("Default helper (%s)", h.PublicName()),
			Engine:    "Helper",
			Readiness: "loads on use",
		}
	} else {
		helperOpt = AssistantModelOption{
			Ref:       "default",
			Label:     fmt.Sprintf("Default helper (%s — not installed)", defaultHelperLabel),
			Engine:    "Helper",
			Readiness: "not installed",
		}
	}

	out := make([]AssistantModelOption, 0, len(resident)+len(other)+1)
	out = append(out, resident...)
	out = append(out, helperOpt)
	out = append(out, other...)

	// Registered llama.cpp chat models (excluding helper, embedding, rerank).
	if s.registry != nil {
		for _, m := range s.registry.List() {
			if m.HelperRole || m.Kind() != models.KindChat {
				continue
			}
			out = append(out, AssistantModelOption{
				Ref:       "llama:" + m.ID,
				Label:     m.PublicName(),
				Engine:    "llama.cpp",
				Readiness: "loads on use",
			})
		}
	}

	// External endpoints use no GPU here, and are always ready.
	if s.endpoints != nil {
		for _, ep := range s.endpoints.List() {
			if ep.Disabled {
				continue
			}
			for _, m := range ep.Models {
				if !s.upstreamChats(ep.ID, m) {
					continue
				}
				out = append(out, AssistantModelOption{
					Ref:       "endpoint:" + ep.ID + ":" + m,
					Label:     fmt.Sprintf("%s (%s)", m, ep.ID),
					Engine:    "Endpoint",
					Readiness: "resident",
				})
			}
		}
	}

	return out
}

// AssistantReadiness checks whether modelRef can answer right now; if modelRef
// names a Radiance instance suspended by a converter job, it triggers
// RestoreInstance and returns status "restoring" until Radiance answers. An
// instance that cannot start gives status "failed" with the reason.
func (s *Server) AssistantReadiness(ctx context.Context, modelRef string) AssistantReadinessResult {
	ref := strings.TrimSpace(modelRef)
	if ref == "" || ref == "default" {
		if jobID, _ := s.radConvertActiveGPUs(); jobID != "" {
			return AssistantReadinessResult{
				Status: AssistantStatusBusy,
				Reason: "A GPU conversion/calibration stage is currently running (" + jobID + ").",
			}
		}
		if s.helperModel() == nil {
			return AssistantReadinessResult{
				Status: AssistantStatusMissingHelper,
				Reason: "No helper model is installed. Install it in Settings or choose a running Radiance or external model.",
			}
		}
		return AssistantReadinessResult{Status: AssistantStatusReady}
	}

	kind, rest, ok := strings.Cut(ref, ":")
	if !ok {
		return AssistantReadinessResult{Status: AssistantStatusBusy, Reason: "invalid assistant model reference"}
	}
	switch kind {
	case "radiance":
		instID, _, hasModel := strings.Cut(rest, ":")
		if !hasModel || instID == "" {
			return AssistantReadinessResult{Status: AssistantStatusBusy, Reason: "invalid Radiance model reference"}
		}
		if s.radiance == nil {
			return AssistantReadinessResult{Status: AssistantStatusBusy, Reason: "Radiance is not available"}
		}
		inst, err := s.radiance.Instance(instID)
		if err != nil {
			return AssistantReadinessResult{Status: AssistantStatusBusy, Reason: "Radiance instance " + instID + " not found"}
		}
		// Never fight an active GPU conversion stage holding the same GPUs.
		if jobID, gpus := s.radConvertActiveGPUs(); jobID != "" {
			for _, g := range inst.GPUs {
				if slices.Contains(gpus, g) {
					return AssistantReadinessResult{
						Status:     AssistantStatusBusy,
						InstanceID: instID,
						Reason:     fmt.Sprintf("GPU %d is held by active conversion job %s.", g, jobID),
					}
				}
			}
		}
		st := s.radianceStatus(instID)
		if st.State == process.StateRunning {
			return AssistantReadinessResult{Status: AssistantStatusReady, InstanceID: instID}
		}
		if st.State == process.StateStarting {
			return AssistantReadinessResult{
				Status:     AssistantStatusRestoring,
				InstanceID: instID,
				Reason:     "Restoring Radiance instance " + instID + "...",
			}
		}
		if st.State == process.StateFailed {
			// Not started again here: the page asks every few seconds.
			why, _, _ := strings.Cut(strings.TrimSpace(st.Error), "\n")
			return assistantFailed(instID, "Radiance instance %s failed (%s). Start it on the Server page, or choose another model.", instID, why)
		}
		if err := s.restoreAssistantInstance(ctx, instID); err != nil {
			slog.Warn("could not start a Radiance instance for the converter's assistant", "instance", instID, "error", err)
			return assistantFailed(instID, "Radiance instance %s cannot start: %v", instID, err)
		}
		return AssistantReadinessResult{
			Status:     AssistantStatusRestoring,
			InstanceID: instID,
			Reason:     "Restoring Radiance instance " + instID + "...",
		}

	case "llama":
		if jobID, _ := s.radConvertActiveGPUs(); jobID != "" {
			return AssistantReadinessResult{
				Status: AssistantStatusBusy,
				Reason: "A GPU conversion/calibration stage is currently running (" + jobID + ").",
			}
		}
		return AssistantReadinessResult{Status: AssistantStatusReady}

	case "endpoint":
		return AssistantReadinessResult{Status: AssistantStatusReady}

	default:
		return AssistantReadinessResult{Status: AssistantStatusBusy, Reason: "unknown assistant model kind: " + kind}
	}
}

func assistantFailed(instID, format string, args ...any) AssistantReadinessResult {
	return AssistantReadinessResult{
		Status:     AssistantStatusFailed,
		InstanceID: instID,
		Reason:     fmt.Sprintf(format, args...),
	}
}

// restoreAssistantInstance starts a stopped Radiance instance for the
// assistant: through the converter when it paused the instance, so its job
// no longer lists it, else like the Server page does.
func (s *Server) restoreAssistantInstance(ctx context.Context, instID string) error {
	if s.radConvertRunner != nil {
		if err := s.radConvertRunner.RestoreInstance(ctx, instID); err != nil {
			return err
		}
	}
	return s.startRadianceAsync(ctx, instID)
}

// multiModelBackend implements llmcall.Backend for all converter assistant models.
type multiModelBackend struct {
	s *Server
}

func (b *multiModelBackend) Busy() string { return "" }

func (b *multiModelBackend) RouterURL() string {
	return b.s.routerBaseURL()
}

func (b *multiModelBackend) Prepare(ctx context.Context, modelRef string) (llmcall.Target, error) {
	s := b.s
	readiness := s.AssistantReadiness(ctx, modelRef)
	switch readiness.Status {
	case AssistantStatusRestoring:
		return llmcall.Target{}, &ErrModelRestoring{InstanceID: readiness.InstanceID}
	case AssistantStatusBusy:
		return llmcall.Target{}, fmt.Errorf("%w: %s", llmcall.ErrBusy, readiness.Reason)
	case AssistantStatusMissingHelper, AssistantStatusFailed:
		return llmcall.Target{}, errors.New(readiness.Reason)
	}

	ref := strings.TrimSpace(modelRef)
	if ref == "" || ref == "default" {
		h := s.helperModel()
		if h == nil {
			return llmcall.Target{}, errors.New("no helper model is installed")
		}
		return (&helperBackend{s: s}).Prepare(ctx, h.ID)
	}

	kind, rest, _ := strings.Cut(ref, ":")
	switch kind {
	case "llama":
		return (&helperBackend{s: s}).Prepare(ctx, rest)

	case "radiance":
		instID, modelName, _ := strings.Cut(rest, ":")
		inst, err := s.radiance.Instance(instID)
		if err != nil {
			return llmcall.Target{}, err
		}
		p, err := s.radiancePlacement(ctx)
		if err != nil {
			return llmcall.Target{}, err
		}
		return llmcall.Target{
			RouterName: modelName,
			BaseURL:    s.radianceMgr.BaseURL(inst, p),
			AuthHeader: "Bearer " + inst.APIKey,
			Thinking:   llmcall.Thinking{Toggle: models.ReasoningToggleChatTemplateKwargs, Kwarg: "enable_thinking"},
		}, nil

	case "endpoint":
		epID, modelName, _ := strings.Cut(rest, ":")
		if s.endpoints == nil {
			return llmcall.Target{}, errors.New("external endpoints are unavailable")
		}
		ep, err := s.endpoints.Get(epID)
		if err != nil {
			return llmcall.Target{}, err
		}
		auth := ""
		if ep.APIKey != "" {
			auth = "Bearer " + ep.APIKey
		}
		return llmcall.Target{
			RouterName: modelName,
			BaseURL:    ep.BaseURL,
			AuthHeader: auth,
		}, nil
	}

	return llmcall.Target{}, fmt.Errorf("unsupported assistant model %q", modelRef)
}

func (s *Server) convertLLMClient() *llmcall.Client {
	return &llmcall.Client{
		Backend:   &multiModelBackend{s: s},
		HTTP:      &http.Client{Timeout: 5 * time.Minute},
		MaxTokens: 4096,
	}
}
