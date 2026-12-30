package api

import (
	"net/url"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/backup"
	"github.com/tmac1973/llama-toolchest/internal/config"
	"github.com/tmac1973/llama-toolchest/internal/coredump"
)

// The switch saves and works at once, without a restart of toolchest, and
// a save of another setting leaves it.
func TestCoreDumpsSwitch(t *testing.T) {
	t.Cleanup(func() { coredump.Allow(false) })
	s := newSettingsServer(t, &config.Config{LlamaPort: 8080, ListenAddr: ":3000"})
	check := func(step string, want bool) {
		t.Helper()
		if s.cfg.CoreDumps != want || coredump.Allowed() != want {
			t.Errorf("%s: saved %v, in force %v, want %v", step, s.cfg.CoreDumps, coredump.Allowed(), want)
		}
	}
	putSettingsForm(s, url.Values{"core_dumps_touched": {"1"}, "core_dumps": {"on"}})
	check("switch on", true)
	putSettingsForm(s, url.Values{"auto_start_touched": {"1"}})
	check("another setting", true)
	putSettingsForm(s, url.Values{"core_dumps_touched": {"1"}})
	check("switch off", false)

	on := true
	changed, err := s.restoreDeps().ApplySettings(backup.Settings{CoreDumps: &on})
	if err != nil || len(changed) != 1 || changed[0] != "core_dumps" {
		t.Errorf("restore: changed %v, %v", changed, err)
	}
	check("restore", true)
}
