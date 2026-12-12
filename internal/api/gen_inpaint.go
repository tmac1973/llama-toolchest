package api

// Masked edits (#891). sd-server's /v1/images/edits puts every
// image[] into ref_images and the mask into mask_image, but never sets
// init_image. Since stable-diffusion.cpp's Diffusion Graph Language
// rewrite (November 2026) a mask without an init_image is refused with
// "mask_image requires init_image", so an edit with a mask fails on
// every image model.
//
// The edit route can take init_image only inside the prompt's
// <sd_cpp_extra_args> block, and sd-server reads that block with a
// std::regex that recurses once per character: a picture as base64
// there overflows its stack and sd-server crashes (SIGSEGV). So a
// masked edit goes to sd-server's /sdapi/v1/img2img route instead, which
// takes the picture, the mask and the strength as JSON fields, and its
// answer is given back in the OpenAI shape.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/generation"
)

// inpaintStrength is the strength a masked edit gets when the request
// does not set one: the masked part is made again from noise, guided by
// the prompt and the reference picture. sd-server's default (0.75) keeps
// so much of the old pixels under the mask that the edit barely shows.
const inpaintStrength = 1.0

// img2imgPath is sd-server's route for an edit that starts from a picture.
const img2imgPath = "/sdapi/v1/img2img"

// img2imgRequest returns the /sdapi/v1/img2img JSON for an edit form
// with a mask: the first picture as init_images, every picture as
// extra_images (the edit route's ref_images), the mask, and
// inpaintStrength as denoising_strength. n and size become batch_size,
// width and height. A strength or init_image the caller set in the
// prompt's <sd_cpp_extra_args> block is used instead of ours, because
// the img2img route reads that block before its own fields. The prompt,
// with its block, is sent as it came. It is false for a form with no
// mask, no image or no prompt, or one that cannot be read: that form
// goes to the edit route unchanged, and sd-server gives its own answer.
func img2imgRequest(contentType string, body []byte) ([]byte, bool) {
	if !isMultipartType(contentType) {
		return nil, false
	}
	_, params, _ := mime.ParseMediaType(contentType)
	parts, err := readRawParts(body, params["boundary"])
	if err != nil {
		return nil, false
	}
	var mask []byte
	var images [][]byte
	var legacy []byte
	fields := map[string]string{}
	for _, p := range parts {
		switch name, file := p.formName(), p.fileName() != ""; {
		case name == "mask" && file:
			mask = p.data
		case name == "image[]" && file:
			images = append(images, p.data)
		case name == "image" && file && legacy == nil:
			legacy = p.data
		case !file:
			if _, seen := fields[name]; !seen {
				fields[name] = string(p.data)
			}
		}
	}
	if len(images) == 0 && legacy != nil {
		images = [][]byte{legacy} // as sd-server: image only when there is no image[]
	}
	prompt := fields["prompt"]
	if mask == nil || len(images) == 0 || prompt == "" {
		return nil, false
	}

	caller := callerExtraArgs(prompt)
	encoded := make([]string, len(images))
	for i, img := range images {
		encoded[i] = base64.StdEncoding.EncodeToString(img)
	}
	req := map[string]any{
		"prompt":             prompt,
		"mask":               base64.StdEncoding.EncodeToString(mask),
		"extra_images":       encoded,
		"denoising_strength": inpaintStrength,
	}
	if _, own := caller["init_image"]; !own {
		req["init_images"] = encoded[:1]
	}
	if s, ok := caller["strength"].(float64); ok {
		req["denoising_strength"] = s
	}
	if n, err := strconv.Atoi(strings.TrimSpace(fields["n"])); err == nil {
		req["batch_size"] = n
	}
	if w, h, ok := strings.Cut(fields["size"], "x"); ok {
		wi, errW := strconv.Atoi(strings.TrimSpace(w))
		hi, errH := strconv.Atoi(strings.TrimSpace(h))
		if errW == nil && errH == nil {
			req["width"], req["height"] = wi, hi
		}
	}
	js, err := json.Marshal(req)
	if err != nil {
		return nil, false
	}
	return js, true
}

// callerExtraArgs is the JSON object in the prompt's first
// <sd_cpp_extra_args> block, or nil when there is none or it is not an
// object (sd-server then refuses the block itself).
func callerExtraArgs(prompt string) map[string]any {
	const open, end = "<sd_cpp_extra_args>", "</sd_cpp_extra_args>"
	m := extraArgsRE.FindString(prompt)
	if m == "" {
		return nil
	}
	var args map[string]any
	if json.Unmarshal([]byte(m[len(open):len(m)-len(end)]), &args) != nil {
		return nil
	}
	return args
}

// forwardImg2Img sends a masked edit, as img2img JSON, to an sd-server
// instance and returns its answer in the shape of /v1/images/edits. An
// error answer comes back as sd-server wrote it.
func forwardImg2Img(ctx context.Context, inst generation.Instance, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, inst.BaseURL()+img2imgPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := genHTTPClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("backend %s: %w", inst.ID, err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("backend %s: reading the answer: %w", inst.ID, err)
	}
	if resp.StatusCode == http.StatusOK {
		if raw, err = openAIFromImg2Img(raw); err != nil {
			return nil, fmt.Errorf("backend %s: %w", inst.ID, err)
		}
	}
	header := http.Header{}
	header.Set("Content-Type", "application/json")
	header.Set("Content-Length", strconv.Itoa(len(raw)))
	return &http.Response{
		StatusCode:    resp.StatusCode,
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(raw)),
		ContentLength: int64(len(raw)),
	}, nil
}

// openAIFromImg2Img turns an /sdapi/v1/img2img answer ({"images":
// [base64 PNG, ...]}) into the /v1/images/edits shape ({"data":
// [{"b64_json": ...}]}). The img2img route always makes PNG.
func openAIFromImg2Img(raw []byte) ([]byte, error) {
	var in struct {
		Images []string `json:"images"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("reading the answer: %w", err)
	}
	if len(in.Images) == 0 {
		return nil, errors.New("the answer has no images")
	}
	type item struct {
		B64JSON string `json:"b64_json"`
	}
	out := struct {
		Created      int64  `json:"created"`
		Data         []item `json:"data"`
		OutputFormat string `json:"output_format"`
	}{Created: time.Now().Unix(), OutputFormat: "png"}
	for _, img := range in.Images {
		out.Data = append(out.Data, item{B64JSON: img})
	}
	return json.Marshal(out)
}

// rawPart is one part of a multipart form, read without decoding.
type rawPart struct {
	header map[string][]string
	data   []byte
}

func (p rawPart) disposition() map[string]string {
	cd := ""
	if v := p.header["Content-Disposition"]; len(v) > 0 {
		cd = v[0]
	}
	_, params, _ := mime.ParseMediaType(cd)
	return params
}

func (p rawPart) formName() string { return p.disposition()["name"] }
func (p rawPart) fileName() string { return p.disposition()["filename"] }

// readRawParts reads every part of a multipart form as it was sent.
func readRawParts(body []byte, boundary string) ([]rawPart, error) {
	mr := multipart.NewReader(bytes.NewReader(body), boundary)
	var parts []rawPart
	for {
		part, err := mr.NextRawPart()
		if errors.Is(err, io.EOF) {
			return parts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading the form: %w", err)
		}
		data, err := io.ReadAll(part)
		if err != nil {
			return nil, fmt.Errorf("reading the form: %w", err)
		}
		parts = append(parts, rawPart{header: part.Header, data: data})
	}
}
