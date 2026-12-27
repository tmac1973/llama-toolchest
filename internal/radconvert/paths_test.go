package radconvert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
)

// The converter's folder sits among the Radiance instances' folders, so
// no instance may have its name.
func TestConvertDataDirIsNoInstanceName(t *testing.T) {
	dir := ConvertDataDir("data")
	if got, want := filepath.Dir(dir), filepath.Dir(radiance.ConfigDir("data", "x")); got != want {
		t.Fatalf("the converter's folder is in %s, the instances' folders in %s", got, want)
	}
	if err := radiance.CheckNewID(filepath.Base(dir)); err == nil {
		t.Errorf("a Radiance instance may be named %q", filepath.Base(dir))
	}
}

func TestPromoteStagedOutputAndValidation(t *testing.T) {
	modelsDir := t.TempDir()
	stageDir := StagingDir(modelsDir, "j1")
	if err := os.MkdirAll(stageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stageDir, "demo-iq4r.rad"), []byte("RADPAYLOAD"), 0o644); err != nil {
		t.Fatal(err)
	}

	rel, size, err := PromoteStagedOutput(modelsDir, "j1", "demo-model", "demo-iq4r.rad", "blk.*.w rtn codes=i4\n")
	if err != nil {
		t.Fatalf("PromoteStagedOutput: %v", err)
	}
	if rel != "local--demo-model/demo-iq4r.rad" || size != 10 {
		t.Errorf("got rel=%q size=%d", rel, size)
	}
	if _, err := os.Stat(filepath.Join(modelsDir, "rad", rel)); err != nil {
		t.Errorf("promoted .rad missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(modelsDir, "rad", "local--demo-model", "demo-iq4r.recipe")); err != nil {
		t.Errorf("provenance .recipe missing: %v", err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Errorf("staging dir was not cleaned up")
	}

	// Reject path traversal & bad extensions.
	for _, bad := range [][2]string{
		{"../evil", "ok.rad"},
		{".hidden", "ok.rad"},
		{"ok", "../evil.rad"},
		{"ok", "notrad.bin"},
		{"ok", ".hidden.rad"},
	} {
		if err := ValidateOutputNames(bad[0], bad[1]); err == nil {
			t.Errorf("ValidateOutputNames(%q, %q) succeeded, want error", bad[0], bad[1])
		}
	}
}

func TestCheckDiskSpaceAndMounts(t *testing.T) {
	base := t.TempDir()
	modelsDir := filepath.Join(base, "models")
	dataDir := filepath.Join(base, "data")
	os.MkdirAll(modelsDir, 0o755)
	os.MkdirAll(dataDir, 0o755)

	res, err := CheckDiskSpace(modelsDir, dataDir, DiskRequirement{ModelsBytes: 1024, DataBytes: 1024})
	if err != nil || !res.SameFilesystem {
		t.Fatalf("CheckDiskSpace small: res=%+v err=%v", res, err)
	}
	if _, err := CheckDiskSpace(modelsDir, dataDir, DiskRequirement{ModelsBytes: 1 << 60}); err == nil || !strings.Contains(err.Error(), "not enough free") {
		t.Errorf("huge DiskRequirement err = %v", err)
	}

	// Host placement mount check: only staging is RW, source/recipe/calib are RO.
	p := radiance.Placement{Mode: radiance.PlaceHost, DataDir: dataDir, ModelsDir: modelsDir}
	src := filepath.Join(modelsDir, "rad", "org--m")
	cal := CalibDir(dataDir, "c1")
	os.MkdirAll(src, 0o755)
	os.MkdirAll(cal, 0o755)
	mounts, err := ConvertMounts(p, src, "", RecipesDir(dataDir), cal, "", StagingDir(modelsDir, "j2"))
	if err != nil {
		t.Fatalf("ConvertMounts: %v", err)
	}
	rwCount := 0
	for _, m := range mounts {
		if !m.ReadOnly {
			rwCount++
			if m.Target != StagingDir(modelsDir, "j2") {
				t.Errorf("unexpected RW mount: %+v", m)
			}
		}
	}
	if rwCount != 1 {
		t.Errorf("rwCount = %d, want 1", rwCount)
	}
	if got := ContainerUser(radiance.Placement{KeepGroups: true}); got != "0:0" {
		t.Errorf("rootless podman ContainerUser = %q, want 0:0", got)
	}
	if ContainerUser(radiance.Placement{KeepGroups: false}) == "" {
		t.Errorf("docker/rootful ContainerUser should be uid:gid")
	}
}

func TestDiskReserveAndUnknownFreeSpace(t *testing.T) {
	dir := t.TempDir()
	if n := freeBytes(filepath.Join(dir, "missing")); n != -1 {
		t.Errorf("free space of a missing folder = %d, want -1 for unknown", n)
	}
	res, err := CheckDiskSpace(dir, dir, DiskRequirement{})
	if err != nil || res.ModelsAvailBytes <= 0 {
		t.Skipf("this disk is full or cannot be read: %+v, %v", res, err)
	}
	// It fits, but it takes half of what must stay free.
	need := res.ModelsAvailBytes - huggingface.DiskSafetyMarginBytes/2
	if _, err := CheckDiskSpace(dir, dir, DiskRequirement{ModelsBytes: need}); err == nil || !strings.Contains(err.Error(), "must stay free") {
		t.Errorf("err = %v, want the reserve of a download", err)
	}
}

func TestLogsAndCorporaArePrivate(t *testing.T) {
	g := newRunnerRig(t)
	// An older version made these folders open to all.
	for _, dir := range []string{LogsDir(g.dataDir), CorporaDir(g.dataDir)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	corpus, err := SaveCustomCorpus(g.dataDir, g.store, "corpus-1", "c", CorpusCustom, []byte(`{"prompt":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	builtin, _, err := ResolveCorpusPath(g.dataDir, g.store, GeneralCorpusID)
	if err != nil {
		t.Fatal(err)
	}
	g.Start()
	id := g.enqueue(g.job()).ID
	g.waitFor(id, JobStatusCompleted)
	for path, want := range map[string]os.FileMode{
		LogsDir(g.dataDir): 0o700, JobLogPath(g.dataDir, id): 0o600,
		CorporaDir(g.dataDir): 0o700, corpus.Path: 0o600, builtin: 0o600,
	} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s has mode %o, want %o", path, got, want)
		}
	}
}
