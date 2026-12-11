package api

// Masked edits (#891). sd-server's /v1/images/edits puts every image[]
// into ref_images and the mask into mask_image, but never sets
// init_image. Since stable-diffusion.cpp's Diffusion Graph Language
// rewrite (November 2026) a mask without an init_image is
// refused with "mask_image requires init_image", so an edit with a mask
// fails on every image model. withInpaintImage gives sd-server the
// first picture as init_image too, through the prompt's
// <sd_cpp_extra_args> block, which sd-server reads after the mask.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strings"
)

// inpaintStrength is the strength a masked edit gets when the request
// does not set one: the masked part is made again from noise, guided by
// the prompt and the reference picture. sd-server's default (0.75) keeps
// so much of the old pixels under the mask that the edit barely shows.
const inpaintStrength = 1.0

// withInpaintImage returns an edit form that sends a mask with its first
// image also given as init_image (and inpaintStrength as strength) in
// the prompt's <sd_cpp_extra_args> block. Keys the block already has
// are kept. A form with no mask, no image or no prompt, or whose block
// is not a JSON object, comes back unchanged: sd-server then gives its
// own answer. So does a form that cannot be read or written again. The
// form keeps its boundary, so the content type stays the same.
func withInpaintImage(contentType string, body []byte) []byte {
	if !isMultipartType(contentType) {
		return body
	}
	_, params, _ := mime.ParseMediaType(contentType)
	boundary := params["boundary"]
	parts, err := readRawParts(body, boundary)
	if err != nil {
		return body
	}
	hasMask, prompt := false, -1
	var image, legacy []byte
	for i, p := range parts {
		switch name, file := p.formName(), p.fileName() != ""; {
		case name == "mask" && file:
			hasMask = true
		case name == "image[]" && file && image == nil:
			image = p.data
		case name == "image" && file && legacy == nil:
			legacy = p.data
		case name == "prompt" && !file && prompt < 0:
			prompt = i
		}
	}
	if image == nil {
		image = legacy // as sd-server: image only when there is no image[]
	}
	if !hasMask || image == nil || prompt < 0 {
		return body
	}
	text, ok := addExtraArgs(string(parts[prompt].data), map[string]any{
		"init_image": base64.StdEncoding.EncodeToString(image),
		"strength":   inpaintStrength,
	})
	if !ok {
		return body
	}
	parts[prompt].data = []byte(text)
	out, err := writeRawParts(parts, boundary)
	if err != nil {
		return body
	}
	return out
}

// writeRawParts writes parts as a multipart form with boundary.
func writeRawParts(parts []rawPart, boundary string) ([]byte, error) {
	var out bytes.Buffer
	w := multipart.NewWriter(&out)
	if err := w.SetBoundary(boundary); err != nil {
		return nil, err
	}
	for _, p := range parts {
		pw, err := w.CreatePart(p.header)
		if err != nil {
			return nil, err
		}
		if _, err := pw.Write(p.data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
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

// addExtraArgs adds keys to the first <sd_cpp_extra_args> block of
// prompt, or appends a new block when there is none. A key the block
// already has keeps its value. It is false when the block is not a JSON
// object. sd-server reads only the first block, and only when it is on
// one line, so the block is written compact.
func addExtraArgs(prompt string, keys map[string]any) (string, bool) {
	const open, end = "<sd_cpp_extra_args>", "</sd_cpp_extra_args>"
	args := map[string]any{}
	loc := extraArgsRE.FindStringIndex(prompt)
	if loc != nil {
		inner := prompt[loc[0]+len(open) : loc[1]-len(end)]
		if err := json.Unmarshal([]byte(inner), &args); err != nil || args == nil {
			return prompt, false
		}
	}
	for k, v := range keys {
		if _, ok := args[k]; !ok {
			args[k] = v
		}
	}
	js, err := json.Marshal(args)
	if err != nil {
		return prompt, false
	}
	block := open + string(js) + end
	if loc == nil {
		return strings.TrimRight(prompt, " ") + block, true
	}
	return prompt[:loc[0]] + block + prompt[loc[1]:], true
}
