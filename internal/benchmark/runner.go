package benchmark

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/routerclient"
	"github.com/tmac1973/llama-toolchest/internal/serverlog"
)

// RunConfig holds everything needed to execute a benchmark.
type RunConfig struct {
	Run        BenchmarkRun
	Preset     Preset
	RouterURL  string // e.g. "http://localhost:8080"; the /v1 proxy for an instance
	RouterName string // model name the router (or the instance) knows
	// Instance measures a fork, Radiance, Basalt or Strata model through the
	// toolchest's /v1 API: the router steps (unload all, load) are skipped,
	// and the warmup waits for the instance's first answer.
	Instance bool
	// Speech is set for a model that only speaks. Warmup and the
	// measured requests then go to /v1/audio/speech. llama-server refuses
	// /v1/chat/completions for those models (HTTP 501), including the
	// ones that keep a chat template and answer chat with noise
	// (VoxCPM2, Fish S2 Pro). A model that also chats keeps the chat
	// requests. The speech check does not record tokens per second: the
	// answer is audio, not timings.
	Speech bool
	// DecisionOnly is set for a decision model that makes no text
	// (models.Model.Decides). llama-server answers its chat requests with
	// 501, so the run fails before the load.
	DecisionOnly bool
	// APIKey is sent as a bearer token with every request and given to
	// llama-benchy. Empty sends none, as the router needs none.
	APIKey   string
	HFRepoID string // HuggingFace repo id; passed to llama-benchy as --tokenizer
	HFToken  string // forwarded as HF_TOKEN to llama-benchy (avoids HF rate limiting)
	HFHome   string // forwarded as HF_HOME so the tokenizer cache persists across runs
	Sampling SamplingParams
	// Reasoning is how this model's thinking mode is turned off, used by
	// the recall workload so its generation is recall rather than
	// deliberation.
	Reasoning ReasoningControl

	// Memory returns what the model's current load allocated, once it is
	// loaded. Nil, or a false second return, when nothing was measured —
	// llama.cpp itemises its buffers only at log verbosity 4, so a cell
	// run with the default setting has timings and no footprint.
	//
	// A callback rather than a value because the load happens inside
	// Run: the figure does not exist when the RunConfig is built.
	Memory func(modelID string) (MemorySnapshot, bool)

	// ServerLog returns the llama-server log lines still held, oldest
	// first. Read when a run starts, to mark where its own output
	// begins, and again if it fails, to record what the server said
	// about it. Nil leaves a failed run with its own error only.
	ServerLog func() []string
}

// SamplingParams are per-request generation settings. Unlike everything
// in ConfigSnapshot these never reach the preset INI — llama-server
// takes them per chat-completion request — so a job override has to be
// sent with the request rather than applied to the router's config.
// Nil fields are omitted, leaving llama-server on its own defaults.
type SamplingParams struct {
	Temperature   *float64
	TopP          *float64
	TopK          *int
	MinP          *float64
	RepeatPenalty *float64
}

// applyTo writes the set fields into an OpenAI-style request body.
// Key names match llama-server's chat-completions endpoint; top_k,
// min_p and repeat_penalty are llama.cpp extensions to the OpenAI shape.
func (s SamplingParams) applyTo(body map[string]any) {
	if s.Temperature != nil {
		body["temperature"] = *s.Temperature
	}
	if s.TopP != nil {
		body["top_p"] = *s.TopP
	}
	if s.TopK != nil {
		body["top_k"] = *s.TopK
	}
	if s.MinP != nil {
		body["min_p"] = *s.MinP
	}
	if s.RepeatPenalty != nil {
		body["repeat_penalty"] = *s.RepeatPenalty
	}
}

// ProgressUpdate is sent during benchmark execution.
type ProgressUpdate struct {
	Stage  string // "loading", "warmup", "benchmark", "llama-bench", "done", "error"
	Detail string // e.g. "512 tokens, rep 2/3"
	Pct    int    // 0-100
}

// Runner executes benchmarks.
type Runner struct {
	store *Store
}

// NewRunner creates a benchmark runner.
func NewRunner(store *Store) *Runner {
	return &Runner{store: store}
}

