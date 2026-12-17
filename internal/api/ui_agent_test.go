package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/backup"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/models"
)

// The switch saves on and off, and a save of another setting leaves it.
func TestUIAgentSwitchSaves(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	putSettingsForm(s, url.Values{"ui_agent_touched": {"1"}, "ui_agent": {"on"}})
	if !s.cfg.UIAgent {
		t.Fatal("switch on did not save")
	}
	putSettingsForm(s, url.Values{"auto_start_touched": {"1"}})
	if !s.cfg.UIAgent {
		t.Error("another setting's save turned agent mode off")
	}
	putSettingsForm(s, url.Values{"ui_agent_touched": {"1"}})
	if s.cfg.UIAgent {
		t.Error("switch off did not save")
	}
}

// A backup carries the switch, and a restore applies it.
func TestUIAgentBackupRestores(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	on := true
	if _, err := s.restoreDeps().ApplySettings(backup.Settings{UIAgent: &on}); err != nil {
		t.Fatal(err)
	}
	if !s.cfg.UIAgent {
		t.Error("restore did not turn agent mode on")
	}
}

// --ui-agent is in llama-server from b12724; an older router would not
// start with it. From b13110 llama-server ignores it, so toolchest stops
// passing it. A build of unknown version counts as current.
func TestUIAgentOptionFromB12724ToB13109(t *testing.T) {
	for v, want := range map[int]bool{0: false, 12600: false, 12723: false, 12724: true, 12774: true, 13109: true, 13110: false, 13368: false} {
		if got := (models.Target{Version: v}).UIAgentOption(); got != want {
			t.Errorf("version %d: UIAgentOption %v, want %v", v, got, want)
		}
	}
	for v, want := range map[int]bool{0: true, 12724: false, 13109: false, 13110: true} {
		if got := (models.Target{Version: v}).UIAgentIgnored(); got != want {
			t.Errorf("version %d: UIAgentIgnored %v, want %v", v, got, want)
		}
	}
}

// On a build that ignores --ui-agent the switch is greyed out, keeps the
// saved state, and the card says to use Enable MCP in Llama Chat.
func TestUIAgentCardOnIgnoringBuild(t *testing.T) {
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000", UIAgent: true})
	rec := httptest.NewRecorder()
	s.handleSettingsPage(rec, httptest.NewRequest("GET", "/settings", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("settings page: %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{"b13110", "Enable MCP", `name="ui_agent"`} {
		if !strings.Contains(body, want) {
			t.Errorf("settings page missing %q", want)
		}
	}
	i := strings.Index(body, `name="ui_agent"`)
	if sw := body[i : i+120]; !strings.Contains(sw, "checked") || !strings.Contains(sw, "disabled") {
		t.Errorf("switch should be checked and disabled: %s", sw)
	}
}

// The card shows the saved state, and says so when the active build is
// too old to use it.
func TestUIAgentCardRenders(t *testing.T) {
	out := renderSettings(t, false, false)
	for _, want := range []string{`id="llama-chat"`, `name="ui_agent_touched"`, `name="ui_agent"`, "b12724"} {
		if !strings.Contains(out, want) {
			t.Errorf("settings page missing %q", want)
		}
	}
}
