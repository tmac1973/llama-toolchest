package api

import (
	"errors"
	"fmt"
	"html"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"go.yaml.in/yaml/v3"
)

type settingsResponse struct {
	ListenAddr    string `json:"listen_addr"`
	LlamaPort     int    `json:"llama_port"`
	ProxyEndpoint string `json:"proxy_endpoint"`
	HasAPIKey     bool   `json:"has_api_key"`
	HasHFToken    bool   `json:"has_hf_token"`
	HasMSToken    bool   `json:"has_ms_token"`
	DefaultSource string `json:"default_model_source"`
	DataDir       string `json:"data_dir"`

	GenerationEnabled bool `json:"generation_enabled"`
	ForksEnabled      bool `json:"forks_enabled"`
	// ForksOff are the IDs of the forks switched off one by one.
	ForksOff           []string `json:"forks_off,omitempty"`
	RadianceEnabled    bool     `json:"radiance_enabled"`
	BasaltEnabled      bool     `json:"basalt_enabled"`
	StrataEnabled      bool     `json:"strata_enabled"`
	GenEvict           bool     `json:"gen_evict"`
	GenKeepPromptCache bool     `json:"gen_keep_prompt_cache"`
	GenPortStart       int      `json:"gen_port_start"`
	GenPortCount       int      `json:"gen_port_count"`
	// Eviction is the chosen eviction mode (off, llamacpp or toolchest),
	// and EvictionEffective the one a router start uses now.
	Eviction          string `json:"eviction"`
	EvictionEffective string `json:"eviction_effective"`
	ModelsMax         int    `json:"models_max"`
	// VRAMMarginMiB is the memory kept free on each GPU (the default
	// when none is set), and VRAMMarginByGPU the GPUs with a margin of
	// their own, by index.
	VRAMMarginMiB   int         `json:"vram_margin_mib"`
	VRAMMarginByGPU map[int]int `json:"vram_margin_by_gpu,omitempty"`
	// DefaultModelOn, DefaultModelName and DefaultModelPin are the
	// virtual model name: the name clients send ("default" when none is
	// saved), and the model it always goes to ("" for none).
	DefaultModelOn   bool   `json:"default_model_on"`
	DefaultModelName string `json:"default_model_name"`
	DefaultModelPin  string `json:"default_model_pin"`

	// EnvOverrides maps each setting an environment variable overrides
	// (by its YAML name) to that variable. The values above are the ones
	// in use; a change saved through PUT goes to the config file and
	// applies once the variable is removed.
	EnvOverrides map[string]string `json:"env_overrides,omitempty"`
}

