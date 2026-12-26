package huggingface

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestWhoAmIRefused(t *testing.T) {
	for _, status := range []int{401, 403} {
		_, c := newFakeHub(t, map[string]http.HandlerFunc{"GET /api/whoami-v2": reply(status, `{"error":"Invalid username or password."}`)})
		if info, err := c.WhoAmI(context.Background()); err == nil || !strings.Contains(err.Error(), "rejected the saved token") || info.CanWrite {
			t.Errorf("HTTP %d: info = %+v, err = %v", status, info, err)
		}
	}
	_, c := newFakeHub(t, map[string]http.HandlerFunc{"GET /api/whoami-v2": reply(502, "")})
	if _, err := c.WhoAmI(context.Background()); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("HTTP 502: err = %v", err)
	}
	c.SetToken("")
	if _, err := c.WhoAmI(context.Background()); err == nil || !strings.Contains(err.Error(), "no Hugging Face token") {
		t.Errorf("no token: err = %v", err)
	}
}

// Only a permission to write repositories counts. The names are those of
// https://huggingface.co/docs/hub/security-tokens.
func TestWhoAmIFineGrained(t *testing.T) {
	scoped := func(perms string) string { return `{"global":[],"scoped":[{"permissions":[` + perms + `]}]}` }
	for _, tc := range []struct {
		name, fineGrained string
		canWrite          bool
	}{
		{"repository write", scoped(`"repo.content.read","repo.write"`), true},
		{"repository write in a second scope", `{"global":[],"scoped":[{"permissions":["repo.content.read"]},{"permissions":["repo.write"]}]}`, true},
		{"repository read", scoped(`"repo.content.read","repo.access.read"`), false},
		{"inference only", scoped(`"inference.serverless.write","inference.endpoints.write"`), false},
		{"discussions and posts", `{"global":["discussion.write","post.write"],"scoped":[]}`, false},
		{"nothing", `{}`, false},
		{"no details", `null`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newFakeHub(t, map[string]http.HandlerFunc{"GET /api/whoami-v2": func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"name":"alice","auth":{"accessToken":{"role":"fineGrained","fineGrained":%s}}}`, tc.fineGrained)
			}})
			info, err := c.WhoAmI(context.Background())
			if info.CanWrite != tc.canWrite || (err == nil) != tc.canWrite {
				t.Errorf("CanWrite = %v, err = %v, want %v", info.CanWrite, err, tc.canWrite)
			}
		})
	}
}
