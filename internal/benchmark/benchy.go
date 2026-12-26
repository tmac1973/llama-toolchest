package benchmark

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// LlamaBenchyMetric is the upstream metric shape: mean, std, and the raw
// per-run values that produced them. Pointer fields on LlamaBenchyResult
// because every metric is nullable in the upstream schema.
type LlamaBenchyMetric struct {
	Mean   float64   `json:"mean"`
	Std    float64   `json:"std"`
	Values []float64 `json:"values,omitempty"`
}

// LlamaBenchyResult is one entry in BenchmarkReport.benchmarks — a single
// (concurrency × prompt_size × response_size × depth) test point.
//
// Schema source: github.com/eugr/llama-benchy → schemas/benchmark_report_schema.json
type LlamaBenchyResult struct {
	Concurrency           int  `json:"concurrency"`
	ContextSize           int  `json:"context_size"`
	PromptSize            int  `json:"prompt_size"`
	ResponseSize          int  `json:"response_size"`
	IsContextPrefillPhase bool `json:"is_context_prefill_phase"`

	PPThroughput      *LlamaBenchyMetric `json:"pp_throughput,omitempty"`
	PPReqThroughput   *LlamaBenchyMetric `json:"pp_req_throughput,omitempty"`
	TGThroughput      *LlamaBenchyMetric `json:"tg_throughput,omitempty"`
	TGReqThroughput   *LlamaBenchyMetric `json:"tg_req_throughput,omitempty"`
	PeakThroughput    *LlamaBenchyMetric `json:"peak_throughput,omitempty"`
	PeakReqThroughput *LlamaBenchyMetric `json:"peak_req_throughput,omitempty"`
	TTFR              *LlamaBenchyMetric `json:"ttfr,omitempty"`
	EstPPT            *LlamaBenchyMetric `json:"est_ppt,omitempty"`
	E2ETTFT           *LlamaBenchyMetric `json:"e2e_ttft,omitempty"`
}

// LlamaBenchyReport is the top-level JSON object llama-benchy writes when
// invoked with --format json --save-result.
type LlamaBenchyReport struct {
	Version              string              `json:"version"`
	Timestamp            string              `json:"timestamp"`
	LatencyMode          string              `json:"latency_mode"`
	LatencyMs            float64             `json:"latency_ms"`
	Model                string              `json:"model"`
	PrefixCachingEnabled bool                `json:"prefix_caching_enabled"`
	MaxConcurrency       int                 `json:"max_concurrency"`
	Benchmarks           []LlamaBenchyResult `json:"benchmarks"`
}

// BenchyConfig captures the parameters needed to invoke llama-benchy.
type BenchyConfig struct {
	BaseURL         string
	APIKey          string
	ServedModelName string
	Tokenizer       string
	PromptSizes     []int
	GenSizes        []int
	Runs            int
	Concurrency     []int
	// EarlyReply is set for a server that sends an empty message before it
	// reads the prompt (dropEarlyReply).
	EarlyReply     bool
	SaveResultPath string

	// HFToken is forwarded as the HF_TOKEN env var to lift the
	// anonymous-request rate limit on huggingface.co. llama-benchy fetches
	// the tokenizer (via transformers/AutoTokenizer) on every invocation;
	// without a token, repeated runs hit HTTP 429s, the gpt2 fallback
	// silently fires, and prompts.py crashes with ZeroDivisionError when
	// the corpus comes back empty. Carried via env (not args) so it never
	// lands in the disclosed command string.
	HFToken string

	// HFHome is forwarded as the HF_HOME env var so the tokenizer cache
	// persists across benchmark runs instead of being downloaded into a
	// fresh tempdir each invocation. Empty leaves the default
	// (~/.cache/huggingface) untouched.
	HFHome string
}

// BuildBenchyArgs returns the argument vector passed to `uvx`. Pure
// function so the disclosure modal can render the same string the runner
// will execute.
//
// `--with sentencepiece tiktoken` pulls in the tokenizer backends needed
// for the common HF tokenizer formats (SentencePiece for LLaMA / Mistral /
// DeepSeek-distill, tiktoken for OpenAI-style). Without these llama-benchy
// silently falls back to GPT-2 and prompt-size accounting drifts.
func BuildBenchyArgs(c BenchyConfig) []string {
	args := []string{
		"--with", "sentencepiece",
		"--with", "tiktoken",
		"llama-benchy",
		"--base-url", c.BaseURL,
		"--api-key", c.APIKey,
		"--model", c.ServedModelName,
	}
	if c.Tokenizer != "" {
		args = append(args, "--tokenizer", c.Tokenizer)
	}
	// Each list goes after one flag: llama-benchy reads "--pp 512 2048"
	// as two sizes, but of "--pp 512 --pp 2048" it keeps only the last.
	args = appendIntList(args, "--pp", c.PromptSizes)
	args = appendIntList(args, "--tg", c.GenSizes)
	if c.Runs > 0 {
		args = append(args, "--runs", strconv.Itoa(c.Runs))
	}
	args = appendIntList(args, "--concurrency", c.Concurrency)
	args = append(args, "--format", "json", "--save-result", c.SaveResultPath)
	return args
}