// Run executes a benchmark. Sends progress updates to the channel (may be nil).
// The RunConfig.Run must already be saved to the store with StatusRunning.
func (r *Runner) Run(ctx context.Context, cfg RunConfig, progress chan<- ProgressUpdate) {
	run := cfg.Run
	startTime := time.Now()

	// Where this run's own server output begins: the last line printed
	// before it started. Everything before it belongs to something else.
	var logMark string
	if cfg.ServerLog != nil {
		if log := cfg.ServerLog(); len(log) > 0 {
			logMark = log[len(log)-1]
		}
	}

	defer func() {
		run.DurationMs = time.Since(startTime).Milliseconds()
		r.store.Save(run)
		if progress != nil {
			close(progress)
		}
	}()

	send := func(stage, detail string, pct int) {
		// Update the run's progress detail so the polling endpoint can serve it
		run.ProgressDetail = detail
		r.store.Save(run)
		if progress != nil {
			select {
			case progress <- ProgressUpdate{Stage: stage, Detail: detail, Pct: pct}:
			default:
			}
		}
	}

	// fail ends the run with headline as its error, adding what
	// llama-server printed about the failure. The router's own answer
	// is one sentence with no cause in it, and the log that has the
	// cause is emptied on the next restart.
	fail := func(headline string) {
		run.Status = StatusFailed
		if cfg.ServerLog != nil {
			run.FailureLog = serverlog.ErrorLines(linesAfter(cfg.ServerLog(), logMark))
		}
		run.Error = withServerReason(headline, run.FailureLog)
		send("error", run.Error, 0)
	}

	// llama-benchy only speaks chat. Refusing before the load keeps a
	// speech model from being started for a preset that cannot measure it.
	if cfg.DecisionOnly {
		fail("this is a decision model: it answers only on /v1/systemone, and benchmarks send chat requests")
		return
	}
	if cfg.Speech && cfg.Preset.EffectiveSource() == PresetSourceBenchy {
		fail("this model only speaks, and llama-benchy sends chat requests")
		return
	}

	if cfg.Instance {
		// The job started the instance; the warmup below waits for its
		// first answer, which also loads a cold Radiance or Basalt model.
		send("loading", "Waiting for the instance to answer...", 5)
	} else {
		// Step 0: Unload all models to ensure clean VRAM for benchmarking
		send("loading", "Unloading all models for clean benchmark...", 3)
		r.unloadAllModels(ctx, cfg.RouterURL)

		// Step 1: Load the benchmark target model
		send("loading", "Loading model into VRAM — this may take a minute for large models...", 5)
		if err := r.ensureModelLoaded(ctx, cfg.RouterURL, cfg.RouterName); err != nil {
			fail(fmt.Sprintf("failed to load model: %v", err))
			return
		}
	}

	// Step 2: Warmup — retry with backoff since model may still be initializing
	if cfg.Speech {
		send("warmup", "Warming up — sending a short speech request...", 10)
	} else {
		send("warmup", "Warming up — sending test request to initialize GPU kernels...", 10)
	}
	var warmupErr error
	noRetry := false
	for attempt := 1; attempt <= 5; attempt++ {
		if cfg.Speech {
			warmupErr = r.sendSpeech(ctx, cfg.RouterURL, cfg.RouterName, cfg.APIKey)
		} else {
			warmupErr = r.sendCompletion(ctx, cfg.RouterURL, cfg.RouterName, 64, 16, cfg.APIKey)
		}
		if warmupErr == nil {
			break
		}
		// Each request for a model that failed to load makes the router
		// load it again, with the same settings. A load that ran out of
		// memory runs out again every time, and one that stopped on a
		// failed assertion stops on it again, so a retry only costs
		// another full load.
		if cfg.ServerLog != nil {
			lines := serverlog.ErrorLines(linesAfter(cfg.ServerLog(), logMark))
			if OutOfMemory(lines) {
				slog.Warn("benchmark warmup failed: out of memory, not retrying", "attempt", attempt, "error", warmupErr)
				noRetry = true
				break
			}
			if FailedAssertion(lines) {
				slog.Warn("benchmark warmup failed: llama-server stopped on a failed assertion, not retrying", "attempt", attempt, "error", warmupErr)
				noRetry = true
				break
			}
		}
		slog.Warn("benchmark warmup attempt failed, retrying...", "attempt", attempt, "error", warmupErr)
		select {
		case <-ctx.Done():
			run.Status = StatusFailed
			run.Error = "cancelled during warmup"
			send("error", run.Error, 0)
			return
		case <-time.After(time.Duration(attempt*3) * time.Second):
		}
	}
	if warmupErr != nil && noRetry {
		fail(fmt.Sprintf("warmup failed: %v", warmupErr))
		return
	}
	if warmupErr != nil {
		fail(fmt.Sprintf("warmup failed after retries: %v", warmupErr))
		return
	}

	// The model is up and has served a request, so everything it will
	// allocate has been allocated. Recorded before the benchmark rather
	// than after, so a cell that fails mid-run still reports what it
	// cost to load — which is often the answer being looked for when a
	// cell fails.
	if cfg.Memory != nil {
		if mem, ok := cfg.Memory(run.ModelID); ok {
			run.Memory = &mem
		}
	}

	// Step 3: Run benchmarks (internal API loop or llama-benchy shell-out).
	switch cfg.Preset.EffectiveSource() {
	case PresetSourceBenchy:
		send("benchmark", "Running llama-benchy via uvx — output will appear when finished...", 30)
		concurrency := cfg.Preset.Concurrency
		if len(concurrency) == 0 {
			concurrency = []int{1}
		}
		apiKey := cfg.APIKey
		if apiKey == "" {
			// llama-benchy needs some key; the router takes any.
			apiKey = "EMPTY"
		}
		results, cmdStr, err := runLlamaBenchy(ctx, BenchyConfig{
			BaseURL:         cfg.RouterURL + "/v1",
			APIKey:          apiKey,
			ServedModelName: cfg.RouterName,
			Tokenizer:       cfg.HFRepoID,
			PromptSizes:     cfg.Preset.PromptTokens,
			GenSizes:        []int{cfg.Preset.GenTokens},
			Runs:            cfg.Preset.Repetitions,
			Concurrency:     concurrency,
			HFToken:         cfg.HFToken,
			HFHome:          cfg.HFHome,
			EarlyReply:      run.Engine != nil && run.Engine.Kind == string(TargetBasalt),
		})
		run.BenchyCommand = cmdStr
		if err != nil {
			run.Status = StatusFailed
			run.Error = err.Error()
			send("error", run.Error, 0)
			return
		}
		run.LlamaBenchy = results
		run.Summary = summarizeBenchy(results)
		run.Status = StatusCompleted
		send("done", "Benchmark complete", 100)
		return

	case PresetSourceInternal, "":
		if cfg.Speech {
			r.runSpeechChecks(ctx, cfg, &run, send, fail)
			return
		}
		// fallthrough to internal API loop below
	case PresetSourceCapability:
		// Capability presets run llama-perplexity directly against the
		// model, never through the router — the cell loop branches on
		// them before ever calling Run. Reaching this case is a bug in
		// the caller, not a state the user can produce.
		run.Status = StatusFailed
		run.Error = "capability presets run through the job runner, not the router benchmark loop"
		send("error", run.Error, 0)
		return
	default:
		run.Status = StatusFailed
		run.Error = fmt.Sprintf("unknown preset source: %q", cfg.Preset.Source)
		send("error", run.Error, 0)
		return
	}

	totalTests := len(cfg.Preset.PromptTokens) * cfg.Preset.Repetitions
	completedTests := 0

	var lastErr, hung error
tests:
	for _, promptTokens := range cfg.Preset.PromptTokens {
		for rep := 1; rep <= cfg.Preset.Repetitions; rep++ {
			if ctx.Err() != nil {
				run.Status = StatusFailed
				run.Error = "cancelled"
				send("error", "Cancelled", 0)
				return
			}

			completedTests++
			pct := 15 + (completedTests*70)/totalTests
			send("benchmark", fmt.Sprintf("API benchmark: %d prompt tokens, generating %d tokens (rep %d/%d)", promptTokens, cfg.Preset.GenTokens, rep, cfg.Preset.Repetitions), pct)

			// run.ID is unique per cell, so no two cells can send the
			// same prompt and hit each other's cache.
			result, err := r.runOneTest(ctx, cfg.RouterURL, cfg.RouterName, promptTokens, cfg.Preset.GenTokens, rep, cfg.Sampling, run.ID, promptOptions{
				Style:     cfg.Preset.PromptStyle,
				Reasoning: cfg.Reasoning,
				Loaded:    true,
				APIKey:    cfg.APIKey,
			})
			if err != nil {
				lastErr = err
				slog.Warn("benchmark test failed", "prompt_tokens", promptTokens, "rep", rep, "error", err)
				if errors.Is(err, errBenchStalled) || errors.Is(err, errBenchTimedOut) {
					// The server is still hung: the next request would
					// wait as long for it. The job restarts the router
					// for the next cell anyway.
					hung = err
					break tests
				}
				continue
			}
			slog.Info("benchmark result", "prompt_tokens", result.PromptTokens,
				"gen_tokens", result.GenTokens, "pp_tps", result.PromptTokPerSec,
				"tg_tps", result.GenTokPerSec)
			run.Results = append(run.Results, *result)
			// Save intermediate results
			r.store.Save(run)
		}
	}

	if hung != nil {
		// The results before the hang are kept, but the cell does not
		// count as measured: a setting that hangs the server is not one
		// to rank, and a few tests are not the cell's numbers. The text
		// names no count, so two hangs read as the same failure (see
		// writeOffTracker).
		fail(fmt.Sprintf("%v; the remaining tests were not run", hung))
		return
	}
	if len(run.Results) == 0 && lastErr != nil {
		fail(fmt.Sprintf("all tests failed: %v", lastErr))
		return
	}

	// Compute summary
	run.Summary = ComputeSummary(run.Results)
	run.Status = StatusCompleted
	send("done", "Benchmark complete", 100)
}

