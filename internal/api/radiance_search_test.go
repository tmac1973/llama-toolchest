package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
)

// radianceSearchServer is radianceServer with a fake Hub tag search that
// keeps what it was asked for.
func radianceSearchServer(t *testing.T, list []huggingface.TaggedModel, err error) (*Server, *[]huggingface.TagSearch) {
	t.Helper()
	s, _, _ := radianceServer(t)
	var asked []huggingface.TagSearch
	s.tagSearchFake = func(_ context.Context, ts huggingface.TagSearch) ([]huggingface.TaggedModel, error) {
		if ts.Tag != radianceHubTag || ts.Limit != radianceSearchLimit {
			t.Errorf("asked for %+v", ts)
		}
		asked = append(asked, ts)
		return list, err
	}
	return s, &asked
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
	if !strings.Contains(body, "No repos tagged radiance state tp 8.") {
		t.Errorf("empty: %s", body)
	}
}

// Results mark curated model repos, narrow to a kind, and come from the cache
// on a second ask. The age of a repo says nothing about its format.
func TestRadianceModelSearch(t *testing.T) {
	s, asked := radianceSearchServer(t, radianceSearchList, nil)
	rec := radianceAPI(s, "GET", "/api/radiance/models/search?q=x&sort=downloads", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var rows []radianceSearchRow
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 || rows[0].Curated != "qwen4-35b-a3b" || rows[0].Kind != "Chat, vision" {
		t.Errorf("first row: %+v", rows)
	}
	if rows[1].Curated != "" || !rows[2].Gated {
		t.Errorf("rows: %+v", rows)
	}
	if strings.Contains(rec.Body.String(), "old_format") {
		t.Errorf("JSON: %s", rec.Body)
	}

	rec = radianceAPI(s, "GET", "/api/radiance/models/search?q=x&sort=downloads&kind=image", "")
	rows = nil
	json.Unmarshal(rec.Body.Bytes(), &rows)
	if len(rows) != 1 || rows[0].Repo != "someone/pictures" {
		t.Errorf("image rows: %+v", rows)
	}
	if len(*asked) != 1 {
		t.Errorf("Hub searches %+v, want 1 (the second from the cache)", *asked)
	}

	body := radianceHTMX(s, "GET", "/api/radiance/models/search?q=x&sort=downloads", nil).Body.String()
	wantTexts(t, body, []string{"/old-model</a>", "Gated", "· curated model", "/api/radiance/models/repo?repo=someone/pictures"},
		[]string{"Radiance 2.0", "may not load", "more matches"})
}

// author= asks the Hub for one publisher's repos. Without it, or with the
// empty one of the form, the search is of all publishers.
func TestRadianceModelSearchAuthor(t *testing.T) {
	s, asked := radianceSearchServer(t, radianceSearchList, nil)
	for _, query := range []string{"q=x", "q=x&author=", "q=x&author=StillDeadcode", "q=x&author=StillDeadcode", "q=x&author=a.b_c-9"} {
		if rec := radianceAPI(s, "GET", "/api/radiance/models/search?"+query, ""); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", query, rec.Code, rec.Body)
		}
	}
	var authors []string
	for _, ts := range *asked {
		if ts.Query != "x" {
			t.Errorf("asked for %+v", ts)
		}
		authors = append(authors, ts.Author)
	}
	// Each publisher has its own place in the cache.
	if !slices.Equal(authors, []string{"", "StillDeadcode", "a.b_c-9"}) {
		t.Errorf("asked for the authors %q", authors)
	}

	*asked = nil
	for _, author := range []string{"../x", "a/b", "-a", "a b", "a&search=b", "é"} {
		path := "/api/radiance/models/search?author=" + url.QueryEscape(author)
		rec := radianceAPI(s, "GET", path, "")
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "is not a Hugging Face user or organisation.") {
			t.Errorf("%q: %d %s", author, rec.Code, rec.Body)
		}
		if rec := radianceHTMX(s, "GET", path, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("%q in the page: %d %s", author, rec.Code, rec.Body)
		}
	}
	if len(*asked) != 0 {
		t.Errorf("asked the Hub for %+v", *asked)
	}
}