// appendIntList adds flag followed by every value, or nothing for none.
func appendIntList(args []string, flag string, values []int) []string {
	if len(values) == 0 {
		return args
	}
	args = append(args, flag)
	for _, v := range values {
		args = append(args, strconv.Itoa(v))
	}
	return args
}

// FormatBenchyCommand returns a shell-quoted, single-line representation
// of the command for disclosure to the user. It is logged and stored with
// the run, so a real API key is masked; the "EMPTY" placeholder llama-benchy
// needs when the router has no key is shown as is.
func FormatBenchyCommand(c BenchyConfig) string {
	if c.APIKey != "" && c.APIKey != "EMPTY" {
		c.APIKey = "HIDDEN"
	}
	var b strings.Builder
	b.WriteString("uvx")
	for _, a := range BuildBenchyArgs(c) {
		b.WriteByte(' ')
		b.WriteString(shellQuote(a))
	}
	return b.String()
}

// shellQuote quotes a for a POSIX shell. Plain values (letters, digits and
// -_./:=,+@%) are left bare so the command stays readable, as is a
// {placeholder}. Anything else goes in single quotes, inside which the
// shell expands nothing ($, backticks, ;, |, *, ~ and tabs all stay
// literal). A single quote inside the value closes the quoting, adds an
// escaped quote and reopens it. An empty value becomes a quoted empty
// string, so it stays an argument rather than vanishing.
func shellQuote(a string) string {
	plain := a != ""
	for _, r := range a {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			strings.ContainsRune("-_./:=,+@%{}", r)) {
			plain = false
			break
		}
	}
	// "{a,b}" is brace expansion in bash; a placeholder has no comma.
	if plain && !(strings.ContainsRune(a, '{') && strings.ContainsRune(a, ',')) {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}

// summarizeBenchy folds llama-benchy results into the BenchmarkSummary
// shape the existing list view uses. Picks the concurrency=1 result if
// available (most directly comparable to internal API runs), otherwise
// the first result.
func summarizeBenchy(results []LlamaBenchyResult) *BenchmarkSummary {
	if len(results) == 0 {
		return nil
	}
	pick := results[0]
	for _, r := range results {
		if r.Concurrency == 1 {
			pick = r
			break
		}
	}
	s := &BenchmarkSummary{}
	if pick.PPThroughput != nil {
		s.AvgPromptTokPerSec = pick.PPThroughput.Mean
	}
	if pick.TGThroughput != nil {
		s.AvgGenTokPerSec = pick.TGThroughput.Mean
		s.MinGenTokPerSec = pick.TGThroughput.Mean
		s.MaxGenTokPerSec = pick.TGThroughput.Mean
		for _, v := range pick.TGThroughput.Values {
			if v < s.MinGenTokPerSec {
				s.MinGenTokPerSec = v
			}
			if v > s.MaxGenTokPerSec {
				s.MaxGenTokPerSec = v
			}
		}
	}
	if pick.E2ETTFT != nil {
		s.AvgTTFTMs = pick.E2ETTFT.Mean
	} else if pick.TTFR != nil {
		s.AvgTTFTMs = pick.TTFR.Mean
	}
	// With several numbers of requests at once, the best total speed and
	// the number it was reached at: what an engine built for many users
	// is measured by.
	levels := map[int]bool{}
	for _, r := range results {
		levels[r.Concurrency] = true
	}
	if len(levels) > 1 {
		for _, r := range results {
			if r.TGThroughput != nil && r.TGThroughput.Mean > s.PeakGenTokPerSec {
				s.PeakGenTokPerSec = r.TGThroughput.Mean
				s.PeakConcurrency = r.Concurrency
			}
		}
	}
	return s
}

// maxBenchyStderr is how much of llama-benchy's error output is kept in
// a failed run's error, which is stored with the run and shown in the UI.
const maxBenchyStderr = 4096

// benchyStderr prepares llama-benchy's error output for a failed run's
// error message. The process runs with HF_TOKEN and the API key, and a
// debug or HTTP trace can print them, so known secrets are replaced with
// HIDDEN. Only the end is kept: a Python failure prints its cause last.
func benchyStderr(stderr string, secrets ...string) string {
	for _, sec := range secrets {
		if sec != "" && sec != "EMPTY" {
			stderr = strings.ReplaceAll(stderr, sec, "HIDDEN")
		}
	}
	if len(stderr) <= maxBenchyStderr {
		return stderr
	}
	cut := len(stderr) - maxBenchyStderr
	for cut < len(stderr) && !utf8.RuneStart(stderr[cut]) {
		cut++
	}
	return fmt.Sprintf("(%d earlier bytes left out) …%s", cut, stderr[cut:])
}

