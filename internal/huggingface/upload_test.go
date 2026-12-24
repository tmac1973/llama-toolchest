package huggingface

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWhoAmIAndEnsureRepoAndMultipartUpload(t *testing.T) {
	var createdPrivate bool
	var part1Bytes, part2Bytes int
	var completedParts int
	var commitBody string

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/whoami-v2":
			if r.Header.Get("Authorization") == "Bearer ro_tok" {
				w.Write([]byte(`{"name":"alice","auth":{"accessToken":{"role":"read"}}}`))
				return
			}
			w.Write([]byte(`{"name":"alice","orgs":[{"name":"rad-org"}],"auth":{"accessToken":{"role":"write"}}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/repos/create":
			var body struct {
				Private bool `json:"private"`
			}
			json.NewDecoder(r.Body).Decode(&body)
			createdPrivate = body.Private
			w.WriteHeader(http.StatusOK)
			w.Write([]byte(`{"url":"https://huggingface.co/alice/demo-rad"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/alice/demo-rad/preupload/main":
			w.Write([]byte(`{"files":[{"path":"demo.rad","uploadMode":"lfs"},{"path":"README.md","uploadMode":"regular"}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/alice/demo-rad.git/info/lfs/objects/batch":
			var req struct {
				Objects []struct {
					OID  string `json:"oid"`
					Size int64  `json:"size"`
				} `json:"objects"`
			}
			json.NewDecoder(r.Body).Decode(&req)
			json.NewEncoder(w).Encode(map[string]any{
				"transfer": "multipart",
				"objects": []map[string]any{{
					"oid":  req.Objects[0].OID,
					"size": req.Objects[0].Size,
					"actions": map[string]any{
						"upload": map[string]any{
							"href": srv.URL + "/s3/complete",
							"header": map[string]string{
								"chunk_size": "8",
								"1":          srv.URL + "/s3/part1",
								"2":          srv.URL + "/s3/part2",
							},
						},
					},
				}},
			})
		case r.Method == http.MethodPut && r.URL.Path == "/s3/part1":
			b, _ := io.ReadAll(r.Body)
			part1Bytes = len(b)
			w.Header().Set("ETag", `"etag1"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut && r.URL.Path == "/s3/part2":
			b, _ := io.ReadAll(r.Body)
			part2Bytes = len(b)
			w.Header().Set("ETag", `"etag2"`)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/s3/complete":
			var comp struct {
				Parts []any `json:"parts"`
			}
			json.NewDecoder(r.Body).Decode(&comp)
			completedParts = len(comp.Parts)
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/api/models/alice/demo-rad/commit/main":
			b, _ := io.ReadAll(r.Body)
			commitBody = string(b)
			w.Write([]byte(`{"commitOid":"abc123456","commitUrl":"https://huggingface.co/alice/demo-rad/commit/abc123456"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	// Read-only token rejected clearly.
	cRO := NewClient("ro_tok")
	cRO.apiBase = srv.URL + "/api"
	cRO.siteBase = srv.URL
	if _, err := cRO.WhoAmI(context.Background()); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only WhoAmI err = %v", err)
	}

	// Write token succeeds and uploads multipart .rad + inline README.md.
	c := NewClient("rw_tok")
	c.apiBase = srv.URL + "/api"
	c.siteBase = srv.URL
	acct, err := c.WhoAmI(context.Background())
	if err != nil || acct.Username != "alice" || !acct.CanWrite {
		t.Fatalf("WhoAmI = %+v, %v", acct, err)
	}
	repo, err := c.EnsureRepo(context.Background(), "alice/demo-rad", true)
	if err != nil || !createdPrivate || !repo.Private {
		t.Fatalf("EnsureRepo = %+v, err=%v", repo, err)
	}

	radPath := filepath.Join(t.TempDir(), "demo.rad")
	os.WriteFile(radPath, []byte("0123456789ABCDEF"), 0o644) // 16 bytes -> two 8-byte parts

	var lastPct int
	res, err := c.UploadFiles(context.Background(), "alice/demo-rad", "main", "Add demo.rad", []UploadFile{
		{PathInRepo: "demo.rad", LocalPath: radPath},
		{PathInRepo: "README.md", Content: []byte("# Demo\n")},
	}, func(p UploadProgress) {
		if p.Percent < lastPct {
			t.Errorf("progress went backwards: %d -> %d", lastPct, p.Percent)
		}
		lastPct = p.Percent
	})
	if err != nil {
		t.Fatalf("UploadFiles: %v", err)
	}
	if res.CommitSHA != "abc123456" || part1Bytes != 8 || part2Bytes != 8 || completedParts != 2 {
		t.Errorf("upload results: res=%+v p1=%d p2=%d comp=%d", res, part1Bytes, part2Bytes, completedParts)
	}
	if !strings.Contains(commitBody, `"lfsFile"`) || !strings.Contains(commitBody, `"README.md"`) {
		t.Errorf("commit NDJSON missing expected entries:\n%s", commitBody)
	}
}

func TestUploadFilesRoutesLargeFilesThroughXet(t *testing.T) {
	tmp := t.TempDir()
	radPath := filepath.Join(tmp, "big.rad")
	os.WriteFile(radPath, []byte("0123456789ABCDEF"), 0o644)

	c := NewClient("hf_secret_test")
	c.lfsMaxBytes = 10 // trigger Xet path on our 16-byte test file
	var seenStageDir string
	c.xetCmdFn = func(_ context.Context, repoID, stageDir, branch, commitMsg string) (string, []string, error) {
		seenStageDir = stageDir
		if _, err := os.Stat(filepath.Join(stageDir, "big.rad")); err != nil {
			t.Errorf("staged big.rad missing: %v", err)
		}
		if _, err := os.Stat(filepath.Join(stageDir, "README.md")); err != nil {
			t.Errorf("staged README.md missing: %v", err)
		}
		return "/bin/sh", []string{"-c", strings.Join([]string{
			`printf 'XET_PROGRESS {"bytes_done":8,"bytes_total":16,"transfer_done":0,"transfer_total":0,"proc_rate":2000000}\n'`,
			`printf 'XET_PROGRESS {"bytes_done":16,"bytes_total":16,"transfer_done":8,"transfer_total":16,"rate":50000000}\n'`,
			`printf 'COMMIT_OID deadbeef\n'`,
			`printf 'COMMIT_URL https://huggingface.co/` + repoID + `/commit/deadbeef\n'`,
		}, "; ")}, nil
	}

	var events []UploadProgress
	res, err := c.UploadFiles(context.Background(), "alice/big-rad", "main", "Upload big model", []UploadFile{
		{PathInRepo: "big.rad", LocalPath: radPath},
		{PathInRepo: "README.md", Content: []byte("# Big\n")},
	}, func(p UploadProgress) {
		events = append(events, p)
	})
	if err != nil {
		t.Fatalf("UploadFiles (xet): %v", err)
	}
	if res.CommitSHA != "deadbeef" || res.CommitURL != "https://huggingface.co/alice/big-rad/commit/deadbeef" {
		t.Errorf("CommitSHA=%q CommitURL=%q", res.CommitSHA, res.CommitURL)
	}
	if len(events) < 3 || events[len(events)-1].Percent != 100 {
		t.Errorf("expected structured progress ending at 100, got %+v", events)
	}
	var sawRate bool
	for _, ev := range events {
		if strings.Contains(ev.Detail, "MB/s") && ev.Percent >= 50 && ev.Percent < 100 {
			sawRate = true
		}
	}
	if !sawRate {
		t.Errorf("expected intermediate Xet transfer progress with speed, got %+v", events)
	}
	if _, err := os.Stat(seenStageDir); !os.IsNotExist(err) {
		t.Errorf("staging dir %s was not cleaned up", seenStageDir)
	}
}
