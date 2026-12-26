package huggingface

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// An existing repository keeps its own visibility. A private upload must
// not go to a public one, or to one whose visibility is not known.
func TestEnsureRepoExisting(t *testing.T) {
	const denied = `{"error":"denied"}`
	for _, tc := range []struct {
		name        string
		askPrivate  bool
		status      int
		body        string
		wantPrivate bool
		wantErr     string
	}{
		{name: "private wanted, private found", askPrivate: true, status: 200, body: `{"id":"alice/demo","private":true}`, wantPrivate: true},
		{name: "private wanted, public found", askPrivate: true, status: 200, body: `{"id":"alice/demo","private":false}`, wantErr: "is public"},
		{name: "public wanted, private found", status: 200, body: `{"id":"alice/demo","private":true}`, wantPrivate: true},
		{name: "public wanted, public found", status: 200, body: `{"id":"alice/demo","private":false}`},
		{name: "private wanted, refused", askPrivate: true, status: 403, body: denied, wantErr: "could not check that it is private"},
		{name: "private wanted, no visibility in the answer", askPrivate: true, status: 200, body: `{"id":"alice/demo"}`, wantErr: "could not check that it is private"},
		{name: "private wanted, not JSON", askPrivate: true, status: 200, body: `<html>`, wantErr: "could not check that it is private"},
		{name: "public wanted, refused", status: 403, body: denied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub, c := newFakeHub(t, map[string]http.HandlerFunc{
				"POST /api/repos/create":     reply(http.StatusConflict, `{"error":"You already created this model repo"}`),
				"GET /api/models/alice/demo": reply(tc.status, tc.body),
			})
			info, err := c.EnsureRepo(context.Background(), " alice/demo ", tc.askPrivate)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "Nothing was uploaded") {
					t.Fatalf("err = %v, want one with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := RepoInfo{RepoID: "alice/demo", URL: hub.URL + "/alice/demo", Private: tc.wantPrivate}
			if info != want {
				t.Errorf("info = %+v, want %+v", info, want)
			}
		})
	}
}

func TestEnsureRepoRefused(t *testing.T) {
	_, c := newFakeHub(t, map[string]http.HandlerFunc{
		"POST /api/repos/create": reply(http.StatusForbidden, `{"error":"no rights in this namespace"}`),
	})
	_, err := c.EnsureRepo(context.Background(), "bigcorp/demo", true)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), "no rights in this namespace") {
		t.Errorf("err = %v, want the status and Hugging Face's reason", err)
	}
}

// An ID that is not owner/name never reaches a URL.
func TestInvalidRepoID(t *testing.T) {
	hub, c := newFakeHub(t, nil)
	files := []UploadFile{{PathInRepo: "README.md", Content: []byte("x")}}
	for _, id := range []string{
		"", "gpt2", "/demo", "alice/", "alice/demo/extra", "../demo", "alice/..", "alice/.",
		"-x/demo", "alice/demo?x=1", "alice/demo#x", "alice/%2e%2e", "alice/my model", `alice\demo/x`,
	} {
		if _, err := c.EnsureRepo(context.Background(), id, true); err == nil || !strings.Contains(err.Error(), "'owner/name'") {
			t.Errorf("EnsureRepo(%q) err = %v, want the owner/name message", id, err)
		}
		if _, err := c.UploadFiles(context.Background(), id, "", "", files, nil); err == nil || !strings.Contains(err.Error(), "'owner/name'") {
			t.Errorf("UploadFiles(%q) err = %v, want the owner/name message", id, err)
		}
		if _, err := c.FetchRawFile(context.Background(), id, "", "config.json", 0); err == nil {
			t.Errorf("FetchRawFile(%q) gave no error", id)
		}
	}
	if len(hub.seen) != 0 {
		t.Errorf("requests were sent: %v", hub.seen)
	}
	for _, id := range []string{"google/gemma-4-31b-it", "Qwen/Qwen3.5_x", "0x/_y"} {
		if err := checkRepoID(id); err != nil {
			t.Errorf("checkRepoID(%q) = %v", id, err)
		}
	}
}
