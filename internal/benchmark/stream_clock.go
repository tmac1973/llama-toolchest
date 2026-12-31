package benchmark

import "time"

// streamClock measures a streamed answer from the outside, for a server
// that sends the token counts but not its own timings. The time to the
// first text includes the way through the toolchest's /v1 API, so the
// speeds are a little lower than an engine's own.
type streamClock struct {
	// sent is when the request went out; first and last are when the first
	// and the last part of the text came.
	sent, first, last time.Time
	usage             *streamUsage
}

// streamUsage is the token counts at the end of a stream.
type streamUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	PromptDetails    struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (c *streamClock) see(chunk streamChunk, now time.Time) {
	if chunk.hasText() {
		if c.first.IsZero() {
			c.first = now
		}
		c.last = now
	}
	if chunk.Usage != nil {
		c.usage = chunk.Usage
	}
}

// timings are the speeds as measured, in the form that llama.cpp sends. nil
// when there was no text, or no token counts: the answer was cut off.
func (c *streamClock) timings() *timingsResponse {
	if c.usage == nil || c.first.IsZero() {
		return nil
	}
	t := &timingsResponse{
		PromptN:     max(0, c.usage.PromptTokens-c.usage.PromptDetails.CachedTokens),
		CacheN:      c.usage.PromptDetails.CachedTokens,
		PromptMs:    millis(c.first.Sub(c.sent)),
		PredictedN:  c.usage.CompletionTokens,
		PredictedMs: millis(c.last.Sub(c.first)),
		fromStream:  true,
	}
	t.PromptPerSec = perSecond(t.PromptN, t.PromptMs)
	// The first token is part of the time before.
	t.PredictedPerSec = perSecond(t.PredictedN-1, t.PredictedMs)
	return t
}

func millis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func perSecond(tokens int, ms float64) float64 {
	if tokens <= 0 || ms <= 0 {
		return 0
	}
	return float64(tokens) / ms * 1000
}