// ensureModelLoaded asks the router to load the model. The router starts
// the load and answers at once, so the model may still be loading when
// this returns; the warmup step after it retries until the model answers.
func (r *Runner) ensureModelLoaded(ctx context.Context, routerURL, modelName string) error {
	slog.Info("benchmark: loading model", "model", modelName, "url", routerURL)
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := routerclient.Load(ctx, routerURL, modelName); err != nil {
		return err
	}
	slog.Info("benchmark: model load started", "name", modelName)
	return nil
}

// unloadAllModels unloads every loaded model from the router and waits
// until all are confirmed unloaded before returning.
func (r *Runner) unloadAllModels(ctx context.Context, routerURL string) {
	loaded := listLoadedModels(ctx, routerURL)
	if len(loaded) == 0 {
		return
	}

	for _, name := range loaded {
		if err := routerclient.Unload(ctx, routerURL, name); err != nil {
			slog.Warn("benchmark: failed to unload model", "name", name, "error", err)
			continue
		}
		slog.Info("benchmark: unload requested", "model", name)
	}

	// Wait for all models to be confirmed unloaded (up to 30s). From
	// llama.cpp b13188 Unload returns once each process has exited, so
	// the first check finds none; older builds take the polling.
	for i := 0; i < 16; i++ {
		if i > 0 {
			time.Sleep(2 * time.Second)
		}
		remaining := listLoadedModels(ctx, routerURL)
		if len(remaining) == 0 {
			slog.Info("benchmark: all models unloaded")
			return
		}
		slog.Info("benchmark: waiting for models to unload", "remaining", len(remaining))
	}
	slog.Warn("benchmark: timeout waiting for all models to unload")
}

