package api

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestSettingsPageJS runs the Settings page's environment filter, backup
// link, restore preview, eviction restart, and tab and search scripts
// against the DOM stub.
//
// Skipped when node isn't installed. `make js-test` runs it.
func TestSettingsPageJS(t *testing.T) {
	extracted, missing := extractFunctions(templateScripts(t, "settings.html"), []string{
		"filterEnvRows", "onEvictionRestart",
		"settingsTabOf", "settingsOpenHash", "settingsTextMatches", "settingsCardText", "settingsFind",
	})
	if len(missing) > 0 {
		t.Fatalf("functions not found in settings.html (renamed or removed?): %v", missing)
	}
	runNodeTest(t, map[string]string{
		"dom.js":      jsTestFile(t, "dom.js"),
		"settings.js": extracted,
		// The backup link and restore preview are anonymous blocks, run
		// whole once the test has built their elements.
		"backup.js":  scriptContaining(t, "settings.html", "backup-secrets"),
		"restore.js": scriptContaining(t, "settings.html", "restore-preview-msg"),
		"run.js":     jsTestFile(t, "settings_page_test.js"),
	})
}

// scriptContaining returns the one <script> block of a page template that
// contains marker, with its template actions replaced as templateScripts
// does.
func scriptContaining(t *testing.T, page, marker string) string {
	t.Helper()
	src := mustRead(t, filepath.Join("..", "..", "web", "templates", page))
	var found []string
	for _, b := range scriptBlock.FindAllStringSubmatch(src, -1) {
		if strings.Contains(b[1], marker) {
			found = append(found, templateAction.ReplaceAllString(b[1], "0"))
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s: %d <script> blocks contain %q, want 1", page, len(found), marker)
	}
	return found[0]
}
