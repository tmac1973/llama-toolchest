package huggingface

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	batchRoute  = "POST /alice/demo.git/info/lfs/objects/batch"
	commitRoute = "POST /api/models/alice/demo/commit/main"
	verifyRoute = "POST /alice/demo.git/info/lfs/objects/verify"
	storeRoute  = "PUT /store/object"
)

// batchReply answers an LFS batch request for one object with transfer and
// the object's other fields ("actions" or "error").
func batchReply(transfer string, fields func() map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Objects []map[string]any `json:"objects"`
		}
		json.NewDecoder(r.Body).Decode(&req)
		obj := req.Objects[0]
		for k, v := range fields() {
			obj[k] = v
		}
		json.NewEncoder(w).Encode(map[string]any{"transfer": transfer, "objects": []any{obj}})
	}
}

func action(href string, header map[string]string) map[string]any {
	return map[string]any{"href": href, "header": header}
}

// newUploadHub is a fakeHub that takes an upload of demo.rad to
// alice/demo, with routes on top.
func newUploadHub(t *testing.T, routes map[string]http.HandlerFunc) (*fakeHub, *Client) {
	t.Helper()
	all := map[string]http.HandlerFunc{
		"POST /api/models/alice/demo/preupload/main": reply(200, `{"files":[{"path":"demo.rad","uploadMode":"lfs"}]}`),
		commitRoute: reply(200, `{"commitOid":"c0ffee","commitUrl":"https://huggingface.co/alice/demo/commit/c0ffee"}`),
	}
	for k, v := range routes {
		all[k] = v
	}
	return newFakeHub(t, all)
}

// uploadDemo uploads a 16-byte demo.rad from disk and returns the progress
// events too.
func uploadDemo(t *testing.T, c *Client) (CommitResult, []UploadProgress, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "demo.rad")
	if err := os.WriteFile(path, []byte("0123456789ABCDEF"), 0o644); err != nil {
		t.Fatal(err)
	}
	var events []UploadProgress
	res, err := c.UploadFiles(context.Background(), "alice/demo", "main", "Add demo", []UploadFile{{PathInRepo: "demo.rad", LocalPath: path}},
		func(p UploadProgress) { events = append(events, p) })
	return res, events, err
}

// wantNoCommit checks that a failed upload did not reach the commit and did
// not report that it was done.
func wantNoCommit(t *testing.T, hub *fakeHub, events []UploadProgress) {
	t.Helper()
	if _, ok := hub.request(commitRoute); ok {
		t.Error("the failed upload was committed")
	}
	for _, e := range events {
		if e.Stage == "done" {
			t.Error("the failed upload was reported as done")
		}
	}
}

// A single-part upload sends the file to the store with the headers of the
// reply and without the token, then verifies it at Hugging Face with the
// token.
func TestUploadBasicLFS(t *testing.T) {
	var gotType string
	store, _ := newFakeHub(t, map[string]http.HandlerFunc{
		storeRoute: func(_ http.ResponseWriter, r *http.Request) { gotType = r.Header.Get("X-Store") },
	})
	var hub *fakeHub
	hub, c := newUploadHub(t, map[string]http.HandlerFunc{
		batchRoute: batchReply("basic", func() map[string]any {
			return map[string]any{"actions": map[string]any{
				"upload": action(store.URL+"/store/object?sig=1", map[string]string{"X-Store": "yes"}),
				"verify": action(hub.URL+"/alice/demo.git/info/lfs/objects/verify", nil),
			}}
		}),
		verifyRoute: reply(200, `{}`),
	})

	res, events, err := uploadDemo(t, c)
	if err != nil {
		t.Fatal(err)
	}
	if res.CommitSHA != "c0ffee" {
		t.Errorf("res = %+v", res)
	}
	put, _ := store.request(storeRoute)
	if put.body != "0123456789ABCDEF" || gotType != "yes" {
		t.Errorf("the store got %q with X-Store %q", put.body, gotType)
	}
	if put.auth != "" {
		t.Errorf("the store got the token: %q", put.auth)
	}
	verify, ok := hub.request(verifyRoute)
	if !ok || verify.auth != "Bearer "+hubToken {
		t.Errorf("verify: sent %v, Authorization %q", ok, verify.auth)
	}
	const sha = "2125b2c332b1113aae9bfc5e9f7e3b4c91d828cb942c2df1eeb02502eccae9e9"
	if want := `{"oid":"` + sha + `","size":16}`; verify.body != want {
		t.Errorf("verify body = %s, want %s", verify.body, want)
	}
	if commit, _ := hub.request(commitRoute); !strings.Contains(commit.body, sha) {
		t.Errorf("commit does not name the object: %s", commit.body)
	}
	if last := events[len(events)-1]; last.Stage != "done" || last.Percent != 100 {
		t.Errorf("last event = %+v", last)
	}
}

