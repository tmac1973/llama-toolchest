package api

import (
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
// start with it.
func TestUIAgentOptionFromB12724(t *testing.T) {
	for v, want := range map[int]bool{0: true, 12724: true, 12774: true, 12723: false, 12600: false} {
		if got := (models.Target{Version: v}).UIAgentOption(); got != want {
			t.Errorf("version %d: got %v, want %v", v, got, want)
		}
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