// The card opens with the models of Radiance's author: the filter shows them
// as chosen, and the first search is for them.
func TestRadianceCatalogAuthor(t *testing.T) {
	s, _, _ := radianceServer(t)
	page := radianceHTMX(s, "GET", "/api/radiance/models/catalog", nil).Body.String()
	wantTexts(t, page, []string{
		`<option value="StillDeadcode" selected>StillDeadcode (author of Radiance)</option>`,
		`<option value="">All publishers</option>`,
		`hx-get="/api/radiance/models/search?sort=lastModified&author=StillDeadcode" hx-trigger="load"`,
		`change from:#radiance-search-author`,
	}, nil)
}

// A click on a publisher's name shows only that publisher. The name of the
// publisher shown is plain text.
func TestRadianceModelSearchPublisherButton(t *testing.T) {
	s, _ := radianceSearchServer(t, radianceSearchList, nil)
	const stillDeadcode, someone = `onclick="radiancePublisher(&#34;StillDeadcode&#34;)">StillDeadcode</button><a href="https://huggingface.co/StillDeadcode/qwen4-35b-a3b-iq8r-rtn" target="_blank" rel="noopener">/qwen4-35b-a3b-iq8r-rtn</a>`,
		`onclick="radiancePublisher(&#34;someone&#34;)">someone</button><a `
	page := radianceHTMX(s, "GET", "/api/radiance/models/search", nil).Body.String()
	wantTexts(t, page, []string{stillDeadcode, someone}, []string{"Search all publishers"})
	page = radianceHTMX(s, "GET", "/api/radiance/models/search?author=someone", nil).Body.String()
	wantTexts(t, page, []string{stillDeadcode, `<span>someone<a href="https://huggingface.co/someone/old-model"`}, []string{someone})
}

// A search that one answer of the Hub cannot hold says how to narrow it.
func TestRadianceModelSearchFull(t *testing.T) {
	s, _ := radianceSearchServer(t, slices.Repeat(radianceSearchList[1:2], radianceSearchLimit), nil)
	wantTexts(t, radianceHTMX(s, "GET", "/api/radiance/models/search", nil).Body.String(),
		[]string{"more matches than one search reads (500). Type a name, or choose a publisher, to narrow the search."}, nil)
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
	if n := strings.Count(page, note); n != 1 || strings.Index(page, note) > strings.Index(page, ">/model<") {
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

// An empty answer says what the search was for, and a search of one
// publisher offers the same one in all.
func TestRadianceModelSearchEmpty(t *testing.T) {
	s, _ := radianceSearchServer(t, nil, nil)
	const all = `onclick="radiancePublisher('')">Search all publishers</button>`
	for query, want := range map[string]string{
		"":                    "No repos tagged radiance.",
		"q=zzz":               "No repos tagged radiance match “zzz”.",
		"q=zzz&tp=2":          "No repos tagged radiance match “zzz” and state tp 2.",
		"kind=image&q=zzz":    "No image repos tagged radiance match “zzz”.",
		"kind=<b>":            "No repos tagged radiance.",
		"author=o":            "No repos of o.",
		"author=o&q=zzz":      "No repos of o match “zzz”.",
		"author=o&tp=2":       "No repos of o state tp 2.",
		"author=o&kind=audio": "No audio repos of o.",
	} {
		body := radianceHTMX(s, "GET", "/api/radiance/models/search?"+query, nil).Body.String()
		if !strings.Contains(body, "<small>"+want+"</small>") || strings.Contains(body, all) != strings.Contains(query, "author") {
			t.Errorf("%s: want %q:\n%s", query, want, body)
		}
	}
}
