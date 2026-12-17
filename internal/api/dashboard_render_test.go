package api

import (
	"bytes"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/web"
)

func renderDashboardCards(t *testing.T, data dashboardCardsData) string {
	t.Helper()
	var buf bytes.Buffer
	if err := testTemplates(t).ExecuteTemplate(&buf, "dashboard_cards", data); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// The copy buttons swap their icon for a check mark and back from their
// data-icon attributes. Those hold the icons as escaped markup written
// out by hand in the template, so they must stay the same as the icons
// drawn on the button.
func TestDashboardCopyButtonIcons(t *testing.T) {
	out := renderDashboardCards(t, dashboardCardsData{APIURL: "http://h/v1"})
	tmpl := testTemplates(t)
	icon := func(name string) string {
		var b bytes.Buffer
		if err := tmpl.ExecuteTemplate(&b, name, nil); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	attr := func(name string) string {
		m := regexp.MustCompile(` ` + name + `="([^"]*)"`).FindStringSubmatch(out)
		if m == nil {
			t.Fatalf("no %s attribute in:\n%s", name, out)
		}
		return html.UnescapeString(m[1])
	}
	if got, want := attr("data-icon"), icon("icon_copy"); got != want {
		t.Errorf("data-icon = %q, want icon_copy %q", got, want)
	}
	if got, want := attr("data-icon-check"), icon("icon_check"); got != want {
		t.Errorf("data-icon-check = %q, want icon_check %q", got, want)
	}
	if !strings.Contains(out, `data-copy="http://h/v1" onclick="copyFromButton(this)">`+icon("icon_copy")+`</button>`) {
		t.Errorf("endpoint copy button does not carry the URL and the copy icon:\n%s", out)
	}
}

// The chat link appears only when the external URL names a host, and
// the model rows show the load button only for an idle model. The
// buttons and the name are inline, so no whitespace may come between
// them: it would show as a gap.
func TestDashboardCardsRows(t *testing.T) {
	out := renderDashboardCards(t, dashboardCardsData{APIURL: "/v1"})
	if strings.Contains(out, "Open Chat UI") {
		t.Error("chat link shown with no chat URL")
	}
	if !strings.Contains(out, `<div class="available-models-scroll"><p>None</p></div>`) {
		t.Errorf("no models should read None:\n%s", out)
	}

	out = renderDashboardCards(t, dashboardCardsData{
		APIURL:  "http://h:8080/v1",
		ChatURL: "http://h:5000",
		Available: []availableModelRow{
			{ID: `a&"b`, PublicName: "idle-model", Tooltip: "t"},
			{ID: "c", PublicName: "loaded-model", State: "loaded"},
		},
	})
	if !strings.Contains(out, `<p><a href="http://h:5000" target="_blank">Open Chat UI →</a></p>`) {
		t.Errorf("chat link missing:\n%s", out)
	}
	if !strings.Contains(out, `hx-put="/api/models/a&amp;&#34;b/activate"`) {
		t.Errorf("load button missing or its model ID not escaped once:\n%s", out)
	}
	if strings.Count(out, `title="Load into VRAM"`) != 1 {
		t.Error("only the idle model should offer the load button")
	}
	for _, want := range []string{
		`<div class="available-model-row" title="t"><button type="button" class="action-icon" title="Load into VRAM"`,
		`</button><code>idle-model</code></div>`,
		`<span class="action-icon-placeholder">&nbsp;</span><button`,
		`</button><code>loaded-model</code> <mark style="padding:0 0.3rem;font-size:0.65rem;">loaded</mark></div>`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

// Embedding and reranking models follow the chat models, each under its
// own heading, and a heading appears only when its section has a model.
func TestDashboardCardsKindSections(t *testing.T) {
	out := renderDashboardCards(t, dashboardCardsData{
		APIURL:    "/v1",
		Reranking: []availableModelRow{{ID: "r", PublicName: "rerank-model"}},
	})
	if strings.Contains(out, "<p>None</p>") {
		t.Error("a served reranker should not read None")
	}
	if strings.Contains(out, ">Embedding</div>") {
		t.Error("Embedding heading shown with no embedding model")
	}
	if strings.Contains(out, ">Speech</div>") || strings.Contains(out, ">Decision</div>") {
		t.Error("Speech or Decision heading shown with no such model")
	}
	if got := (dashboardCardsData{Decision: []availableModelRow{{ID: "d"}}}).ServedCount(); got != 1 {
		t.Errorf("ServedCount = %d with one decision model, want 1", got)
	}

	out = renderDashboardCards(t, dashboardCardsData{
		APIURL: "/v1",
		Speech: []availableModelRow{{ID: "s", PublicName: "tts-model"}},
	})
	if strings.Contains(out, "<p>None</p>") || !strings.Contains(out, "<code>tts-model</code>") {
		t.Errorf("a served speech model alone should be listed:\n%s", out)
	}
	if got := (dashboardCardsData{Speech: []availableModelRow{{ID: "s"}}}).ServedCount(); got != 1 {
		t.Errorf("ServedCount = %d with one speech model, want 1", got)
	}

	out = renderDashboardCards(t, dashboardCardsData{
		APIURL:    "/v1",
		Available: []availableModelRow{{ID: "c", PublicName: "chat-model"}},
		Embedding: []availableModelRow{{ID: "e", PublicName: "embed-model", State: "loaded"}},
		Reranking: []availableModelRow{{ID: "r", PublicName: "rerank-model"}},
		Speech:    []availableModelRow{{ID: "s", PublicName: "tts-model"}},
		Decision:  []availableModelRow{{ID: "d", PublicName: "clef-model"}},
	})
	var last int
	for _, want := range []string{
		"<code>chat-model</code>",
		">Embedding</div>",
		"<code>embed-model</code>",
		">Reranking</div>",
		"<code>rerank-model</code>",
		">Speech</div>",
		"<code>tts-model</code>",
		">Decision</div>",
		"<code>clef-model</code>",
	} {
		i := strings.Index(out, want)
		if i < last {
			t.Fatalf("%q missing or out of order in:\n%s", want, out)
		}
		last = i
	}
	if !strings.Contains(out, `hx-put="/api/models/r/activate"`) {
		t.Error("an idle reranker should offer the load button")
	}
}

// The cards are re-rendered every few seconds; the Available Models list
// keeps its scroll position across that instead of jumping to the top.
func TestServerPageKeepsAvailableModelsScroll(t *testing.T) {
	page, err := web.Templates.ReadFile("templates/server.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`addEventListener('htmx:beforeSwap'`,
		`t.id !== 'dashboard-cards'`,
		`list.scrollTop = availableModelsScroll`,
	} {
		if !strings.Contains(string(page), want) {
			t.Errorf("server.html lacks %q", want)
		}
	}
}
