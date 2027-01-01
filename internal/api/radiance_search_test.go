package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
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
	s.tagSearchFake = func(ctx context.Context, tag, query, sort string, limit int) ([]huggingface.TaggedModel, error) {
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
	{ID: "someone/pictures", PipelineTag: "text-to-image", Gated: true, LastModified: time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC),
		Tags: []string{"radiance", "TP4", "mtp"}, Files: []string{"conf/serve-tp2.yaml", "model-mtp.rad", "x-tp1-mtp.recipe"}},
}

// A repo states its tp in a tag or a file name; a curated model adds its own.
// "mtp" is not a tp.
func TestRadianceRepoTPs(t *testing.T) {
	cases := []struct {
		m          huggingface.TaggedModel
		curatedTPs []int
		want       []int
	}{
		{huggingface.TaggedModel{Tags: []string{"mtp", "radiance"}, Files: []string{"a-mtp.rad", "stock-mtp-A.jsonl"}}, nil, nil},
		{huggingface.TaggedModel{Tags: []string{"tp4"}}, nil, []int{4}},
		{huggingface.TaggedModel{Files: []string{"q-iq8r-tp2.radiance.yaml", "q-iq4r-tp1.radiance.yaml", "tp2.radiance-flashnext.yaml"}}, nil, []int{1, 2}},
		{huggingface.TaggedModel{Files: []string{"stp3.yaml", "tp0.yaml"}}, []int{2}, []int{2}},
	}
	for i, c := range cases {
		if got := radianceRepoTPs(c.m, c.curatedTPs); !slices.Equal(got, c.want) {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

// tp= keeps only the repos that state that tp; a curated model repo states
// its curated model's tp.
func TestRadianceModelSearchTP(t *testing.T) {
	s, _ := radianceSearchServer(t, radianceSearchList, nil)
	get := func(tp string) []radianceSearchRow {
		var rows []radianceSearchRow
		json.Unmarshal(radianceAPI(s, "GET", "/api/radiance/models/search?tp="+tp, "").Body.Bytes(), &rows)
		return rows
	}
	if rows := get("2"); len(rows) != 2 || rows[0].Curated == "" || !slices.Equal(rows[0].TP, []int{2}) || !slices.Equal(rows[1].TP, []int{1, 2, 4}) {
		t.Errorf("tp 2: %+v", rows)
	}
	if rows := get("1"); len(rows) != 1 || rows[0].Repo != "someone/pictures" {
		t.Errorf("tp 1: %+v", rows)
	}
	if rows := get("8"); len(rows) != 0 {
		t.Errorf("tp 8: %+v", rows)
	}
	if rows := get(""); len(rows) != 3 || len(rows[1].TP) != 0 {
		t.Errorf("any tp: %+v", rows)
	}
	body := radianceHTMX(s, "GET", "/api/radiance/models/search?tp=2", nil).Body.String()
	for _, want := range []string{"tp 1, 2, 4", "Only repos that state tp 2", "Choose Any tp"} {
		if !strings.Contains(body, want) {
			t.Errorf("card lacks %q:\n%s", want, body)
		}
	}
	body = radianceHTMX(s, "GET", "/api/radiance/models/search?tp=8", nil).Body.String()
	if !strings.Contains(body, "and state tp 8") {
		t.Errorf("empty: %s", body)
	}
}

// Results mark curated model repos and repos older than Radiance 2.0, narrow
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
	if len(rows) != 3 || rows[0].Curated != "qwen4-35b-a3b" || rows[0].Kind != "Chat, vision" || rows[0].OldFormat {
		t.Errorf("first row: %+v", rows)
	}
	if !rows[1].OldFormat || rows[1].Curated != "" || !rows[2].Gated || rows[2].OldFormat {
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
	for _, want := range []string{"someone/old-model", "before Radiance 2.0", "Gated", "· curated model", "/api/radiance/models/repo?repo=someone/pictures"} {
		if !strings.Contains(body, want) {
			t.Errorf("card lacks %q:\n%s", want, body)
		}
	}
}

// A repo with a format of radiance-ktq in its name says so. The owner's name
// does not count.
func TestRadianceRepoPlugins(t *testing.T) {
	for repo, want := range map[string]string{
		"ktquant/nemochonk-nano-95B-a7b-preview-uncensored-ktq": "radiance-ktq",
		"o/Qwen4-35B-KTQ-4bit":           "radiance-ktq",
		"o/glm_5.3.exl3":                 "radiance-ktq",
		"o/model-exl3-4.0bpw":            "radiance-ktq",
		"o/exl3":                         "radiance-ktq",
		"o/ktq.v2":                       "radiance-ktq",
		"o/mktq-model":                   "",
		"o/model-ktquant":                "",
		"o/exl30":                        "",
		"ktq/model-iq8r":                 "",
		"my-exl3-models/model":           "",
		"StillDeadcode/minicpm5-2b-iq8r": "",
	} {
		if got := radianceRepoPlugins(repo); got != want {
			t.Errorf("%s: %q, want %q", repo, got, want)
		}
	}
}

func TestRadianceModelSearchPlugins(t *testing.T) {
	s, _ := radianceSearchServer(t, []huggingface.TaggedModel{{ID: "o/model-ktq"}, {ID: "ktq/model"}}, nil)
	const note = `>needs radiance-ktq</span>`
	page := radianceHTMX(s, "GET", "/api/radiance/models/search", nil).Body.String()
	if n := strings.Count(page, note); n != 1 || strings.Index(page, note) > strings.Index(page, "ktq/model<") {
		t.Errorf("%d notes, want one on the first repo:\n%s", n, page)
	}
	body := radianceAPI(s, "GET", "/api/radiance/models/search", "").Body.String()
	if strings.Count(body, `"plugins":"radiance-ktq"`) != 1 || strings.Count(body, `"plugins"`) != 1 {
		t.Errorf("JSON: %s", body)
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
