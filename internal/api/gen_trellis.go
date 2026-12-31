package api

// 3D instances (trellis-server): the request that makes a 3D model, and
// Measure, which makes one from a fixed picture at a resolution the admin
// chooses. Jobs above that resolution are then refused.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
	"github.com/tmac1973/llama-toolchest/internal/process"
)

// trellisMaxGLB is the largest 3D model file toolchest takes from
// trellis-server. The test models at resolution 1536 had about 15 MiB.
const trellisMaxGLB = 512 << 20

// trellisRequest is one 3D model to make. Every field is sent to the
// server, so its own defaults never apply.
type trellisRequest struct {
	// Image is a PNG or JPEG file.
	Image      []byte
	Resolution int
	Seed       int
	// Faces is the most triangles the model may have, and Atlas the width
	// and height of its texture in pixels.
	Faces, Atlas int
	// WebP stores the textures as WebP, not PNG. NormalMap adds a texture
	// with the small bumps of the surface.
	WebP, NormalMap bool
	// Background is how the server removes the picture's background: "auto"
	// (the picture's own transparency when it has some, otherwise the
	// BiRefNet model), "birefnet" or "threshold" (a plain colour).
	Background string
	// UV is how the texture is laid out: "xatlas" or "box".
	UV string
}

// fields are the request's form fields other than the picture.
func (r trellisRequest) fields() [][2]string {
	onOff := func(on bool) string {
		if on {
			return "on"
		}
		return "off"
	}
	return [][2]string{
		{"resolution", strconv.Itoa(r.Resolution)},
		{"seed", strconv.Itoa(r.Seed)},
		{"faces", strconv.Itoa(r.Faces)},
		{"atlas", strconv.Itoa(r.Atlas)},
		{"webp", onOff(r.WebP)},
		{"normal_map", onOff(r.NormalMap)},
		{"bg_removal", r.Background},
		{"uv", r.UV},
	}
}