// listLoadedModels returns the IDs of models currently loaded in the router.
func listLoadedModels(ctx context.Context, routerURL string) []string {
	list, err := routerclient.List(ctx, routerURL)
	if err != nil {
		slog.Warn("benchmark: failed to list router models", "error", err)
		return nil
	}
	var loaded []string
	for _, m := range list {
		if m.IsLoaded() {
			loaded = append(loaded, m.ID)
		}
	}
	return loaded
}

// BenchPromptText is the deterministic prose passage the internal API
// benchmark repeats to fill prompts. Exported so the "About benchmarks"
// modal can disclose it verbatim.
const BenchPromptText = `The history of computing is a story of human ingenuity and the relentless pursuit of automation. From the earliest mechanical calculators of the 17th century to the modern silicon chips that power our world, each generation has built upon the discoveries of the last. Charles Babbage conceived of the Analytical Engine in the 1830s, a mechanical general-purpose computer that, had it been built, would have contained many features of modern computers. Ada Lovelace, working with Babbage, wrote what is often considered the first computer program. The 20th century brought electronic computing into reality. Alan Turing formalized the concept of computation itself, while engineers at the University of Pennsylvania built ENIAC, one of the first electronic general-purpose computers. The invention of the transistor at Bell Labs in 1947 revolutionized electronics, leading to smaller, faster, and more reliable computers. The integrated circuit, developed independently by Jack Kilby and Robert Noyce, made it possible to place thousands and eventually billions of transistors on a single chip. This exponential growth in computing power, described by Moore's Law, has driven decades of innovation. Personal computers brought computing to the masses in the 1980s, the internet connected them in the 1990s, and smartphones made computing truly ubiquitous in the 2000s. Today, artificial intelligence and machine learning represent the latest frontier, with large language models demonstrating remarkable capabilities in understanding and generating human language. These models, trained on vast amounts of text data, can engage in conversation, write code, analyze documents, and assist with creative tasks. The computational requirements for training and running these models have driven advances in GPU computing, distributed systems, and specialized hardware accelerators. `

