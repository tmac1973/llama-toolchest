package api

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/benchmark"
	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/forks"
	"github.com/tmac1973/llama-toolchest/internal/models"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// writeQwenTTSProjector writes a Qwen3-TTS speech projector, including
// the generator type that marks the model speech-only even when the
// weights carry a chat template.
func writeQwenTTSProjector(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	str := func(s string) {
		binary.Write(&buf, binary.LittleEndian, uint64(len(s)))
		buf.WriteString(s)
	}
	buf.WriteString("GGUF")
	binary.Write(&buf, binary.LittleEndian, uint32(3))
	binary.Write(&buf, binary.LittleEndian, uint64(0))
	binary.Write(&buf, binary.LittleEndian, uint64(4))
	str("general.architecture")
	binary.Write(&buf, binary.LittleEndian, uint32(8))
	str("clip")
	str("clip.has_gen_audio_encoder")
	binary.Write(&buf, binary.LittleEndian, uint32(7))
	buf.WriteByte(1)
	str("clip.gen.audio.projector_type")
	binary.Write(&buf, binary.LittleEndian, uint32(8))
	str("qwen3tts_gen")
	str("clip.has_audio_encoder")
	binary.Write(&buf, binary.LittleEndian, uint32(7))
	buf.WriteByte(1)
	path := filepath.Join(t.TempDir(), "mmproj.gguf")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// addNewerForkBuild records a second Avalon build, ranked above the one
// forkInstanceServer made, with its own binary.
func addNewerForkBuild(t *testing.T, s *Server) {
	t.Helper()
	dir := s.cfg.DataDir
	records := fmt.Sprintf(`[
		{"id":"avalon-ad2c6e7-rocm","project":"avalon","profile":"rocm","git_ref":"x","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","binary_path":%q,"commit_count":1},
		{"id":"avalon-newer-rocm","project":"avalon","profile":"rocm","git_ref":"y","git_sha":"89abcdef0123456789abcdef0123456789abcdef","status":"success","binary_path":%q,"commit_count":5}]`,
		filepath.Join(dir, "llama-server"), filepath.Join(dir, "llama-server-newer"))
	if err := os.WriteFile(filepath.Join(dir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(dir)
}

// A running fork instance is described by its set and by the build whose
// binary it runs, even when a newer build exists. Once it stops, the
// build is the one a start would pick.
func TestForkBenchInfo(t *testing.T) {
	s, _ := runningFork(t)
	addNewerForkBuild(t, s)
	f, _ := findFork("avalon")
	spec, _ := f.Set("iq3ks")

	info, err := s.forkBenchInfo("qwen-next")
	if err != nil {
		t.Fatal(err)
	}
	e := info.Engine
	if e.Kind != string(benchmark.TargetFork) || e.Instance != "qwen-next" || e.ForkID != "avalon" || e.Name != f.Name || e.Model != "qwen-next" {
		t.Errorf("engine = %+v", e)
	}
	if info.DisplayName != spec.Name+" · qwen-next" || info.HFRepoID != spec.Repo || info.ServedName != "qwen-next" {
		t.Errorf("names = %q, repo %q, served %q", info.DisplayName, info.HFRepoID, info.ServedName)
	}
	if info.Build.ID != "avalon-ad2c6e7-rocm" {
		t.Errorf("running build = %q, want the one whose binary runs", info.Build.ID)
	}
	if info.Speech {
		t.Error("a curated chat set was marked as speech-only")
	}

	inst, _ := s.forks.Instance("qwen-next")
	s.forkMgr.Stop("qwen-next")
	testutil.Eventually(t, func() bool { return !s.forkMgr.IsActive("qwen-next") }, "instance did not stop")
	if b := s.forkRunningBuild("avalon", inst); b == nil || b.ID != "avalon-newer-rocm" {
		t.Errorf("stopped instance build = %+v, want the newest", b)
	}
}

// A fork pointed at a speech-only router model is measured with a
// speech request, even when that model keeps a chat template.
func TestForkBenchInfoSpeechOnly(t *testing.T) {
	s, _ := forkInstanceServer(t)
	if err := s.registry.Add(&models.Model{
		ID: "tts", ModelID: "moonbox-dev/Qwen3-TTS", Filename: "q.gguf",
		FilePath: "/m/q.gguf", HasChatTemplate: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.registry.SetConfig("tts", &models.ModelConfig{Enabled: true, MmprojPath: writeQwenTTSProjector(t)}); err != nil {
		t.Fatal(err)
	}
	if err := s.forks.AddInstance(forks.Instance{ID: "tts-fork", ForkID: "llamampere", ModelID: "tts", GPU: 0, Port: 1}); err != nil {
		t.Fatal(err)
	}
	info, err := s.forkBenchInfo("tts-fork")
	if err != nil {
		t.Fatal(err)
	}
	if !info.Speech {
		t.Error("speech-only router model was not marked")
	}
}

func TestForkBenchInfoRefusals(t *testing.T) {
	s, _ := forkInstanceServer(t)
	if _, err := s.forkBenchInfo("nope"); err == nil || !strings.Contains(err.Error(), `fork instance "nope" does not exist`) {
		t.Errorf("unknown instance: %v", err)
	}
	s.cfg.ForksEnabled = false
	if _, err := s.forkBenchInfo("nope"); err == nil || !strings.Contains(err.Error(), "forks are off") {
		t.Errorf("forks off: %v", err)
	}
}

// A fork instance runs its curated set, or a router model it was given.
func TestForkInstanceModel(t *testing.T) {
	s, _ := forkInstanceServer(t)
	f, _ := findFork("avalon")
	spec, _ := f.Set("iq3ks")
	if name, repo := s.forkInstanceModel(f, forks.Instance{SetID: "iq3ks"}); name != spec.Name || repo != spec.Repo {
		t.Errorf("curated set: %q %q", name, repo)
	}
	if err := s.registry.Add(&models.Model{ID: "big", ModelID: "org/Big-GGUF", Filename: "big.gguf"}); err != nil {
		t.Fatal(err)
	}
	if name, repo := s.forkInstanceModel(f, forks.Instance{ModelID: "big"}); name != models.ShortModelName("big") || repo != "org/Big-GGUF" {
		t.Errorf("router model: %q %q", name, repo)
	}
	// A router model that is gone still has a name, but no repo.
	if name, repo := s.forkInstanceModel(f, forks.Instance{ModelID: "gone"}); name != models.ShortModelName("gone") || repo != "" {
		t.Errorf("missing router model: %q %q", name, repo)
	}
	if name, repo := s.forkInstanceModel(f, forks.Instance{SetID: "nope"}); name != "nope" || repo != "" {
		t.Errorf("unknown set: %q %q", name, repo)
	}
}

// Cells are named before they have a run: a deleted instance, or forks
// not loaded, keeps the target's own ID.
func TestInstanceCellLabels(t *testing.T) {
	s, _ := forkInstanceServer(t)
	if err := s.forks.AddInstance(forks.Instance{ID: "f1", ForkID: "avalon", SetID: "iq3ks", GPU: 1, Port: 1}); err != nil {
		t.Fatal(err)
	}
	f, _ := findFork("avalon")
	spec, _ := f.Set("iq3ks")
	cases := []struct {
		id, model, engine string
	}{
		{"fork:f1", spec.Name + " · f1", f.Name + " · f1"},
		{"fork:deleted", "deleted", "fork · deleted"},
		{"radiance:main/minicpm", "minicpm · main", "Radiance · main"},
		{"org--m.gguf", "org--m.gguf", "llama.cpp"},
	}
	for _, c := range cases {
		if model, engine := s.instanceCellLabels(benchmark.ParseTarget(c.id)); model != c.model || engine != c.engine {
			t.Errorf("%s: %q, %q; want %q, %q", c.id, model, engine, c.model, c.engine)
		}
	}
	s.forks = nil
	if model, engine := s.instanceCellLabels(benchmark.ParseTarget("fork:f1")); model != "f1" || engine != "fork · f1" {
		t.Errorf("forks not loaded: %q, %q", model, engine)
	}
}