// validForksOff checks a forks_off list: each ID must name a curated
// fork. It returns the list without repeats, nil when empty.
func validForksOff(ids []string) ([]string, error) {
	var out []string
	for _, id := range ids {
		if _, ok := findFork(id); !ok {
			return nil, fmt.Errorf("forks_off: %q is not a curated fork", id)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

type connectionTestResult struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Latency string `json:"latency"`
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfgCopy()
	s.writeSettings(w, r, &cfg)
}

// writeSettings answers with the settings in cfg: a copy, or s.cfg when
// the caller holds cfgMu (the Settings save).
func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request, cfg *config.Config) {
	resp := settingsResponse{
		ListenAddr:    cfg.ListenAddr,
		LlamaPort:     cfg.LlamaPort,
		ProxyEndpoint: proxyEndpointFor(cfg.ExternalURL),
		HasAPIKey:     cfg.APIKey != "",
		HasHFToken:    cfg.HFToken != "",
		HasMSToken:    cfg.MSToken != "",
		DefaultSource: modelsource.NormalizeSource(cfg.DefaultModelSource),
		DataDir:       cfg.DataDir,

		GenerationEnabled:  cfg.GenerationEnabled,
		ForksEnabled:       cfg.ForksEnabled,
		ForksOff:           cfg.ForksOff,
		RadianceEnabled:    cfg.RadianceEnabled,
		BasaltEnabled:      cfg.BasaltEnabled,
		StrataEnabled:      cfg.StrataEnabled,
		Eviction:           cfg.Eviction,
		EvictionEffective:  cfg.EffectiveEviction(),
		ModelsMax:          cfg.ModelsMax,
		GenEvict:           cfg.GenEvict,
		GenKeepPromptCache: cfg.GenKeepPromptCache,
		VRAMMarginMiB:      cfg.VRAMMarginAll(),
		VRAMMarginByGPU:    cfg.VRAMMarginByGPU,
		DefaultModelOn:     cfg.DefaultModelOn(),
		DefaultModelName:   cfg.DefaultModelName(),
		DefaultModelPin:    cfg.DefaultModel.Pin,
	}
	resp.GenPortStart, resp.GenPortCount = cfg.GenPorts(s.inContainer())
	for _, f := range []string{config.FieldExternalURL, config.FieldLlamaPort, config.FieldGenPublicPortStart} {
		if v := cfg.EnvVar(f); v != "" {
			if resp.EnvOverrides == nil {
				resp.EnvOverrides = map[string]string{}
			}
			resp.EnvOverrides[f] = v
		}
	}

	if isHTMX(r) {
		respondHTML(w)
		w.Write([]byte("<p>Settings saved.</p>"))
		return
	}

	respondJSON(w, resp)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	// Held across the whole mutate-then-persist sequence: the benchmark
	// queue writes cfg.ActiveBuild from its own goroutine, and two
	// interleaved saveConfig calls could otherwise serialize a
	// half-updated struct and lose one side's changes.
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()

	// Set when this request changed the runtime environment section, so
	// the response can carry the variable warnings and refreshed preview.
	envTouched := false
	// Switching generation backends off stops every running instance;
	// switching them on starts the auto-start ones, as a start does.
	wasGenerationEnabled := s.cfg.GenerationEnabled
	wasForkOn := forkSwitches(s.cfg)
	wasRadianceEnabled := s.cfg.RadianceEnabled
	wasBasaltEnabled := s.cfg.BasaltEnabled
	wasStrataEnabled := s.cfg.StrataEnabled
	// eviction is the eviction mode as this request sets it, nil when it
	// does not; applied once the rest is (applyEvictionLocked).
	var eviction *string
	// defaultModel is this request's change to the virtual model name;
	// checked and applied once the rest is (applyDefaultModelLocked).
	var defaultModel defaultModelUpdate

	if isJSONRequest(r) {
		var update struct {
			LlamaPort *int    `json:"llama_port,omitempty"`
			APIKey    *string `json:"api_key,omitempty"`
			HFToken   *string `json:"hf_token,omitempty"`
			MSToken   *string `json:"ms_token,omitempty"`

			DefaultModelSource *string `json:"default_model_source,omitempty"`

			GenerationEnabled *bool `json:"generation_enabled,omitempty"`
			ForksEnabled      *bool `json:"forks_enabled,omitempty"`
			// ForksOff replaces the list of forks switched off one by
			// one; [] switches every fork on.
			ForksOff           *[]string `json:"forks_off,omitempty"`
			RadianceEnabled    *bool     `json:"radiance_enabled,omitempty"`
			BasaltEnabled      *bool     `json:"basalt_enabled,omitempty"`
			StrataEnabled      *bool     `json:"strata_enabled,omitempty"`
			GenEvict           *bool     `json:"gen_evict,omitempty"`
			GenKeepPromptCache *bool     `json:"gen_keep_prompt_cache,omitempty"`
			GenPortStart       *int      `json:"gen_port_start,omitempty"`
			GenPortCount       *int      `json:"gen_port_count,omitempty"`
			Eviction           *string   `json:"eviction,omitempty"`
			ModelsMax          *int      `json:"models_max,omitempty"`
			// VRAMMarginByGPU replaces every per-GPU margin; {} clears them.
			VRAMMarginMiB   *int         `json:"vram_margin_mib,omitempty"`
			VRAMMarginByGPU *map[int]int `json:"vram_margin_by_gpu,omitempty"`
			// RouterMemory is the older switch: true is llama.cpp,
			// false is off. Eviction wins when both are sent.
			RouterMemory *bool `json:"router_memory,omitempty"`

			DefaultModelOn   *bool   `json:"default_model_on,omitempty"`
			DefaultModelName *string `json:"default_model_name,omitempty"`
			DefaultModelPin  *string `json:"default_model_pin,omitempty"`
		}
		if !decodeJSONBody(w, r, &update) {
			return
		}
		defaultModel = defaultModelUpdate{On: update.DefaultModelOn, Name: update.DefaultModelName, Pin: update.DefaultModelPin}
		eviction = update.Eviction
		if eviction == nil && update.RouterMemory != nil {
			e := routerMemoryEviction(*update.RouterMemory)
			eviction = &e
		}
		if update.ModelsMax != nil {
			if *update.ModelsMax < 0 {
				http.Error(w, "models_max must be 0 (no limit) or more", http.StatusBadRequest)
				return
			}
			s.cfg.ModelsMax = *update.ModelsMax
		}
		if update.VRAMMarginMiB != nil {
			if err := validVRAMMarginMiB("vram_margin_mib", *update.VRAMMarginMiB); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.cfg.VRAMMarginMiB = update.VRAMMarginMiB
		}
		if update.VRAMMarginByGPU != nil {
			for g, mib := range *update.VRAMMarginByGPU {
				err := validVRAMMarginMiB(fmt.Sprintf("vram_margin_by_gpu[%d]", g), mib)
				if err == nil && g < 0 {
					err = fmt.Errorf("vram_margin_by_gpu: GPU index %d is not valid", g)
				}
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
			}
			s.cfg.VRAMMarginByGPU = maps.Clone(*update.VRAMMarginByGPU)
			if len(s.cfg.VRAMMarginByGPU) == 0 {
				s.cfg.VRAMMarginByGPU = nil
			}
		}
		// Checked before anything is changed, so a rejected range leaves
		// the other fields in this request unsaved too.
		if update.GenPortStart != nil || update.GenPortCount != nil {
			if err := s.applyGenPorts(update.GenPortStart, update.GenPortCount); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		if update.GenerationEnabled != nil {
			s.cfg.GenerationEnabled = *update.GenerationEnabled
		}
		if update.ForksEnabled != nil {
			s.cfg.ForksEnabled = *update.ForksEnabled
		}
		if update.ForksOff != nil {
			off, err := validForksOff(*update.ForksOff)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.cfg.ForksOff = off
		}
		if update.RadianceEnabled != nil {
			s.cfg.RadianceEnabled = *update.RadianceEnabled
		}
		if update.BasaltEnabled != nil {
			s.cfg.BasaltEnabled = *update.BasaltEnabled
		}
		if update.StrataEnabled != nil {
			s.cfg.StrataEnabled = *update.StrataEnabled
		}
		if update.GenEvict != nil {
			s.cfg.GenEvict = *update.GenEvict
		}
		if update.GenKeepPromptCache != nil {
			s.cfg.GenKeepPromptCache = *update.GenKeepPromptCache
		}
		if update.LlamaPort != nil {
			s.cfg.SetLlamaPort(*update.LlamaPort)
		}
		if update.APIKey != nil {
			s.cfg.APIKey = *update.APIKey
		}
		if update.HFToken != nil {
			s.cfg.HFToken = *update.HFToken
		}
		if update.MSToken != nil {
			s.cfg.MSToken = *update.MSToken
		}
		// Normalized on the way in so an unrecognized value can't be
		// persisted and then silently mean HuggingFace forever after.
		if update.DefaultModelSource != nil {
			s.cfg.DefaultModelSource = modelsource.NormalizeSource(*update.DefaultModelSource)
		}
	} else {
		if !parseForm(w, r) {
			return
		}
		if r.Form.Has("eviction") {
			e := r.FormValue("eviction")
			eviction = &e
		}
		defaultModel = formDefaultModel(r.Form)
		if r.Form.Has("vram_margin_touched") {
			all, byGPU, err := formVRAMMargin(r, s.cfg.VRAMMarginByGPU)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.cfg.VRAMMarginMiB, s.cfg.VRAMMarginByGPU = all, byGPU
		}
		if r.Form.Has("gen_port_start") || r.Form.Has("gen_port_count") {
			start, count, err := formGenPorts(r)
			if err == nil {
				err = s.applyGenPorts(start, count)
			}
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
		}
		// A blank secret field means "keep the saved value", so removing
		// one takes the separate clear_* checkbox. A value typed in the
		// field wins over the checkbox.
		formSecret(r, "api_key", &s.cfg.APIKey)
		formSecret(r, "hf_token", &s.cfg.HFToken)
		formSecret(r, "ms_token", &s.cfg.MSToken)
		// A select always posts a value, so presence of the field means
		// the user chose; unlike the token fields there is no "left
		// blank means leave alone" case.
		if r.Form.Has("default_model_source") {
			s.cfg.DefaultModelSource = modelsource.NormalizeSource(r.FormValue("default_model_source"))
		}
		if r.Form.Has("external_url") {
			s.cfg.SetExternalURL(r.FormValue("external_url"))
		}
		if r.Form.Has("active_build") {
			s.cfg.ActiveBuild = r.FormValue("active_build")
		}
		if r.Form.Has("models_max") {
			if v, err := strconv.Atoi(r.FormValue("models_max")); err == nil && v >= 0 {
				s.cfg.ModelsMax = v
			}
		}
		// Runtime env. Presence of the marker means the form included
		// this section, so a blanked field clears the value rather than
		// being ignored. Fields absent from the form entirely (curated
		// options hidden by the backend filter) keep their saved value —
		// though the filter already keeps any set variable visible, so
		// this is a second line of defense, not the mechanism.
		if r.Form.Has("runtime_env_touched") {
			env := map[string]string{}
			for _, opt := range config.RuntimeEnvOptions() {
				if r.Form.Has("env_" + opt.Name) {
					if v := strings.TrimSpace(r.FormValue("env_" + opt.Name)); v != "" {
						env[opt.Name] = v
					}
				} else if v := strings.TrimSpace(s.cfg.RuntimeEnv[opt.Name]); v != "" {
					env[opt.Name] = v
				}
			}
			extra := s.cfg.RuntimeEnvExtra
			if r.Form.Has("runtime_env_extra") {
				// The page shows secret-looking values masked; a line left
				// masked keeps its stored value.
				extra = config.UnmaskEnvText(r.FormValue("runtime_env_extra"), s.cfg.RuntimeEnvExtra)
			}
			set := config.EnvSet{Curated: env, Extra: extra}
			if err := set.Validate(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			s.cfg.RuntimeEnv = env
			s.cfg.RuntimeEnvExtra = extra
			envTouched = true
		}
		if r.Form.Has("auto_start_touched") {
			s.cfg.AutoStart = r.FormValue("auto_start") == "on"
		}
		if r.Form.Has("ui_agent_touched") {
			s.cfg.UIAgent = r.FormValue("ui_agent") == "on"
		}
		if r.Form.Has("core_dumps_touched") {
			s.cfg.CoreDumps = r.FormValue("core_dumps") == "on"
		}
		if r.Form.Has("generation_touched") {
			s.cfg.GenerationEnabled = r.FormValue("generation_enabled") == "on"
		}
		if r.Form.Has("forks_touched") {
			s.cfg.ForksEnabled = r.FormValue("forks_enabled") == "on"
		}
		// The per-fork switches come in their own form, which carries
		// a fork_off_touched marker and one fork_on value per fork that
		// is on.
		if r.Form.Has("fork_off_touched") {
			var off []string
			for _, f := range curatedForks() {
				if !slices.Contains(r.Form["fork_on"], f.ID) {
					off = append(off, f.ID)
				}
			}
			s.cfg.ForksOff = off
		}
		if r.Form.Has("radiance_touched") {
			s.cfg.RadianceEnabled = r.FormValue("radiance_enabled") == "on"
		}
		if r.Form.Has("basalt_touched") {
			s.cfg.BasaltEnabled = r.FormValue("basalt_enabled") == "on"
		}
		if r.Form.Has("strata_touched") {
			s.cfg.StrataEnabled = r.FormValue("strata_enabled") == "on"
		}
		if r.Form.Has("gen_evict_touched") {
			s.cfg.GenEvict = r.FormValue("gen_evict") == "on"
		}
		if r.Form.Has("gen_keep_prompt_cache_touched") {
			s.cfg.GenKeepPromptCache = r.FormValue("gen_keep_prompt_cache") == "on"
		}
		if r.Form.Has("models_dir") {
			newDir := strings.TrimSpace(r.FormValue("models_dir"))
			if newDir != s.cfg.ModelsDir {
				if err := validateModelsDir(newDir); err != nil {
					http.Error(w, fmt.Sprintf("models_dir: %s", err), http.StatusBadRequest)
					return
				}
				s.cfg.ModelsDir = newDir
			}
		}
	}

	if err := s.applyEvictionLocked(eviction); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.applyDefaultModelLocked(defaultModel); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Persist config
	if err := s.saveConfigLocked(); err != nil {
		slog.Error("settings not saved", "error", err)
		if isHTMX(r) {
			// 200, so htmx shows the message where "Settings saved." goes.
			respondHTML(w)
			fmt.Fprintf(w, `<p><mark>Settings not saved: %s</mark></p>`, html.EscapeString(err.Error()))
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	// A token saved here has to reach the live clients, or it would only
	// take effect on the next restart while the page cheerfully reports
	// it as set.
	s.applySourceCredentialsLocked()
	s.applyCoreDumpsLocked()
	// In the background: each stop can wait for a backend to exit, and
	// each start for a health check.
	switch {
	case wasGenerationEnabled && !s.cfg.GenerationEnabled && s.genMgr != nil:
		go func() {
			s.genSwitchMu.Lock()
			defer s.genSwitchMu.Unlock()
			s.genMgr.StopAll()
		}()
	case !wasGenerationEnabled && s.cfg.GenerationEnabled:
		go func() {
			s.genSwitchMu.Lock()
			defer s.genSwitchMu.Unlock()
			if s.genAutoStartFn != nil {
				s.genAutoStartFn()
				return
			}
			s.autoStartGenInstances(false)
		}()
	}
	nowForkOn := forkSwitches(s.cfg)
	s.forksSwitched(wasForkOn, nowForkOn)
	s.radianceSwitched(wasRadianceEnabled, s.cfg.RadianceEnabled)
	s.basaltSwitched(wasBasaltEnabled, s.cfg.BasaltEnabled)
	s.strataSwitched(wasStrataEnabled, s.cfg.StrataEnabled)

	if isHTMX(r) {
		if wasGenerationEnabled != s.cfg.GenerationEnabled || !maps.Equal(wasForkOn, nowForkOn) ||
			wasRadianceEnabled != s.cfg.RadianceEnabled || wasBasaltEnabled != s.cfg.BasaltEnabled ||
			wasStrataEnabled != s.cfg.StrataEnabled {
			// The Settings page shows some generation settings only
			// while generation is on, and draws them
			// once, server-side. Reload it so they appear or go at once;
			// the switch's form puts its card's anchor in the address
			// first, so the reload lands on that card. Fork sections on
			// other pages are drawn the same way.
			w.Header().Set("HX-Refresh", "true")
		}
		// The Eviction card fetches itself again on this event, since
		// several settings change what it shows.
		w.Header().Set("HX-Trigger", "settingsSaved")
		respondHTML(w)
		if envTouched {
			// Variable warnings plus an out-of-band refresh of the
			// effective-environment preview.
			s.renderPartial(w, "runtime_env_status", struct {
				Warnings  []string
				Effective []envLine
			}{
				Warnings:  s.cfg.EnvSet().Warnings(),
				Effective: effectiveEnvLines(s.cfg.EnvSet()),
			})
			return
		}
		msg := "Settings saved."
		if r.Form.Has("vram_margin_touched") && lowVRAMMargin(s.cfg) {
			msg += " " + lowMarginWarning
		}
		if v := s.cfg.EnvVar(config.FieldExternalURL); v != "" && r.Form.Has("external_url") {
			msg = "Saved to the config file. " + v + " still sets the URL in use; the saved value applies once that variable is removed."
		}
		// Out-of-band swap to update the proxy endpoint display
		fmt.Fprintf(w, `<p>%s</p><pre id="proxy-endpoint" hx-swap-oob="true">%s</pre>`, html.EscapeString(msg), html.EscapeString(proxyEndpointFor(s.cfg.ExternalURL)))
		return
	}

	s.writeSettings(w, r, s.cfg)
}

func (s *Server) handleTestConnection(w http.ResponseWriter, r *http.Request) {
	url := s.routerBaseURL() + "/v1/models"

	client := &http.Client{Timeout: 5 * time.Second}
	start := time.Now()
	resp, err := client.Get(url)
	latency := time.Since(start)

	result := connectionTestResult{
		Latency: latency.Truncate(time.Millisecond).String(),
	}

	if err != nil {
		result.Error = err.Error()
	} else {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			result.OK = true
		} else {
			result.Error = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
	}

	if isHTMX(r) {
		respondHTML(w)
		s.renderPartial(w, "connection_result", result)
		return
	}

	respondJSON(w, result)
}

// applyGenPorts validates and stores a new generation port range. A nil
// value keeps the current one. Inside a container the range is fixed by
// the published ports, so any change is refused. Callers must hold cfgMu.
func (s *Server) applyGenPorts(start, count *int) error {
	if s.inContainer() {
		start, count := s.cfg.GenPorts(true)
		return fmt.Errorf("the generation port range is fixed at %d–%d inside a container; change the number of ports or the host side with setup.sh instead", start, start+count-1)
	}
	newStart, newCount := s.cfg.GenPorts(false)
	if start != nil {
		newStart = *start
	}
	if count != nil {
		newCount = *count
	}
	if err := config.ValidateGenPorts(newStart, newCount, s.cfg.LlamaPort, s.cfg.ListenAddr); err != nil {
		return err
	}
	s.cfg.GenPortStart, s.cfg.GenPortCount = newStart, newCount
	return nil
}

// formGenPorts reads the generation port fields from the settings form.
// A field that is absent keeps its current value.
func formGenPorts(r *http.Request) (start, count *int, err error) {
	for _, f := range []struct {
		name string
		dst  **int
	}{{"gen_port_start", &start}, {"gen_port_count", &count}} {
		if !r.Form.Has(f.name) {
			continue
		}
		v, err := strconv.Atoi(strings.TrimSpace(r.FormValue(f.name)))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: not a number", f.name)
		}
		*f.dst = &v
	}
	return start, count, nil
}

// formSecret applies a secret field from the settings form to dst: a
// typed value replaces it, a blank field keeps it, and the clear_<name>
// checkbox (with the field blank) removes it.
func formSecret(r *http.Request, name string, dst *string) {
	switch v := r.FormValue(name); {
	case v != "":
		*dst = v
	case r.FormValue("clear_"+name) == "1":
		*dst = ""
	}
}

// saveConfigLocked persists cfg. Callers must hold cfgMu.
//
// The file holds the HuggingFace and ModelScope tokens and the API key, so
// it is written readable by its owner only, and replaced atomically so a
// failed write leaves the previous file whole.
func (s *Server) saveConfigLocked() error {
	// Write back to the same path the config was loaded from, so the next
	// startup actually sees what the user just changed. Old behavior wrote
	// to <DataDir>/config/llama-toolchest.yaml unconditionally, which only
	// matched the read path in container mode — host installs read from
	// ~/.config/... or /etc/..., so saved settings silently vanished on
	// the next restart.
	configPath := s.configPath
	if configPath == "" {
		// Defensive fallback for callers that didn't supply a path
		// (e.g. tests). Same shape as the legacy default.
		configPath = filepath.Join(s.cfg.DataDir, "config", "llama-toolchest.yaml")
	}
	// Fields an environment variable overrides are written with the
	// file's own value, so the override does not outlive the variable.
	data, err := yaml.Marshal(s.cfg.FileValues())
	if err != nil {
		return fmt.Errorf("saving settings: %w", err)
	}
	if err := atomicfile.WriteMode(configPath, data, 0o600); err != nil {
		return fmt.Errorf("saving settings to %s: %w", configPath, err)
	}
	return nil
}

// validateModelsDir checks that a user-supplied models directory path is
// usable. Empty is allowed — that means "use the default <DataDir>/models".
// Otherwise the path must exist, be a directory, and be readable by us.
func validateModelsDir(path string) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return errors.New("must be an absolute path")
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errors.New("path does not exist")
		}
		return err
	}
	if !info.IsDir() {
		return errors.New("not a directory")
	}
	// Check readability — opening the dir is a cheap proxy.
	dh, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("not readable: %w", err)
	}
	dh.Close()
	return nil
}

// proxyEndpoint is the /v1 URL clients should use: the external URL that
// all dashboard links are built from. It used to be built from the listen
// address, which gave "http://localhost127.0.0.1:3000/v1" when that
// address included a host.
func (s *Server) proxyEndpoint() string {
	return proxyEndpointFor(s.externalURL())
}

// proxyEndpointFor is proxyEndpoint for a given external URL, for code
// that holds cfgMu.
func proxyEndpointFor(externalURL string) string {
	return strings.TrimRight(externalURL, "/") + "/v1"
}
