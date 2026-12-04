package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// radianceSearchServer is radianceServer with a fake Hub tag search that
// counts its calls.
func radianceSearchServer(t *testing.T, list []huggingface.TaggedModel, err error) (*Server, *int) {
	t.Helper()
	s, _, _ := radianceServer(t)
	calls := 0
	s.radianceSearchFake = func(ctx context.Context, tag, query, sort string, limit int) ([]huggingface.TaggedModel, error) {
		calls++
		if tag != radianceHubTag || limit != radianceSearchLimit {
			t.Errorf("tag %q limit %d", tag, limit)
		}
		return list, err
	}
	return s, &calls
}

var radianceSearchList = []huggingface.TaggedModel{
	{ID: "StillDeadcode/qwen4-35b-a3b-iq8r-rtn", PipelineTag: "image-text-to-text", Downloads: 10, LastModified: time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC)},
	{ID: "someone/old-model", PipelineTag: "text-generation", LastModified: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)},
	{ID: "someone/pictures", PipelineTag: "text-to-image", Gated: true, LastModified: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)},
}

// Results mark starter repos and repos older than Radiance 2.0, narrow
// to a kind, and come from the cache on a second ask.
func TestRadianceModelSearch(t *testing.T) {
	s, calls := radianceSearchServer(t, radianceSearchList, nil)
	rec := radianceAPI(s, "GET", "/api/radiance/models/search?q=x&sort=downloads", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var rows []radianceSearchRow
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Starter != "qwen4-35b-a3b" || rows[0].Kind != "Chat, vision" || rows[0].OldFormat {
		t.Errorf("first row: %+v", rows)
	}
	if !rows[1].OldFormat || rows[1].Starter != "" || !rows[2].Gated || rows[2].OldFormat {
		t.Errorf("rows: %+v", rows)
	}

	rec = radianceAPI(s, "GET", "/api/radiance/models/search?q=x&sort=downloads&kind=image", "")
	rows = nil
	json.Unmarshal(rec.Body.Bytes(), &rows)
	if len(rows) != 1 || rows[0].Repo != "someone/pictures" {
		t.Errorf("image rows: %+v", rows)
	}
	if *calls != 1 {
		t.Errorf("%d Hub searches, want 1 (the second from the cache)", *calls)
	}

	body := radianceHTMX(s, "GET", "/api/radiance/models/search?q=x&sort=downloads", nil).Body.String()
	for _, want := range []string{"someone/old-model", "before Radiance 2.0", "Gated", "· starter", "/api/radiance/models/repo?repo=someone/pictures"} {
		if !strings.Contains(body, want) {
			t.Errorf("card lacks %q:\n%s", want, body)
		}
	}
}

func TestRadianceModelSearchError(t *testing.T) {
	s, _ := radianceSearchServer(t, nil, errors.New("offline"))
	rec := radianceAPI(s, "GET", "/api/radiance/models/search", "")
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "offline") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec := radianceHTMX(s, "GET", "/api/radiance/models/search?q=none", nil); rec.Code != http.StatusBadGateway {
		t.Errorf("htmx: %d", rec.Code)
	}
}

func TestRadianceModelSearchEmpty(t *testing.T) {
	s, _ := radianceSearchServer(t, nil, nil)
	body := radianceHTMX(s, "GET", "/api/radiance/models/search?q=zzz", nil).Body.String()
	if !strings.Contains(body, "No repos tagged radiance match") {
		t.Errorf("empty: %s", body)
	}
}
