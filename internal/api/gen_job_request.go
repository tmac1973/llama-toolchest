package api

// Reading the requests that make a 3D job and a rig job: one file, and fields
// with short values.

import (
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"slices"
)

// jobFieldLimit is the longest value of a field, in bytes.
const jobFieldLimit = 1 << 10

// bodyError is the refusal for a body that cannot be read. limit is the one
// of the body's http.MaxBytesReader.
func bodyError(what string, limit int64, err error) *requestError {
	if isTooLarge(err) {
		return tooLargeError(limit)
	}
	return badRequest("bad_request", "%s: %v", what, err)
}

// readJobForm reads a multipart form part by part: file gets each part with
// the name fileField, and set the text of every other one. r.Body has a limit
// of limit bytes.
func readJobForm(r *http.Request, limit int64, fileField string, file func(*multipart.Part) *requestError, set func(name, value string) *requestError) *requestError {
	const reading = "reading the form"
	form, err := r.MultipartReader()
	if err != nil {
		return bodyError(reading, limit, err)
	}
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return bodyError(reading, limit, err)
		}
		if part.FormName() == fileField {
			if e := file(part); e != nil {
				return e
			}
			continue
		}
		value, err := io.ReadAll(io.LimitReader(part, jobFieldLimit+1))
		if err != nil {
			return bodyError(reading, limit, err)
		}
		if len(value) > jobFieldLimit {
			return badRequest("bad_request", "field %q is too long", part.FormName())
		}
		if e := set(part.FormName(), string(value)); e != nil {
			return e
		}
	}
}

// readJobJSON reads a JSON object: file gets the value of fileField, and set
// every other one as text. Fields that are null are left out.
func readJobJSON(r *http.Request, limit int64, fileField string, file func(json.RawMessage) *requestError, set func(name, value string) *requestError) *requestError {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return bodyError("reading the request", limit, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return badRequest("bad_request", "the body is not valid JSON or a multipart form: %v", err)
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		raw := fields[name]
		if string(raw) == "null" {
			continue
		}
		if name == fileField {
			if e := file(raw); e != nil {
				return e
			}
			continue
		}
		// A string is taken without its quotes, and a number or a boolean
		// as it is written; set refuses anything else.
		value := string(raw)
		if raw[0] == '"' {
			if err := json.Unmarshal(raw, &value); err != nil {
				return badRequest("bad_request", "field %q: %v", name, err)
			}
		}
		if len(value) > jobFieldLimit {
			return badRequest("bad_request", "field %q is too long", name)
		}
		if e := set(name, value); e != nil {
			return e
		}
	}
	return nil
}