// BenchPromptPrefixTemplate is the per-repetition prefix prepended to
// every internal prompt. The "%d" is filled with the repetition number,
// which varies the prompt across runs to defeat llama.cpp's prompt
// cache. Exposed so the About modal can show the actual template.
const BenchPromptPrefixTemplate = "This is benchmark repetition number %d. Please analyze the following text carefully and provide a detailed response.\n\n"

// BenchPromptCharsPerToken is the chars-per-token approximation used
// when sizing prompts to a target token count (English prose averages
// ~4 chars/token under most BPE tokenizers).
const BenchPromptCharsPerToken = 4

// PromptStyle selects the instruction wrapped around the benchmark
// passage. The two styles produce opposite generation workloads, and that
// is the point: an n-gram speculative method measures exactly baseline on
// PromptStyleAnalyze, which asks for new prose, and several times
// baseline on PromptStyleEcho, where generation is recall of text already
// in the context.
type PromptStyle string

const (
	// PromptStyleAnalyze asks the model to respond to the passage. It is
	// the zero value, so every preset that does not say otherwise keeps
	// the behaviour it has always had.
	PromptStyleAnalyze PromptStyle = ""
	PromptStyleEcho    PromptStyle = "echo"
	// PromptStyleCode asks the model to return an edited copy of a source
	// file. Most of the answer is the input again, which is the workload
	// speculative decoding pays off on, without the artificial certainty
	// of PromptStyleEcho: the model still has to decide what to change.
	// It is what autotune measures a coding use case with.
	PromptStyleCode PromptStyle = "code"
)

// BenchPromptEchoPrefixTemplate asks the model to reproduce the passage
// rather than respond to it. Exposed so the About modal can show the
// actual template, the same as the analysis prefix.
const BenchPromptEchoPrefixTemplate = "This is benchmark repetition number %d. Reproduce the following text exactly, character for character, with no commentary and no introduction.\n\n"

// ReasoningControl describes how to turn a model's thinking mode off, in
// whichever way that model exposes. Detected from the chat template
// (models.ReasoningCapability) and carried through ModelInfo.
type ReasoningControl struct {
	Toggle string   // one of the models.ReasoningToggle* constants
	Kwarg  string   // kwarg key when Toggle is chat_template_kwargs
	Levels []string // reasoning_effort values the template accepts, lowest first
}

// applyThinkingOff adds whatever the model needs to skip its reasoning
// pass. It is used for the recall workload and nothing else.
//
// Without it a reasoning model spends the whole generation budget
// deliberating about how to reproduce the passage — novel prose, which is
// the opposite of what internal-echo is for. The measured symptom is an
// echo preset that reads almost exactly like the analysis preset, because
// that is what it is running.
func (rc ReasoningControl) applyThinkingOff(payload map[string]any) {
	models.ApplyThinkingOff(rc.Toggle, rc.Kwarg, rc.Levels, payload)
}

// promptOptions bundle what the prompt and the request need beyond the
// sizing arguments, so the two travel together and cannot disagree.
type promptOptions struct {
	Style     PromptStyle
	Reasoning ReasoningControl
	// Loaded says the model has answered a request already (the warmup),
	// so a reply that does not start counts as a stall. The warmup itself
	// may wait for the model to load before the reply starts.
	Loaded bool
	// APIKey is sent as a bearer token when set (instance cells, which
	// go through the toolchest's /v1 API).
	APIKey string
}

// promptPrefix returns the per-repetition prefix for a style.
func promptPrefix(style PromptStyle, repetition int) string {
	switch style {
	case PromptStyleEcho:
		return fmt.Sprintf(BenchPromptEchoPrefixTemplate, repetition)
	case PromptStyleCode:
		return codePrefix(repetition)
	}
	return fmt.Sprintf(BenchPromptPrefixTemplate, repetition)
}

