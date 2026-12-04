package huggingface

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// SearchTag asks for the tag, the name search, the sort and the fields
// it reads, and reads gated as false or as an approval kind.
func TestSearchTag(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		w.Write([]byte(`[
			{"id":"a/one","downloads":5,"likes":2,"pipeline_tag":"text-generation","gated":false,"lastModified":"2026-12-04T04:45:31.000Z"},
			{"id":"b/two","gated":"manual","createdAt":"2026-11-01T00:00:00.000Z"}
		]`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.apiBase = srv.URL
	list, err := c.SearchTag(context.Background(), "radiance", "qwen4", "bogus", 50)
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(got)
	if q.Get("filter") != "radiance" || q.Get("search") != "qwen4" || q.Get("sort") != SortDownloads || q.Get("limit") != "50" || len(q["expand[]"]) != 6 {
		t.Errorf("query %s", got)
	}
	if len(list) != 2 || list[0].ID != "a/one" || list[0].Gated || list[0].Downloads != 5 || list[0].PipelineTag != "text-generation" || list[0].LastModified.IsZero() {
		t.Errorf("first: %+v", list)
	}
	if !list[1].Gated || list[1].CreatedAt.IsZero() {
		t.Errorf("second: %+v", list[1])
	}
}
