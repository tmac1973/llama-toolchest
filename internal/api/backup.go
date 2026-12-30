package api

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/backup"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
)

// handleBackupExport serves the configuration backup as a JSON download.
// Same-origin UI route like the rest of /api (apiKeyAuth guards /v1
// only), so outside --secure anyone who reaches the port can call it.
// Secrets are included only on the explicit ?secrets=1 opt-in; this is
// the one route that returns them, which is kept open on purpose and
// documented in docs/secure.md#who-can-reach-the-api.
func (s *Server) handleBackupExport(w http.ResponseWriter, r *http.Request) {
	includeSecrets := r.URL.Query().Get("secrets") == "1"

	s.cfgMu.Lock()
	f := backup.Assemble(s.cfg, s.builder, s.registry, s.monitor.Current().GPU, includeSecrets)
	s.cfgMu.Unlock()

	data, err := f.Marshal()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	// The file can hold tokens and the API key: no browser or proxy may
	// keep a copy.
	w.Header().Set("Cache-Control", "no-store")
	attachment(w, "llama-toolchest-backup-"+time.Now().Format("2006-01-02")+".json")
	w.Write(data)
}

// restoreFileLimit bounds the uploaded backup; real backups are
// kilobytes, so 10 MB is generous.
const restoreFileLimit = 10 << 20

// handleRestore applies an uploaded backup file with merge semantics and
// an itemized report.
//
// Response contract — failures must be visible, and htmx doesn't swap
// non-2xx responses: htmx callers always get 200 with the report
// partial, refusals rendered as a report carrying only Error. Non-htmx
// clients get real status codes (400 structural/empty-selection, 409
// job-busy) with a JSON body.
func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	fail := func(status int, msg string) {
		if isHTMX(r) {
			respondHTML(w)
			s.renderPartial(w, "restore_report", backup.Report{Error: msg})
			return
		}
		respondJSONStatus(w, status, map[string]string{"error": msg})
	}

	// A restore mid-benchmark would change configs a running cell
	// reports as fixed — same guard as router start/restart.
	if s.routerBusyWithJob() {
		fail(http.StatusConflict, "a benchmark job is currently running — cancel it before restoring")
		return
	}

	if err := r.ParseMultipartForm(restoreFileLimit); err != nil {
		fail(http.StatusBadRequest, "invalid upload: "+err.Error())
		return
	}
	sel := backup.Selections{
		Settings:     r.FormValue("sec_settings") == "on",
		RuntimeEnv:   r.FormValue("sec_env") == "on",
		FlagPresets:  r.FormValue("sec_flags") == "on",
		ModelConfigs: r.FormValue("sec_models") == "on",
	}
	if sel.None() {
		fail(http.StatusBadRequest, "select at least one section to restore")
		return
	}

	file, _, err := r.FormFile("file")
	if err != nil {
		fail(http.StatusBadRequest, "no backup file in upload")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, restoreFileLimit))
	if err != nil {
		fail(http.StatusBadRequest, "reading upload: "+err.Error())
		return
	}

	f, err := backup.Parse(data)
	if err != nil {
		fail(http.StatusBadRequest, err.Error())
		return
	}

	report := backup.Apply(f, sel, s.restoreDeps())

	if report.AppliedModelConfigs > 0 {
		if _, err := s.registry.WritePresetINI(s.activeTarget()); err != nil {
			report.Warnings = append(report.Warnings, "failed to regenerate preset: "+err.Error())
		}
	}

	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "restore_report", report)
		return
	}
	respondJSON(w, report)
}