// buildPrompt constructs a prompt of approximately the target token count
// by repeating the benchmark text. The repetition parameter varies the
// prompt to defeat llama.cpp's prompt cache.
// buildPrompt constructs a prompt of approximately the target token
// count. The prefix carries both a repetition number and a per-run
// nonce.
//
// The nonce matters as much as the repetition. Varying only by
// repetition defeats the prompt cache within a run, but two cells of the
// same job that share a model and preset send byte-identical prompts —
// and when the router is not restarted between them (a sampling sweep
// never restarts, and config sweeps reuse the router across presets),
// llama.cpp serves the second from cache. The observed symptom is
// prompt_n collapsing from 213 to 4 and prompt-processing throughput
// reported as ~90 t/s instead of ~1380: a meaningless number presented
// as a measurement.
func buildPromptFor(nonce string, targetTokens int, repetition int, style PromptStyle) string {
	targetChars := targetTokens * BenchPromptCharsPerToken
	var b strings.Builder
	// Everything that distinguishes this request goes first, before the
	// shared boilerplate, so two prompts diverge within the first few
	// tokens and llama.cpp can cache almost nothing between them.
	//
	// Size matters as much as the nonce. Prompts of different sizes were
	// otherwise identical up to the shorter one's length, so the common
	// prefix was cached and every size after the first reported only the
	// tokens beyond it: a preset sweeping 8192/16384/32768/65536 produced
	// prompt_n of 6309/6795/13070/25630, which sum to the real sizes, and
	// its throughput figures measured incremental prefill at increasing
	// depth rather than the full prefill each row claimed.
	// The style belongs on this line too: both prefixes below open with
	// "This is benchmark repetition number N", so two prompts that differ
	// only in style would otherwise share their first ~80 characters. It
	// is appended only when non-default, so an analysis prompt stays
	// byte-identical to what every existing preset has always sent.
	styleMark := ""
	if style != PromptStyleAnalyze {
		styleMark = ", style " + string(style)
	}
	b.WriteString(fmt.Sprintf("Benchmark %s, target %d tokens, repetition %d%s.\n\n",
		nonce, targetTokens, repetition, styleMark))
	b.WriteString(promptPrefix(style, repetition))
	body := BenchPromptText
	if style == PromptStyleCode {
		// Each repetition edits a different file (see benchCodeFiles).
		body = codeText(repetition)
	}
	for i := 0; b.Len() < targetChars; i++ {
		if style == PromptStyleCode && i > 0 {
			// A second copy is a second file rather than the same one
			// twice, so the edit stays unambiguous.
			b.WriteString(fmt.Sprintf("\n\nAnd this file, %s_v%d.py:\n\n", codeFileFor(repetition).Name, i+1))
		}
		b.WriteString(body)
	}
	text := b.String()
	if len(text) > targetChars {
		text = text[:targetChars]
	}
	return text
}

// buildPrompt is the nonce-free form, kept for callers that don't need
// cache isolation (warmup).
func buildPrompt(targetTokens int, repetition int) string {
	return buildPromptFor("", targetTokens, repetition, PromptStyleAnalyze)
}

// speechCheckInput is the line a speech-only load check speaks. It stays
// short: the check only needs the model to answer, and a long line makes
// a long recording. Voice, language and speed stay out. A model that
// cannot change its pace answers 400 for any speed other than 1, and a
// model that does not use a field can reject it.
const speechCheckInput = "Hello."

// sendSpeech posts one short /v1/audio/speech request. Success is a
// non-empty audio body. The endpoint does not return chat timings, so
// the caller records no tokens per second.
func (r *Runner) sendSpeech(ctx context.Context, routerURL, model, apiKey string) error {
	payload, err := json.Marshal(map[string]string{
		"model": model,
		"input": speechCheckInput,
	})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeoutCause(ctx, benchRequestTimeout,
		fmt.Errorf("%w (%s)", errBenchTimedOut, benchRequestTimeout))
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, routerURL+"/v1/audio/speech", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return benchRequestErr(ctx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("HTTP %d: %s", resp.StatusCode, routerclient.ErrorSnippet(body))
	}
	n, err := io.Copy(io.Discard, resp.Body)
	if err != nil {
		return benchRequestErr(ctx, err)
	}
	if n == 0 {
		return errors.New("speech response was empty")
	}
	return nil
}