// runTrellis makes one 3D model on the trellis-server at base and returns
// the GLB file. It has no time limit of its own: it ends when ctx does. The
// server does not notice a dropped request and finishes the model anyway,
// so a caller that gives up must also stop the server.
func runTrellis(ctx context.Context, base string, r trellisRequest) ([]byte, error) {
	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	for _, f := range r.fields() {
		if err := mw.WriteField(f[0], f[1]); err != nil {
			return nil, err
		}
	}
	part, err := mw.CreateFormFile("image", "image")
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(r.Image); err != nil {
		return nil, err
	}
	if err := mw.Close(); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/generate", &form)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	resp, err := genHTTPClient.Do(req)
	if err != nil {
		return nil, contextErrOr(ctx, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, trellisMaxGLB+1))
	if err != nil {
		return nil, contextErrOr(ctx, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("trellis-server: %s", trellisErrorText(resp.StatusCode, body))
	}
	if len(body) > trellisMaxGLB {
		return nil, fmt.Errorf("the 3D model is larger than %d MiB", trellisMaxGLB>>20)
	}
	return body, nil
}

// contextErrOr is ctx's error when ctx has ended, and err otherwise.
func contextErrOr(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// trellisErrorText is the text of an error answer: {"error": "…"}, or
// plain text for most wrong fields.
func trellisErrorText(status int, body []byte) string {
	var answer struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &answer) == nil && answer.Error != "" {
		return answer.Error
	}
	if text := strings.TrimSpace(string(body)); text != "" {
		return fmt.Sprintf("%.200s", text)
	}
	return fmt.Sprintf("HTTP %d", status)
}

// trellisMeasureSize reads the resolution to measure at from the Measure
// form; empty is the dialog's default.
func trellisMeasureSize(r *http.Request) (generation.VideoSize, error) {
	text := strings.TrimSpace(r.FormValue("resolution"))
	if text == "" {
		return generation.VideoSize{Resolution: generation.TrellisDefaultResolution}, nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || !slices.Contains(generation.TrellisResolutions, n) {
		return generation.VideoSize{}, errors.New("the resolution must be 512, 1024 or 1536")
	}
	return generation.VideoSize{Resolution: n}, nil
}

// trellisMeasureResolution is the resolution a 3D instance's Measure dialog
// starts at: the last measured one, or the default.
func trellisMeasureResolution(inst generation.Instance) int {
	if inst.MeasuredResolution > 0 {
		return inst.MeasuredResolution
	}
	return generation.TrellisDefaultResolution
}

// measureTrellisRequest is the 3D model Measure makes: the detail a job
// gets at that resolution, from a complex picture, with a fixed seed.
func measureTrellisRequest(resolution int) trellisRequest {
	faces, atlas := generation.TrellisDetail(resolution)
	return trellisRequest{
		Image: generation.TrellisMeasureImage, Resolution: resolution, Seed: 42,
		Faces: faces, Atlas: atlas, Background: "auto", UV: "xatlas",
	}
}

// measureTrellisTimeout caps a 3D measurement. Resolution 1536 took 15
// minutes on an R9700, and a slower card can take several times as long.
const measureTrellisTimeout = 2 * time.Hour

// trellisTooBig ends the message about a resolution that needs more memory
// than the card can give the instance.
func trellisTooBig(resolution int) string {
	if resolution <= generation.TrellisMinResolution {
		return "free memory on this GPU, or move the instance to a larger one"
	}
	return "measure a smaller resolution"
}

// trellisGone says err is that of a server that ended during a request.
// Unlike a video job, which is polled, a 3D model is one long request, so
// it is usually cut off, not refused.
func trellisGone(err error) bool {
	return backendGone(err) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET)
}

// trellisRunError says why a 3D instance's test model failed, from the
// request's error and the end of the server's log. limit is the time the
// test had, and userStopped is true when the user stopped the instance
// during the test.
func trellisRunError(err error, lines []string, resolution int, limit time.Duration, userStopped bool) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("the test model was not finished after %.0f minutes", limit.Minutes())
	}
	gone := trellisGone(err)
	if gone && userStopped {
		return errors.New("the instance was stopped during the test model")
	}
	// The server also answers "3D reconstruction failed" when the memory
	// ran out; only its log says so.
	if trellisOutOfMemory(lines) {
		return fmt.Errorf("the GPU memory ran out at resolution %d; %s", resolution, trellisTooBig(resolution))
	}
	crash := ""
	for _, line := range lines[max(0, len(lines)-backendLogLines):] {
		lower := strings.ToLower(line)
		has := func(m string) bool { return strings.Contains(lower, m) }
		if crash == "" && slices.ContainsFunc(crashMarkers, has) {
			crash = cleanLogLine(line)
		}
	}
	const more = "; its log on the Server page says more"
	switch {
	case gone && crash != "":
		return fmt.Errorf("trellis-server crashed during the test model (%s)%s", crash, more)
	case gone:
		return errors.New("trellis-server stopped during the test model" + more)
	}
	return fmt.Errorf("the test model failed (%w)%s", err, more)
}

// trellisOutOfMemory says the end of a server's log has a line about GPU
// memory that ran out.
func trellisOutOfMemory(lines []string) bool {
	return slices.ContainsFunc(lines[max(0, len(lines)-backendLogLines):], func(line string) bool {
		lower := strings.ToLower(line)
		return slices.ContainsFunc(oomMarkers, func(m string) bool { return strings.Contains(lower, m) })
	})
}

// lastTrellisRun is the part of a server's log about its last model.
func lastTrellisRun(lines []string) []string {
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "[trellis-server] generate ") {
			return lines[i:]
		}
	}
	return lines
}

// waitStopped waits up to limit for an instance whose server is ending, and
// reports whether it was stopped, not crashed. A request that the server
// cut off returns a moment before the instance's status changes.
func (s *Server) waitStopped(id string, limit time.Duration) bool {
	for deadline := time.Now().Add(limit); s.genMgr.IsActive(id); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			return false
		}
	}
	return s.genMgr.Status(id).State == process.StateStopped
}