// In-memory content goes the same way.
func TestUploadBasicLFSContent(t *testing.T) {
	var hub *fakeHub
	hub, c := newUploadHub(t, map[string]http.HandlerFunc{
		batchRoute: batchReply("basic", func() map[string]any {
			return map[string]any{"actions": map[string]any{"upload": action(hub.URL+"/store/object", nil)}}
		}),
		storeRoute: reply(200, ""),
	})
	_, err := c.UploadFiles(context.Background(), "alice/demo", "", "", []UploadFile{{PathInRepo: "demo.rad", Content: []byte("abc")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if put, _ := hub.request(storeRoute); put.body != "abc" {
		t.Errorf("the store got %q", put.body)
	}
}

// Hugging Face gives no actions for an object that it already has: nothing
// is sent, and the file is still committed.
func TestUploadLFSAlreadyOnServer(t *testing.T) {
	hub, c := newUploadHub(t, map[string]http.HandlerFunc{
		batchRoute: batchReply("basic", func() map[string]any { return nil }),
	})
	res, events, err := uploadDemo(t, c)
	if err != nil || res.CommitSHA != "c0ffee" {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if _, ok := hub.request(storeRoute); ok {
		t.Error("the file was sent again")
	}
	var counted bool
	for _, e := range events {
		counted = counted || (e.Stage == "uploading" && e.BytesSent == 16 && e.Percent == 100)
	}
	if !counted {
		t.Errorf("the file is not in the progress: %+v", events)
	}
}

// The write token goes only to the Hugging Face site. An LFS reply can name
// any address for the verify and complete steps, and can bring its own
// Authorization header.
func TestLFSActionAuth(t *testing.T) {
	const verifyPath, completePath = "/x/verify", "/x/complete"
	own := map[string]string{"Authorization": "Basic from-the-reply"}
	for _, tc := range []struct {
		name      string
		otherHost bool
		header    map[string]string
		want      string
	}{
		{name: "Hugging Face", want: "Bearer " + hubToken},
		{name: "Hugging Face, header in the reply", header: own, want: "Basic from-the-reply"},
		{name: "other host", otherHost: true, want: ""},
		{name: "other host, header in the reply", otherHost: true, header: own, want: "Basic from-the-reply"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := map[string]http.HandlerFunc{
				"POST " + verifyPath:   reply(200, ""),
				"POST " + completePath: reply(200, ""),
				"PUT /x/part1":         reply(200, ""),
			}
			other, _ := newFakeHub(t, steps)
			target := other
			steps[batchRoute] = batchReply("multipart", func() map[string]any {
				header := map[string]string{"chunk_size": "16", "00001": target.URL + "/x/part1"}
				for k, v := range tc.header {
					header[k] = v
				}
				return map[string]any{"actions": map[string]any{
					"upload": action(target.URL+completePath, header),
					"verify": action(target.URL+verifyPath, tc.header),
				}}
			})
			hub, c := newUploadHub(t, steps)
			if !tc.otherHost {
				target = hub
			}
			if _, _, err := uploadDemo(t, c); err != nil {
				t.Fatal(err)
			}
			for _, path := range []string{verifyPath, completePath} {
				if got, ok := target.request("POST " + path); !ok || got.auth != tc.want {
					t.Errorf("%s: sent %v, Authorization %q, want %q", path, ok, got.auth, tc.want)
				}
			}
			if got, _ := target.request("PUT /x/part1"); got.auth != "" {
				t.Errorf("the part upload had Authorization %q", got.auth)
			}
		})
	}
}

// The token must not go over plain HTTP to the site's own name.
func TestActionAuthNeedsHTTPS(t *testing.T) {
	c := NewClient(hubToken)
	for href, want := range map[string]string{
		SiteURL + "/api/complete_multipart?x=1":  "Bearer " + hubToken,
		"https://HuggingFace.co/verify":          "Bearer " + hubToken,
		"http://huggingface.co/verify":           "",
		"https://huggingface.co.evil.com/verify": "",
		"https://huggingface.co@evil.com/verify": "",
		"https://s3.amazonaws.com/verify":        "",
	} {
		req, err := http.NewRequest(http.MethodPost, href, nil)
		if err != nil {
			t.Fatal(err)
		}
		c.setActionAuth(req)
		if got := req.Header.Get("Authorization"); got != want {
			t.Errorf("%s: Authorization %q, want %q", href, got, want)
		}
	}
}

// Every step that fails stops the upload before the commit, names the step,
// and shows no signed address.
func TestUploadLFSFailures(t *testing.T) {
	const sig = "?X-Amz-Signature=sekret"
	drop := func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }
	basic := func(hub **fakeHub) http.HandlerFunc {
		return batchReply("basic", func() map[string]any {
			return map[string]any{"actions": map[string]any{
				"upload": action((*hub).URL+"/store/object"+sig, nil),
				"verify": action((*hub).URL+"/alice/demo.git/info/lfs/objects/verify"+sig, nil),
			}}
		})
	}
	multipart := func(hub **fakeHub) http.HandlerFunc {
		return batchReply("multipart", func() map[string]any {
			return map[string]any{"actions": map[string]any{
				"upload": action((*hub).URL+"/x/complete"+sig, map[string]string{
					"chunk_size": "8", "00001": (*hub).URL + "/x/part1" + sig, "00002": (*hub).URL + "/x/part2" + sig,
				}),
			}}
		})
	}
	badURL := func(transfer string, header map[string]string) func(**fakeHub) http.HandlerFunc {
		return func(**fakeHub) http.HandlerFunc {
			return batchReply(transfer, func() map[string]any {
				return map[string]any{"actions": map[string]any{"upload": action("https://s3.example.com/%zz"+sig, header)}}
			})
		}
	}
	fixed := func(h http.HandlerFunc) func(**fakeHub) http.HandlerFunc {
		return func(**fakeHub) http.HandlerFunc { return h }
	}
	ok := reply(200, "")
	for _, tc := range []struct {
		name  string
		batch func(**fakeHub) http.HandlerFunc
		steps map[string]http.HandlerFunc
		want  string
	}{
		{name: "batch refused", batch: fixed(reply(403, "no write access")), want: "LFS batch failed (HTTP 403): no write access"},
		{name: "batch not JSON", batch: fixed(reply(200, "<html>")), want: "decode LFS batch"},
		{name: "object refused", batch: fixed(batchReply("basic", func() map[string]any {
			return map[string]any{"error": map[string]any{"code": 422, "message": "over the storage limit"}}
		})), want: "refused demo.rad: over the storage limit (code 422)"},
		{name: "store refuses", batch: basic, steps: map[string]http.HandlerFunc{storeRoute: reply(500, "")}, want: "upload demo.rad failed (HTTP 500)"},
		{name: "store drops the connection", batch: basic, steps: map[string]http.HandlerFunc{storeRoute: drop}, want: "upload demo.rad: "},
		{name: "store address not valid", batch: badURL("basic", nil), want: "upload address that is not valid"},
		{name: "verify refused", batch: basic, steps: map[string]http.HandlerFunc{storeRoute: ok, verifyRoute: reply(404, "")}, want: "verify LFS demo.rad failed (HTTP 404)"},
		{name: "verify drops the connection", batch: basic, steps: map[string]http.HandlerFunc{storeRoute: ok, verifyRoute: drop}, want: "verify LFS demo.rad: "},
		{name: "second part refused", batch: multipart, steps: map[string]http.HandlerFunc{"PUT /x/part1": ok, "PUT /x/part2": reply(503, "")}, want: "upload demo.rad part 2 failed (HTTP 503)"},
		{name: "second part drops the connection", batch: multipart, steps: map[string]http.HandlerFunc{"PUT /x/part1": ok, "PUT /x/part2": drop}, want: "upload demo.rad part 2: "},
		{name: "part address not valid", batch: badURL("multipart", map[string]string{"chunk_size": "16", "00001": "https://s3.example.com/%zz" + sig}), want: "upload address that is not valid"},
		{name: "part address missing", batch: badURL("multipart", map[string]string{"chunk_size": "16"}), want: "missing multipart upload URL for part 1"},
		{name: "complete refused", batch: multipart, steps: map[string]http.HandlerFunc{"PUT /x/part1": ok, "PUT /x/part2": ok, "POST /x/complete": reply(400, "")}, want: "complete multipart upload demo.rad failed (HTTP 400)"},
		{name: "complete drops the connection", batch: multipart, steps: map[string]http.HandlerFunc{"PUT /x/part1": ok, "PUT /x/part2": ok, "POST /x/complete": drop}, want: "complete multipart upload demo.rad: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hub *fakeHub
			routes := map[string]http.HandlerFunc{batchRoute: tc.batch(&hub)}
			for k, v := range tc.steps {
				routes[k] = v
			}
			hub, c := newUploadHub(t, routes)
			_, events, err := uploadDemo(t, c)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one with %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "sekret") {
				t.Errorf("the signature is in the error: %v", err)
			}
			if _, completed := hub.request("POST /x/complete"); completed && !strings.HasPrefix(tc.name, "complete") {
				t.Error("an unfinished multipart upload was completed")
			}
			wantNoCommit(t, hub, events)
		})
	}
}

// The commit is the last step. When Hugging Face refuses it, the upload
// failed, with Hugging Face's reason.
func TestUploadCommitRefused(t *testing.T) {
	_, c := newUploadHub(t, map[string]http.HandlerFunc{
		batchRoute:  batchReply("basic", func() map[string]any { return nil }),
		commitRoute: reply(http.StatusPreconditionFailed, `{"error":"A commit has happened since"}`),
	})
	res, events, err := uploadDemo(t, c)
	if err == nil || !strings.Contains(err.Error(), "HTTP 412") || !strings.Contains(err.Error(), "A commit has happened since") {
		t.Fatalf("err = %v", err)
	}
	if res != (CommitResult{}) {
		t.Errorf("res = %+v, want none", res)
	}
	if last := events[len(events)-1]; last.Stage != "committing" {
		t.Errorf("last event = %+v, want the commit", last)
	}
}

func TestPreuploadRefused(t *testing.T) {
	hub, c := newUploadHub(t, map[string]http.HandlerFunc{
		"POST /api/models/alice/demo/preupload/main": reply(404, "Repository not found"),
	})
	_, events, err := uploadDemo(t, c)
	if err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("err = %v", err)
	}
	wantNoCommit(t, hub, events)
}
