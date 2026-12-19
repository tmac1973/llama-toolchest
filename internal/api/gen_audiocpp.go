package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// audioCppTake is one sound to make on an audiocpp instance.
type audioCppTake struct {
	Text     string
	Negative string
	Seconds  float64
	Seed     int64
	// Steps and Guidance are left to the model's defaults when zero and
	// nil.
	Steps    int
	Guidance *float64
}

// audioCppTakeBody is the /v1/tasks/run body for a take of the set's
// model. audiocpp_server reads every option as a string. The length is
// the one the model is asked for (RequestSeconds), which for Stable Audio
// 3 is the next whole second; the caller cuts the clip back.
func audioCppTakeBody(setID string, m generation.AudioCppModel, t audioCppTake) map[string]any {
	opts := map[string]string{
		"duration_sec": strconv.FormatFloat(m.RequestSeconds(t.Seconds), 'f', -1, 64),
		"seed":         strconv.FormatInt(t.Seed, 10),
	}
	if t.Negative != "" {
		opts["negative_prompt"] = t.Negative
	}
	if t.Steps > 0 && m.StepsOption != "" {
		opts[m.StepsOption] = strconv.Itoa(t.Steps)
	}
	if t.Guidance != nil {
		opts["guidance_scale"] = strconv.FormatFloat(*t.Guidance, 'f', -1, 64)
	}
	return map[string]any{"model": setID, "request": map[string]any{"text": t.Text, "options": opts}}
}

// runAudioCppTake posts one take to an audiocpp instance and returns the
// WAV it made. An {"error": {"message": …}} answer becomes the error. A
// cancelled ctx drops the request; audiocpp_server has no way to stop a
// take, so it finishes the take on its own and nobody reads it.
func runAudioCppTake(ctx context.Context, base, setID string, m generation.AudioCppModel, t audioCppTake) ([]byte, error) {
	raw, err := json.Marshal(audioCppTakeBody(setID, m, t))
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/v1/tasks/run", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := genHTTPClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Audio string `json:"audio"`
		Error *struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return nil, fmt.Errorf("audiocpp_server answered HTTP %d with no JSON: %.200s", resp.StatusCode, out)
	}
	if answer.Error != nil {
		return nil, fmt.Errorf("audiocpp_server: %s", answer.Error.Message)
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("audiocpp_server answered HTTP %d: %.200s", resp.StatusCode, out)
	}
	if answer.Audio == "" {
		return nil, errors.New("audiocpp_server returned no audio")
	}
	wav, err := base64.StdEncoding.DecodeString(answer.Audio)
	if err != nil {
		return nil, fmt.Errorf("reading the audio audiocpp_server returned: %w", err)
	}
	return wav, nil
}