// runSpeechChecks asks the model to speak once per repetition. Prompt
// sizes are ignored: a speech answer is audio, so sweeping prompt length
// would not produce a tokens-per-second figure, and the autoconfigure
// load check only needs one successful answer. Results stay empty on
// purpose, rather than recording zeros as if they were a measurement.
func (r *Runner) runSpeechChecks(ctx context.Context, cfg RunConfig, run *BenchmarkRun, send func(stage, detail string, pct int), fail func(headline string)) {
	reps := cfg.Preset.Repetitions
	var lastErr, hung error
	succeeded := 0
	for rep := 1; rep <= reps; rep++ {
		if ctx.Err() != nil {
			run.Status = StatusFailed
			run.Error = "cancelled"
			send("error", "Cancelled", 0)
			return
		}
		pct := 15 + (rep*70)/reps
		send("benchmark", fmt.Sprintf("Speech check (rep %d/%d)", rep, reps), pct)
		err := r.sendSpeech(ctx, cfg.RouterURL, cfg.RouterName, cfg.APIKey)
		if err != nil {
			lastErr = err
			slog.Warn("benchmark speech check failed", "rep", rep, "error", err)
			if errors.Is(err, errBenchStalled) || errors.Is(err, errBenchTimedOut) {
				hung = err
				break
			}
			continue
		}
		succeeded++
	}
	if hung != nil {
		fail(fmt.Sprintf("%v; the remaining tests were not run", hung))
		return
	}
	if succeeded == 0 && lastErr != nil {
		fail(fmt.Sprintf("all tests failed: %v", lastErr))
		return
	}
	run.Status = StatusCompleted
	send("done", "Speech check complete", 100)
}

// sendCompletion sends a chat completion and returns the timings.
func (r *Runner) sendCompletion(ctx context.Context, routerURL, model string, promptTokens, genTokens int, apiKey string) error {
	// Warmup only needs the model resident; sampling settings are
	// irrelevant to that and are left at server defaults.
	_, err := r.sendCompletionWithTimings(ctx, routerURL, model, promptTokens, genTokens, 0, SamplingParams{}, "", promptOptions{APIKey: apiKey})
	return err
}

// timingsResponse is the shape of llama.cpp's timings in the response.
type timingsResponse struct {
	PromptN         int     `json:"prompt_n"`
	CacheN          int     `json:"cache_n"`
	PromptMs        float64 `json:"prompt_ms"`
	PromptPerSec    float64 `json:"prompt_per_second"`
	PredictedN      int     `json:"predicted_n"`
	PredictedMs     float64 `json:"predicted_ms"`
	PredictedPerSec float64 `json:"predicted_per_second"`
	// fromStream is set when the server sent no timings and streamClock
	// measured these.
	fromStream bool
}

// benchRequestTimeout caps one benchmark request from start to end.
var benchRequestTimeout = 10 * time.Minute

// errBenchTimedOut ends a request that took longer than
// benchRequestTimeout.
var errBenchTimedOut = errors.New("the request took longer than the time limit")

// benchStallTimeout is how long a streamed benchmark request may go
// without a word from llama-server before it counts as hung. The server
// streams one message per batch of prompt it reads and one per token it
// writes, so this only has to cover one batch on the slowest machine.
// Without it a server that hangs mid-request holds the cell for the
// whole of benchRequestTimeout, once per repetition. The timer starts
// when the request is sent if the model is loaded, and when the reply
// starts otherwise: a server can hang before it sends anything.
var benchStallTimeout = 3 * time.Minute

// errBenchStalled ends a request that stopped making progress.
var errBenchStalled = errors.New("the server stopped responding in the middle of the request")

func (r *Runner) sendCompletionWithTimings(ctx context.Context, routerURL, model string, promptTokens, genTokens, repetition int, sampling SamplingParams, nonce string, opts promptOptions) (*timingsResponse, error) {
	prompt := buildPromptFor(nonce, promptTokens, repetition, opts.Style)
	reqPayload := map[string]any{
		"model":      model,
		"max_tokens": genTokens,
		// Streamed so a request that stops making progress is seen at
		// once (benchStallTimeout). return_progress makes the server
		// report while it reads the prompt too, which is otherwise
		// silent. The timings come in the last message.
		"stream":          true,
		"return_progress": true,
		"messages": []map[string]string{
			{"role": "user", "content": prompt},
		},
	}
	if opts.Style == PromptStyleEcho || opts.Style == PromptStyleCode {
		// Recall only works if the model actually reproduces the passage
		// rather than reasoning about how to; the same goes for an edit,
		// where a reasoning pass would spend the generation budget
		// planning the change instead of writing the file.
		opts.Reasoning.applyThinkingOff(reqPayload)
	}
	sampling.applyTo(reqPayload)
	reqBody, _ := json.Marshal(reqPayload)

	ctx, cancel := context.WithTimeoutCause(ctx, benchRequestTimeout,
		fmt.Errorf("%w (%s)", errBenchTimedOut, benchRequestTimeout))
	defer cancel()
	ctx, stall := context.WithCancelCause(ctx)
	defer stall(nil)
	wait := benchStallTimeout
	idle := time.AfterFunc(wait, func() {
		stall(fmt.Errorf("%w (no progress for %s)", errBenchStalled, wait))
	})
	defer idle.Stop()
	if !opts.Loaded {
		// The timer starts when the reply starts (below).
		idle.Stop()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, routerURL+"/v1/chat/completions", bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if opts.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+opts.APIKey)
	}

	sent := time.Now()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, benchRequestErr(ctx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, routerclient.ErrorSnippet(body))
	}

	var timings *timingsResponse
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		// The server sends its headers once the request has a slot, so
		// for a model that may still be loading the stall timer starts
		// here: waiting for a load is not a stall.
		idle.Reset(wait)
		timings, err = readStreamTimings(resp.Body, sent, func() { idle.Reset(wait) })
		if err == nil && timings == nil {
			// The headers went out, so the request had started: a reply
			// that stops short of its last message was cut off.
			err = errors.New("the reply ended before it was finished; the server probably crashed (its log on the Server page says why)")
		}
	} else {
		// A server that answers in one piece despite the stream request.
		// It sends nothing until the end, so silence is no stall.
		idle.Stop()
		timings, err = readTimings(resp.Body)
	}
	if err != nil {
		return nil, benchRequestErr(ctx, err)
	}
	if timings == nil || timings.PredictedN == 0 {
		return nil, errors.New("no timings in response")
	}
	return timings, nil
}

