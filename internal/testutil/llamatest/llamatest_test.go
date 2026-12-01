package llamatest

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func post(t *testing.T, url, body string) string {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func TestRouter(t *testing.T) {
	r := NewRouter(t, nil)
	if got := post(t, r.URL+"/models/load", `{"model":"m"}`); got != "" {
		t.Errorf("load answered %q", got)
	}
	resp, err := http.Get(r.URL + "/models")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !strings.Contains(string(b), `"data":[]`) {
		t.Errorf("/models = %s", b)
	}
	if got := post(t, r.URL+"/v1/chat/completions", `{"model":"m","max_tokens":5}`); got != Timings {
		t.Errorf("chat = %s", got)
	}
	bodies := r.Bodies()
	if len(bodies) != 1 || bodies[0]["model"] != "m" || bodies[0]["max_tokens"] != float64(5) {
		t.Errorf("bodies = %v", bodies)
	}
}

func TestRouterAnswer(t *testing.T) {
	r := NewRouter(t, func(_ *http.Request, body []byte) any {
		return Content("echo " + string(body))
	})
	got := post(t, r.URL+"/v1/chat/completions", `{"x":1}`)
	if !strings.Contains(got, `"content":"echo {\"x\":1}"`) {
		t.Errorf("chat = %s", got)
	}
}
