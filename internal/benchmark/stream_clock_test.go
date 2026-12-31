package benchmark

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamClock(t *testing.T) {
	sent := time.Unix(1000, 0)
	at := func(ms int) time.Time { return sent.Add(time.Duration(ms) * time.Millisecond) }
	text := func(content, reasoning string) (c streamChunk) {
		c.Choices = make([]streamChoice, 1)
		c.Choices[0].Delta.Content, c.Choices[0].Delta.Reasoning = content, reasoning
		return c
	}
	end := streamChunk{Usage: &streamUsage{PromptTokens: 1000, CompletionTokens: 101}}
	end.Usage.PromptDetails.CachedTokens = 200

	clock := streamClock{sent: sent}
	clock.see(text("", ""), at(5)) // the role alone, before the prompt is read
	clock.see(text("", "Hm"), at(400))
	clock.see(text("Yes", ""), at(900))
	clock.see(text("!", ""), at(2400))
	clock.see(end, at(5000))
	want := timingsResponse{PromptN: 800, CacheN: 200, PromptMs: 400, PromptPerSec: 2000, PredictedN: 101, PredictedMs: 2000, PredictedPerSec: 50, fromStream: true}
	if got := clock.timings(); got == nil || *got != want {
		t.Errorf("timings = %+v, want %+v", got, want)
	}

	// One part of text has no time between tokens.
	clock = streamClock{sent: sent}
	clock.see(text("Yes", ""), at(400))
	clock.see(end, at(500))
	if got := clock.timings(); got == nil || got.PredictedPerSec != 0 || got.PromptPerSec != 2000 {
		t.Errorf("one part: %+v", got)
	}

	// Without the counts or without text, the answer was cut off.
	for name, chunk := range map[string]streamChunk{"no counts": text("Yes", ""), "no text": end} {
		clock = streamClock{sent: sent}
		clock.see(chunk, at(400))
		if got := clock.timings(); got != nil {
			t.Errorf("%s: %+v, want none", name, got)
		}
	}
}

// An answer with the token counts and no timings is measured, and the result
// says so. The server's own timings always win.
func TestAnswerWithoutTimingsIsMeasured(t *testing.T) {
	const own = `,"timings":{"prompt_n":70,"prompt_ms":10,"prompt_per_second":7000,"predicted_n":16,"predicted_per_second":120}`
	timings := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, part := range []string{`{"role":"assistant","content":""}`, `{"content":"a"}`, `{"content":"b"}`} {
			fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":%s}]}\n\n", part)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
		io.WriteString(w, `data: {"choices":[{"delta":{},"finish_reason":"length"}],"usage":{"prompt_tokens":70,"completion_tokens":16}`+timings+"}\n\ndata: [DONE]\n\n")
	}))
	t.Cleanup(srv.Close)
	ask := func() *BenchmarkResult {
		t.Helper()
		got, err := (&Runner{}).runOneTest(context.Background(), srv.URL, "m", 64, 16, 1, SamplingParams{}, "", promptOptions{Loaded: true})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	got := ask()
	if !got.FromStream || got.PromptTokens != 70 || got.GenTokens != 16 || got.TTFTMs <= 0 || got.PromptTokPerSec <= 0 || got.GenTokPerSec <= 0 {
		t.Errorf("measured = %+v", got)
	}
	if !(BenchmarkRun{Results: []BenchmarkResult{{}, *got}}).MeasuredFromStream() {
		t.Error("the run does not say that a result was measured")
	}
	timings = own
	if got := ask(); got.FromStream || got.GenTokPerSec != 120 || got.PromptTokPerSec != 7000 {
		t.Errorf("with the server's timings = %+v", got)
	}
}

// A stream that stops after some text is still a broken answer.
func TestCutOffAnswerIsNotMeasured(t *testing.T) {
	body := "data: {\"choices\":[{\"delta\":{\"content\":\"a\"}}]}\n\n"
	if got, err := readStreamTimings(strings.NewReader(body), time.Now(), func() {}); got != nil || err != nil {
		t.Errorf("timings = %+v, %v; want none", got, err)
	}
}
