package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/backup"
)

// The backup download can hold tokens and the API key. It must tell
// browsers and proxies not to keep a copy, and it holds the secrets only
// when the caller asks with secrets=1.
func TestBackupExportHandler(t *testing.T) {
	const (
		hfToken = "hf_testtoken123"
		apiKey  = "sk-test-key-456"
		envTok  = "OTHER_API_KEY=extra-secret-789"
	)
	export := func(t *testing.T, query string) (*httptest.ResponseRecorder, backup.File) {
		t.Helper()
		s := newTestServer(t)
		s.cfg.HFToken = hfToken
		s.cfg.APIKey = apiKey
		s.cfg.RuntimeEnvExtra = "PLAIN=1\n" + envTok
		rec := httptest.NewRecorder()
		s.handleBackupExport(rec, httptest.NewRequest(http.MethodGet, "/api/backup/export"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body.String())
		}
		var f backup.File
		if err := json.Unmarshal(rec.Body.Bytes(), &f); err != nil {
			t.Fatalf("body is not a backup file: %v\n%s", err, rec.Body.String())
		}
		return rec, f
	}

	for _, q := range []string{"", "?secrets=0", "?secrets=true", "?secrets=1"} {
		t.Run("query "+q, func(t *testing.T) {
			rec, f := export(t, q)
			h := rec.Header()
			if got := h.Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q, want no-store", got)
			}
			if got := h.Get("Content-Type"); got != "application/json" {
				t.Errorf("Content-Type = %q, want application/json", got)
			}
			if cd := h.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, "llama-toolchest-backup-") {
				t.Errorf("Content-Disposition = %q, want an attachment named llama-toolchest-backup-<date>.json", cd)
			}
			if f.RuntimeEnv == nil || !strings.Contains(f.RuntimeEnv.Extra, "PLAIN=1") {
				t.Errorf("the plain env line is missing: %+v", f.RuntimeEnv)
			}

			body := rec.Body.String()
			withSecrets := q == "?secrets=1"
			for _, secret := range []string{hfToken, apiKey, envTok} {
				if got := strings.Contains(body, secret); got != withSecrets {
					t.Errorf("body holds %q = %v, want %v", secret, got, withSecrets)
				}
			}
			if withSecrets {
				if f.Settings == nil || f.Settings.HFToken == nil || *f.Settings.HFToken != hfToken {
					t.Errorf("settings.hf_token is not the token: %+v", f.Settings)
				}
			}
		})
	}
}