// runLlamaBenchy executes uvx llama-benchy and returns the parsed report.
// The command string we ran is returned alongside the results so callers
// can store it on the BenchmarkRun for disclosure.
func runLlamaBenchy(ctx context.Context, c BenchyConfig) ([]LlamaBenchyResult, string, error) {
	if _, err := exec.LookPath("uvx"); err != nil {
		return nil, "", errors.New("uvx not found on PATH — install uv (https://astral.sh/uv) and re-try")
	}

	if c.SaveResultPath == "" {
		f, err := os.CreateTemp("", "llama-benchy-*.json")
		if err != nil {
			return nil, "", fmt.Errorf("create result tempfile: %w", err)
		}
		c.SaveResultPath = f.Name()
		f.Close()
	}
	defer os.Remove(c.SaveResultPath)

	args := BuildBenchyArgs(c)
	cmdStr := FormatBenchyCommand(c)
	slog.Info("running llama-benchy", "command", cmdStr)

	// llama-benchy can take many minutes for big prompt sizes; rely on
	// the parent context for cancellation rather than imposing our own
	// timeout.
	cmd := exec.CommandContext(ctx, "uvx", args...)
	if c.HFToken != "" || c.HFHome != "" {
		env := os.Environ()
		if c.HFToken != "" {
			env = append(env, "HF_TOKEN="+c.HFToken)
		}
		if c.HFHome != "" {
			if err := os.MkdirAll(c.HFHome, 0o755); err != nil {
				return nil, cmdStr, fmt.Errorf("create HF_HOME dir %q: %w", c.HFHome, err)
			}
			env = append(env, "HF_HOME="+c.HFHome)
		}
		cmd.Env = env
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	start := time.Now()
	if err := cmd.Run(); err != nil {
		return nil, cmdStr, fmt.Errorf("llama-benchy exited with %w\nstderr: %s", err,
			benchyStderr(stderr.String(), c.HFToken, c.APIKey))
	}
	slog.Info("llama-benchy finished", "duration", time.Since(start))

	data, err := os.ReadFile(c.SaveResultPath)
	if err != nil {
		return nil, cmdStr, fmt.Errorf("read benchy result: %w", err)
	}
	var report LlamaBenchyReport
	if err := json.Unmarshal(data, &report); err != nil {
		return nil, cmdStr, fmt.Errorf("parse benchy result: %w", err)
	}
	if len(report.Benchmarks) == 0 {
		return nil, cmdStr, errors.New("llama-benchy produced no benchmark results")
	}
	if c.EarlyReply {
		dropEarlyReply(report.Benchmarks, report.LatencyMs)
	}
	return report.Benchmarks, cmdStr, nil
}

// dropEarlyReply corrects the results of a server that sends an empty
// message before it reads the prompt, as Basalt does. llama-benchy takes
// the first message as the end of the prompt, so for one request at a time
// it gave 888,035 tokens per second for a prompt of 469 tokens. The prompt
// speed is worked out again from the first token, as llama-benchy itself
// does for several requests at once. The other values that time the first
// message are dropped.
func dropEarlyReply(results []LlamaBenchyResult, latencyMs float64) {
	for i := range results {
		r := &results[i]
		if r.Concurrency == 1 {
			r.PPThroughput = promptSpeedToFirstToken(*r, latencyMs)
			r.PPReqThroughput = r.PPThroughput
		} else {
			r.PPReqThroughput = nil
		}
		r.TTFR, r.EstPPT = nil, nil
	}
}

// promptSpeedToFirstToken is the prompt speed of each run of r, one request
// at a time, up to its first token. nil when no run has one.
func promptSpeedToFirstToken(r LlamaBenchyResult, latencyMs float64) *LlamaBenchyMetric {
	if r.E2ETTFT == nil {
		return nil
	}
	// The result does not say how many tokens the server counted, but its
	// speed times its time does. A run whose first message came within the
	// latency has no speed.
	tokens := float64(r.PromptSize)
	if r.PPThroughput != nil && r.EstPPT != nil && len(r.PPThroughput.Values) > 0 {
		for _, ms := range r.EstPPT.Values {
			if ms > 0 {
				tokens = r.PPThroughput.Values[0] * ms / 1000
				break
			}
		}
	}
	var speeds []float64
	for _, ms := range r.E2ETTFT.Values {
		if ms > latencyMs {
			speeds = append(speeds, tokens/(ms-latencyMs)*1000)
		}
	}
	if len(speeds) == 0 {
		return nil
	}
	mean, std := meanStd(speeds)
	return &LlamaBenchyMetric{Mean: mean, Std: std, Values: speeds}
}