// benchRequestErr names why a request was cut off when it was: a stall
// or the overall timeout reads better than "context canceled".
func benchRequestErr(ctx context.Context, err error) error {
	if cause := context.Cause(ctx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	return err
}

// streamChunk is the part of a streamed chat message the benchmark reads.
type streamChunk struct {
	Choices []streamChoice   `json:"choices"`
	Usage   *streamUsage     `json:"usage"`
	Timings *timingsResponse `json:"timings"`
	Error   *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// streamChoice is the text that a streamed message adds.
type streamChoice struct {
	Delta struct {
		Content   string `json:"content"`
		Reasoning string `json:"reasoning_content"`
	} `json:"delta"`
}

// hasText reports whether the message carries a part of the answer or of the
// thinking before it.
func (c streamChunk) hasText() bool {
	for _, choice := range c.Choices {
		if choice.Delta.Content != "" || choice.Delta.Reasoning != "" {
			return true
		}
	}
	return false
}

// readStreamTimings reads a streamed chat completion to the end and
// returns the timings in its last message. A server that sends the token
// counts but no timings, as Strata does when its engine reports none, is
// measured from sent, the time of the request. progress is called for every
// line the server sends.
func readStreamTimings(body io.Reader, sent time.Time, progress func()) (*timingsResponse, error) {
	var timings *timingsResponse
	clock := streamClock{sent: sent}
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		progress()
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		data = strings.TrimSpace(data)
		if !ok || data == "" || data == "[DONE]" {
			continue
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return nil, fmt.Errorf("parse response: %w", err)
		}
		if chunk.Error != nil {
			return nil, fmt.Errorf("the server reported an error: %s", chunk.Error.Message)
		}
		if chunk.Timings != nil {
			timings = chunk.Timings
		}
		clock.see(chunk, time.Now())
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if timings == nil {
		timings = clock.timings()
	}
	return timings, nil
}

// readTimings reads the timings from a chat completion sent in one piece.
func readTimings(body io.Reader) (*timingsResponse, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	var result struct {
		Timings timingsResponse `json:"timings"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("parse response: %w", err)
	}
	return &result.Timings, nil
}

// runOneTest runs a single benchmark test point.
func (r *Runner) runOneTest(ctx context.Context, routerURL, model string, promptTokens, genTokens, rep int, sampling SamplingParams, nonce string, opts promptOptions) (*BenchmarkResult, error) {
	timings, err := r.sendCompletionWithTimings(ctx, routerURL, model, promptTokens, genTokens, rep, sampling, nonce, opts)
	if err != nil {
		return nil, err
	}

	return &BenchmarkResult{
		PromptTokens:    timings.PromptN,
		CachedTokens:    timings.CacheN,
		GenTokens:       timings.PredictedN,
		Repetition:      rep,
		PromptTokPerSec: timings.PromptPerSec,
		GenTokPerSec:    timings.PredictedPerSec,
		TTFTMs:          timings.PromptMs,
		TotalMs:         timings.PromptMs + timings.PredictedMs,
		FromStream:      timings.fromStream,
	}, nil
}
