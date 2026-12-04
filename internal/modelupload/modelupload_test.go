package modelupload

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanFolder(t *testing.T) {
	good := map[string]string{
		"unsloth--Qwen3.5-27B-GGUF": "unsloth--Qwen3.5-27B-GGUF",
		"unsloth/Qwen3.5-27B-GGUF":  "unsloth--Qwen3.5-27B-GGUF",
		" my-merge ":                "my-merge",
		"my_model.v2":               "my_model.v2",
	}
	for in, want := range good {
		got, err := CleanFolder(in)
		if err != nil || got != want {
			t.Errorf("CleanFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", ".hidden", "..", "a/b/c", "a b", "gen-models", "Fork-Models", "rad", "a\\b", "ü", strings.Repeat("x", 201)} {
		if _, err := CleanFolder(in); !errors.Is(err, ErrBadRequest) {
			t.Errorf("CleanFolder(%q) = %v; want a bad request", in, err)
		}
	}
}

func TestCleanPath(t *testing.T) {
	for _, p := range []string{"m.gguf", "Q4_K_M/m-00001-of-00002.gguf", "a/b/MTP/x.GGUF", "My Model.gguf"} {
		if _, err := CleanPath(p); err != nil {
			t.Errorf("CleanPath(%q) = %v", p, err)
		}
	}
	for _, p := range []string{"", "/abs.gguf", "../x.gguf", "a/../x.gguf", "./x.gguf", "a//x.gguf", ".x.gguf", "x.safetensors", "a\\x.gguf", "a/b/c/d/x.gguf", "x\n.gguf"} {
		if _, err := CleanPath(p); !errors.Is(err, ErrBadRequest) {
			t.Errorf("CleanPath(%q) = %v; want a bad request", p, err)
		}
	}
}

func TestRole(t *testing.T) {
	cases := map[string]string{
		"m-Q4_K_M.gguf":         RoleModel,
		"mmproj-F16.gguf":       RoleProjector,
		"MTP/m-MTP-Q8_0.gguf":   RoleMTP,
		"Q4/mtp/m.gguf":         RoleMTP,
		"Qwen-MTP-Q4_K_M.gguf":  RoleModel, // runnable self-speculation model
		"sub/mmproj-model.gguf": RoleProjector,
	}
	for p, want := range cases {
		if got := Role(p); got != want {
			t.Errorf("Role(%q) = %q; want %q", p, got, want)
		}
	}
}

func write(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, bytes.Repeat([]byte("x"), n), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlanStatuses(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	folder := "org--Model-GGUF"
	md := filepath.Join(dir, folder)
	write(t, filepath.Join(md, "same.gguf"), 10)
	write(t, filepath.Join(md, "other.gguf"), 5)
	write(t, filepath.Join(md, "half.gguf"+Suffix), 4)
	write(t, filepath.Join(md, "big-00002-of-00003.gguf"), 3) // on disk already

	plan, err := s.Plan("org/Model-GGUF", []File{
		{"new.gguf", 10},
		{"same.gguf", 10},
		{"other.gguf", 10},
		{"half.gguf", 10},
		{"big-00001-of-00003.gguf", 3},
		{"big-00003-of-00003.gguf", 3},
		{"q6-00001-of-00003.gguf", 3},
		{"q6-00003-of-00003.gguf", 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Folder != folder || plan.ModelID != "org/Model-GGUF" {
		t.Errorf("folder %q, model %q", plan.Folder, plan.ModelID)
	}
	want := map[string]struct {
		status string
		offset int64
	}{
		"new.gguf":                {StatusNew, 0},
		"same.gguf":               {StatusDone, 0},
		"other.gguf":              {StatusConflict, 0},
		"half.gguf":               {StatusResume, 4},
		"big-00001-of-00003.gguf": {StatusNew, 0},
		"big-00003-of-00003.gguf": {StatusNew, 0},
		"q6-00001-of-00003.gguf":  {StatusSkipped, 0},
		"q6-00003-of-00003.gguf":  {StatusSkipped, 0},
	}
	for _, e := range plan.Files {
		w := want[e.Path]
		if e.Status != w.status || e.Offset != w.offset {
			t.Errorf("%s: status %q offset %d; want %q %d", e.Path, e.Status, e.Offset, w.status, w.offset)
		}
		if e.Status == StatusSkipped && !strings.Contains(e.Note, "part 2 of 3") {
			t.Errorf("%s: note %q", e.Path, e.Note)
		}
	}
	// new 10 + half 6 + big 3+3
	if plan.ToSend != 22 {
		t.Errorf("ToSend = %d; want 22", plan.ToSend)
	}
}

func TestPlanRefusesBadInput(t *testing.T) {
	s := New(t.TempDir())
	cases := [][]File{
		nil,
		{{"a.gguf", 0}},
		{{"a.gguf", 1}, {"a.gguf", 1}},
		{{"../a.gguf", 1}},
	}
	for _, files := range cases {
		if _, err := s.Plan("org--m", files); !errors.Is(err, ErrBadRequest) {
			t.Errorf("Plan(%v) = %v; want a bad request", files, err)
		}
	}
}

func TestWriteResumeFinish(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	data := []byte("0123456789")
	n, err := s.Write("org--m", "Q4/m.gguf", 0, 10, bytes.NewReader(data[:4]))
	if err != nil || n != 4 {
		t.Fatalf("first chunk: %d, %v", n, err)
	}
	// A chunk from the wrong place is refused with the right offset.
	_, err = s.Write("org--m", "Q4/m.gguf", 6, 10, bytes.NewReader(data[6:]))
	var off *OffsetError
	if !errors.As(err, &off) || off.Have != 4 {
		t.Fatalf("wrong offset: %v", err)
	}
	// The scan must not see a half file.
	if _, err := os.Stat(filepath.Join(dir, "org--m", "Q4", "m.gguf")); err == nil {
		t.Fatal("final file exists before Finish")
	}
	if _, err := s.Finish("org--m", []File{{"Q4/m.gguf", 10}}); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("Finish of a half file = %v", err)
	}
	n, err = s.Write("org--m", "Q4/m.gguf", 4, 10, bytes.NewReader(data[4:]))
	if err != nil || n != 10 {
		t.Fatalf("second chunk: %d, %v", n, err)
	}
	if got := s.Partials(); len(got) != 1 || got[0].Folder != "org--m" || got[0].Path != "Q4/m.gguf" || got[0].Bytes != 10 {
		t.Fatalf("Partials = %+v", got)
	}
	moved, err := s.Finish("org--m", []File{{"Q4/m.gguf", 10}})
	if err != nil || moved != 1 {
		t.Fatalf("Finish: %d, %v", moved, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "org--m", "Q4", "m.gguf"))
	if err != nil || string(got) != string(data) {
		t.Fatalf("final file %q, %v", got, err)
	}
	if len(s.Partials()) != 0 {
		t.Error("partial left after Finish")
	}
	// Finishing again changes nothing; writing again is refused.
	if moved, err := s.Finish("org--m", []File{{"Q4/m.gguf", 10}}); err != nil || moved != 0 {
		t.Errorf("second Finish: %d, %v", moved, err)
	}
	if _, err := s.Write("org--m", "Q4/m.gguf", 0, 10, bytes.NewReader(data)); !errors.Is(err, ErrBadRequest) {
		t.Errorf("write over a finished file = %v", err)
	}
}

func TestWriteRefusesTooMuch(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.Write("org--m", "m.gguf", 0, 3, bytes.NewReader([]byte("12345"))); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("oversize chunk = %v", err)
	}
	fi, err := os.Stat(filepath.Join(dir, "org--m", "m.gguf"+Suffix))
	if err != nil || fi.Size() != 0 {
		t.Errorf("oversize chunk left %v bytes, %v", fi.Size(), err)
	}
}

func TestFinishIsAllOrNothing(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if _, err := s.Write("org--m", "a-00001-of-00002.gguf", 0, 2, bytes.NewReader([]byte("ab"))); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Write("org--m", "a-00002-of-00002.gguf", 0, 2, bytes.NewReader([]byte("a"))); err != nil {
		t.Fatal(err)
	}
	_, err := s.Finish("org--m", []File{{"a-00001-of-00002.gguf", 2}, {"a-00002-of-00002.gguf", 2}})
	if !errors.Is(err, ErrBadRequest) {
		t.Fatalf("Finish = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "org--m", "a-00001-of-00002.gguf")); err == nil {
		t.Error("the complete part was moved while the other was not ready")
	}
}

func TestLinksAreRefused(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dir, "org--m")); err != nil {
		t.Skip("no symlinks:", err)
	}
	s := New(dir)
	if _, err := s.Write("org--m", "m.gguf", 0, 1, bytes.NewReader([]byte("x"))); !errors.Is(err, ErrBadRequest) {
		t.Fatalf("write through a link = %v", err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("a file was written outside the models directory")
	}
}

func TestDiscardAndAppFolders(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	write(t, filepath.Join(dir, "org--m", "m.gguf"+Suffix), 3)
	write(t, filepath.Join(dir, "gen-models", "x", "y.gguf"+Suffix), 3)
	if got := s.Partials(); len(got) != 1 {
		t.Fatalf("Partials = %+v; the gen-models file must be skipped", got)
	}
	if err := s.Discard("org--m", []string{"m.gguf", "never.gguf"}); err != nil {
		t.Fatal(err)
	}
	if len(s.Partials()) != 0 {
		t.Error("Discard left the file")
	}
	if _, err := os.Stat(filepath.Join(dir, "org--m")); err == nil {
		t.Error("Discard left the empty model folder")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Error("Discard removed the models directory")
	}

	// A folder that still holds a model stays.
	write(t, filepath.Join(dir, "org--k", "keep.gguf"), 3)
	write(t, filepath.Join(dir, "org--k", "Q4", "x.gguf"+Suffix), 3)
	if err := s.Discard("org--k", []string{"Q4/x.gguf"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "org--k", "Q4")); err == nil {
		t.Error("the empty subfolder stayed")
	}
	if _, err := os.Stat(filepath.Join(dir, "org--k", "keep.gguf")); err != nil {
		t.Error("Discard touched a finished model")
	}
}
