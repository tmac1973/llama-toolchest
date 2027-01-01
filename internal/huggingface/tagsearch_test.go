package huggingface

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// SearchTag asks for the tag, the name search, the author when there is one,
// the sort and the fields it reads (tags and file names too), and reads gated
// as false or as an approval kind.
func TestSearchTag(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		w.Write([]byte(`[
			{"id":"a/one","downloads":5,"likes":2,"pipeline_tag":"text-generation","gated":false,"lastModified":"2026-12-04T04:45:31.000Z","tags":["radiance","tp2"],"siblings":[{"rfilename":"README.md"},{"rfilename":"m-tp2.radiance.yaml"}]},
			{"id":"b/two","gated":"manual","createdAt":"2026-11-01T00:00:00.000Z"}
		]`))
	}))
	defer srv.Close()
	c := NewClient("")
	c.apiBase = srv.URL
	list, err := c.SearchTag(context.Background(), TagSearch{Tag: "radiance", Query: "qwen4", Sort: "bogus", Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	q, _ := url.ParseQuery(got)
	if q.Get("filter") != "radiance" || q.Get("search") != "qwen4" || q.Get("sort") != SortDownloads || q.Get("limit") != "50" || len(q["expand[]"]) != 8 || q.Has("author") {
		t.Errorf("query %s", got)
	}
	if len(list) != 2 || list[0].ID != "a/one" || list[0].Gated || list[0].Downloads != 5 || list[0].PipelineTag != "text-generation" || list[0].LastModified.IsZero() {
		t.Errorf("first: %+v", list)
	}
	if len(list[0].Tags) != 2 || len(list[0].Files) != 2 || list[0].Files[1] != "m-tp2.radiance.yaml" {
		t.Errorf("tags and files: %+v", list[0])
	}
	if !list[1].Gated || list[1].CreatedAt.IsZero() {
		t.Errorf("second: %+v", list[1])
	}

	if _, err := c.SearchTag(context.Background(), TagSearch{Tag: "radiance", Author: "StillDeadcode", Sort: SortRecent, Limit: 50}); err != nil {
		t.Fatal(err)
	}
	if q, _ := url.ParseQuery(got); q.Get("author") != "StillDeadcode" || q.Get("sort") != SortRecent || q.Has("search") {
		t.Errorf("query for an author: %s", got)
	}
}
