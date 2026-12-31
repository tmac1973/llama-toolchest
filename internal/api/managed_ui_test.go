package api

import (
	"cmp"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// What the tests of the managed engines' pages share.

// pageAnswer sends a request as the Server page does, and wants the status
// code and each text in the answer. No answer may have the key of the
// instances, "remote-key".
func pageAnswer(t *testing.T, s *Server, method, path string, form url.Values, code int, texts ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	s.buildRouter().ServeHTTP(rec, htmxReq(method, path, form))
	if rec.Code != code {
		t.Fatalf("%s %s: %d %s\nwant %d", method, path, rec.Code, rec.Body, code)
	}
	body := html.UnescapeString(rec.Body.String())
	for _, text := range texts {
		if !strings.Contains(body, text) {
			t.Fatalf("%s %s has no %q:\n%s", method, path, text, body)
		}
	}
	if strings.Contains(body, "remote-key") {
		t.Errorf("%s %s shows the API key:\n%s", method, path, body)
	}
	return rec
}

var (
	formTemplate = regexp.MustCompile(`(?s)<template.*?</template>`)
	formField    = regexp.MustCompile(`(?s)<input ([^>]*)>|<select ([^>]*)>(.*?)</select>|<textarea ([^>]*)>(.*?)</textarea>`)
	fieldAttr    = regexp.MustCompile(`([\w-]+)="([^"]*)"`)
	pickedOption = regexp.MustCompile(`<option value="([^"]*)"[^>]* selected`)
	firstOption  = regexp.MustCompile(`<option value="([^"]*)"`)
	savePoll     = regexp.MustCompile(`hx-get="(/api/\w+/instances/save/[0-9a-f]+)"`)
)

// submitted is what a browser sends for the dialog in page: the fields as
// they are shown, without the template of a new row.
func submitted(t *testing.T, page string) url.Values {
	t.Helper()
	form := url.Values{}
	for _, m := range formField.FindAllStringSubmatch(formTemplate.ReplaceAllString(page, ""), -1) {
		attrs := map[string]string{}
		for _, a := range fieldAttr.FindAllStringSubmatch(m[1]+m[2]+m[4], -1) {
			attrs[a[1]] = html.UnescapeString(a[2])
		}
		switch {
		case m[2] != "":
			picked := pickedOption.FindStringSubmatch(m[3])
			if picked == nil {
				picked = firstOption.FindStringSubmatch(m[3])
			}
			if picked != nil {
				form.Add(attrs["name"], html.UnescapeString(picked[1]))
			}
		case m[4] != "":
			// A browser sends line ends as CR LF.
			form.Add(attrs["name"], strings.ReplaceAll(html.UnescapeString(m[5]), "\n", "\r\n"))
		case attrs["type"] == "checkbox":
			if strings.HasSuffix(m[1], " checked") {
				form.Add(attrs["name"], cmp.Or(attrs["value"], "on"))
			}
		default:
			form.Add(attrs["name"], attrs["value"])
		}
	}
	return form
}

// pageSave sends a dialog, follows the progress of the save to its end, and
// gives the last answer.
func pageSave(t *testing.T, s *Server, method, path string, form url.Values, texts ...string) *httptest.ResponseRecorder {
	t.Helper()
	rec := pageAnswer(t, s, method, path, form, http.StatusOK)
	testutil.Eventually(t, func() bool {
		poll := savePoll.FindStringSubmatch(rec.Body.String())
		if poll == nil {
			return true
		}
		rec = pageAnswer(t, s, "GET", poll[1], nil, http.StatusOK)
		return false
	}, "the save never ended")
	for _, text := range texts {
		if body := html.UnescapeString(rec.Body.String()); !strings.Contains(body, text) {
			t.Fatalf("the save ended without %q:\n%s", text, body)
		}
	}
	return rec
}