// restoreDeps wires the engine's collaborators to the live server. Every
// mutation goes through an existing single-source setter.
func (s *Server) restoreDeps() backup.Deps {
	return backup.Deps{
		ApplySettings: func(in backup.Settings) ([]string, error) {
			s.cfgMu.Lock()
			defer s.cfgMu.Unlock()
			var changed []string
			if in.ModelsMax != nil && s.cfg.ModelsMax != *in.ModelsMax {
				s.cfg.ModelsMax = *in.ModelsMax
				changed = append(changed, "models_max")
			}
			// A backup from before the eviction setting has router_memory.
			eviction := in.Eviction
			if eviction == nil && in.RouterMemory != nil {
				e := routerMemoryEviction(*in.RouterMemory)
				eviction = &e
			}
			if eviction != nil && config.ValidEviction(*eviction) && s.cfg.Eviction != *eviction {
				s.cfg.Eviction = *eviction
				changed = append(changed, "eviction")
			}
			// A backup from before 0 meant 0 MiB counted anything below
			// the default as the default.
			oldMargin := func(mib int) int {
				if !in.VRAMMarginZeroOK && mib < config.DefaultVRAMMarginMiB {
					return config.DefaultVRAMMarginMiB
				}
				return mib
			}
			if in.VRAMMarginMiB != nil && validVRAMMarginMiB("vram_margin_mib", *in.VRAMMarginMiB) == nil {
				if mib := oldMargin(*in.VRAMMarginMiB); s.cfg.VRAMMarginAll() != mib {
					s.cfg.VRAMMarginMiB = &mib
					changed = append(changed, "vram_margin_mib")
				}
			}
			// Merged, never deleted: a GPU margin the backup does not name
			// stays.
			for _, g := range slices.Sorted(maps.Keys(in.VRAMMarginByGPU)) {
				mib := in.VRAMMarginByGPU[g]
				if g < 0 || validVRAMMarginMiB("vram_margin_by_gpu", mib) != nil {
					continue
				}
				mib = oldMargin(mib)
				if cur, ok := s.cfg.VRAMMarginByGPU[g]; ok && cur == mib {
					continue
				}
				if s.cfg.VRAMMarginByGPU == nil {
					s.cfg.VRAMMarginByGPU = map[int]int{}
				}
				s.cfg.VRAMMarginByGPU[g] = mib
				changed = append(changed, fmt.Sprintf("vram_margin_by_gpu[%d]", g))
			}
			if in.AutoStart != nil && s.cfg.AutoStart != *in.AutoStart {
				s.cfg.AutoStart = *in.AutoStart
				changed = append(changed, "auto_start")
			}
			if in.UIAgent != nil && s.cfg.UIAgent != *in.UIAgent {
				s.cfg.UIAgent = *in.UIAgent
				changed = append(changed, "ui_agent")
			}
			if in.CoreDumps != nil && s.cfg.CoreDumps != *in.CoreDumps {
				s.cfg.CoreDumps = *in.CoreDumps
				changed = append(changed, "core_dumps")
			}
			if in.LogLevel != nil && *in.LogLevel != "" && s.cfg.LogLevel != *in.LogLevel {
				s.cfg.LogLevel = *in.LogLevel
				changed = append(changed, "log_level")
			}
			if in.DefaultModelSource != nil && s.cfg.DefaultModelSource != *in.DefaultModelSource {
				s.cfg.DefaultModelSource = modelsource.NormalizeSource(*in.DefaultModelSource)
				changed = append(changed, "default_model_source")
			}
			if in.DefaultModelOff != nil && s.cfg.DefaultModel.Off != *in.DefaultModelOff {
				s.cfg.DefaultModel.Off = *in.DefaultModelOff
				changed = append(changed, "default_model_off")
			}
			if in.DefaultModelName != nil {
				if name := strings.TrimSpace(*in.DefaultModelName); s.cfg.DefaultModel.Name != name {
					s.cfg.DefaultModel.Name = name
					changed = append(changed, "default_model_name")
				}
			}
			if in.DefaultModelPin != nil && s.cfg.DefaultModel.Pin != *in.DefaultModelPin {
				s.cfg.DefaultModel.Pin = *in.DefaultModelPin
				changed = append(changed, "default_model_pin")
			}
			if in.HFToken != nil && s.cfg.HFToken != *in.HFToken {
				s.cfg.HFToken = *in.HFToken
				changed = append(changed, "hf_token")
			}
			if in.MSToken != nil && s.cfg.MSToken != *in.MSToken {
				s.cfg.MSToken = *in.MSToken
				changed = append(changed, "ms_token")
			}
			if in.APIKey != nil && s.cfg.APIKey != *in.APIKey {
				s.cfg.APIKey = *in.APIKey
				changed = append(changed, "api_key")
			}
			if len(changed) > 0 {
				if err := s.saveConfigLocked(); err != nil {
					return nil, err
				}
				s.applyCoreDumpsLocked()
			}
			return changed, nil
		},
		CurrentEnv: func() backup.RuntimeEnv {
			s.cfgMu.Lock()
			defer s.cfgMu.Unlock()
			cur := make(map[string]string, len(s.cfg.RuntimeEnv))
			for k, v := range s.cfg.RuntimeEnv {
				cur[k] = v
			}
			return backup.RuntimeEnv{Curated: cur, Extra: s.cfg.RuntimeEnvExtra}
		},
		ApplyEnv: func(merged backup.RuntimeEnv) error {
			s.cfgMu.Lock()
			defer s.cfgMu.Unlock()
			s.cfg.RuntimeEnv = merged.Curated
			s.cfg.RuntimeEnvExtra = merged.Extra
			return s.saveConfigLocked()
		},
		SaveFlagPreset: s.builder.SaveFlagPreset,
		InstalledModels: func(modelID, quant string) []string {
			var ids []string
			for _, m := range s.registry.List() {
				if m.ModelID == modelID && m.Quant == quant {
					ids = append(ids, m.ID)
				}
			}
			return ids
		},
		ApplyModelConfig: func(id string, cfg models.ModelConfig) error {
			if err := s.registry.SetConfig(id, &cfg); err != nil {
				return err
			}
			if err := s.registry.ClearSeeded(id); err != nil {
				return err
			}
			s.markDirty(id)
			return nil
		},
		SavePending: func(m backup.MissingModel) error {
			return s.registry.SetPendingConfig(models.PendingConfig{
				ModelID:  m.ModelID,
				Quant:    m.Quant,
				Filename: m.Filename,
				Config:   m.Config,
				SavedAt:  time.Now().UTC(),
			})
		},
		ImportProfile: func(p models.ConfigProfile) error {
			_, err := s.registry.ImportProfile(p)
			return err
		},
		NumGPUs:   len(s.monitor.Current().GPU),
		ModelsDir: s.cfg.ModelsPath(),
	}
}

// handleDiscardPending removes a pending config. Responds 204 with an
// HX-Trigger so the models page's listing container (#model-list,
// hx-trigger="modelsChanged from:body") re-fetches itself — the ghost
// card disappears through existing machinery.
func (s *Server) handleDiscardPending(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	modelID, quant := r.FormValue("model_id"), r.FormValue("quant")
	found, err := s.registry.DiscardPendingConfig(modelID, quant)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	if !found {
		http.Error(w, fmt.Sprintf("no pending config for %s %s", modelID, quant), http.StatusNotFound)
		return
	}
	w.Header().Set("HX-Trigger", "modelsChanged")
	w.WriteHeader(http.StatusNoContent)
}
