package api

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// lateRadFile is a .rad file with its strings at the end, as some real ones
// have them.
func lateRadFile(arch, quant string) []byte {
	out := bigRadFile(arch, quant, 1<<20)
	binary.LittleEndian.PutUint64(out[8:], uint64(len(out)))
	return out
}

const radPartSize = 1 << 20

// radParts cuts a file as "split -b 1M -d" does: m.rad.part-00 and so on.
func radParts(file []byte) map[string][]byte {
	out := map[string][]byte{}
	i := 0
	for part := range slices.Chunk(file, radPartSize) {
		out[fmt.Sprintf("m.rad.part-%02d", i)] = part
		i++
	}
	return out
}

// partsServer is needsServer whose repo o/r also gives downloads, and lists
// the real hashes of its files.
func partsServer(t *testing.T, files map[string][]byte) (*Server, *rangeHub) {
	t.Helper()
	s, _, hub := needsServer(t, files)
	publish(s, hub, files)
	cfg := s.cfgCopy()
	s.downloader = huggingface.NewDownloader(s.cfg.DataDir, cfg.ModelsPath(), "")
	s.downloader.SetHashStore(s.hashes)
	s.downloader.RegisterProvider(modelsource.SourceHuggingFace, huggingface.Provider{
		URL: func(repo, file string) string { return s.presets.HFBase + "/" + repo + "/resolve/main/" + file },
	})
	t.Cleanup(func() { testutil.Eventually(t, s.downloader.Idle, "the downloads did not end") })
	return s, hub
}

// publish replaces the files of the repo o/r.
func publish(s *Server, hub *rangeHub, files map[string][]byte) {
	var list []modelsource.RepoFile
	hub.mu.Lock()
	hub.files = map[string][]byte{}
	for name, body := range files {
		hub.files["o/r/"+name] = body
		list = append(list, modelsource.RepoFile{Path: name, Size: int64(len(body)), SHA256: sha256Hex(string(body))})
	}
	hub.mu.Unlock()
	s.hfRepoFake = &hfFake{files: map[string][]modelsource.RepoFile{"o/r": list}}
}

const (
	partsJSON  = `{"repo":"o/r","file":"m.rad"}`
	partsQuery = "repo=o/r&file=m.rad"
	partsRepo  = "/api/radiance/models/repo?repo=o/r"
)

// getParts downloads m.rad and waits for it.
func getParts(t *testing.T, s *Server) {
	t.Helper()
	if rec := radianceAPI(s, "POST", "/api/radiance/models/download", partsJSON); rec.Code != http.StatusOK {
		t.Fatalf("download: %d %s", rec.Code, rec.Body)
	}
	waitParts(t, s)
}

func waitParts(t *testing.T, s *Server) {
	t.Helper()
	testutil.EventuallyMsg(t, func() bool { return radianceDownloadState(t, s, partsQuery).State == downloadDone },
		func() string { return fmt.Sprintf("%+v", radianceDownloadState(t, s, partsQuery)) })
}

// The parts are one model in the list, with its whole size and the labels
// from wherever the file has them, and the download makes that one file.
func TestRadiancePartsListAndDownload(t *testing.T) {
	file := lateRadFile("qwen4", "ktq")
	files := radParts(file)
	files["SHA256SUMS"] = []byte("sums")
	s, _ := partsServer(t, files)

	page := radianceHTMX(s, "GET", partsRepo, nil).Body.String()
	wantTexts(t, page, []string{"<code>m.rad</code>", ">5 parts</small>", "Download (4.0 MiB)", "file=m.rad"}, []string{"part-0", "no .rad files"})
	body := radianceAPI(s, "GET", partsRepo, "").Body.String()
	wantTexts(t, body, []string{`"file":"m.rad"`, `"parts":5`, fmt.Sprintf(`"size_bytes":%d`, len(file))}, []string{"part-0", "problem"})
	wantTexts(t, needNote(t, s, "m.rad"), []string{"needs radiance-ktq"}, nil)
	if got := getNeed(t, s, "m.rad"); got.Arch != "qwen4" || got.Quant != "ktq" {
		t.Errorf("needs: %+v", got)
	}

	getParts(t, s)
	dir := filepath.Join(s.radModelsDir(), "o--r")
	if got, err := os.ReadFile(filepath.Join(dir, "m.rad")); err != nil || !bytes.Equal(got, file) {
		t.Errorf("the file has %d bytes, %v; want the %d of the whole", len(got), err, len(file))
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the folder has %v", entries)
	}
	if n, ok := radiance.ModelNeed(s.cfg.ModelsPath(), "o--r/m.rad"); !ok || n.Arch != "qwen4" {
		t.Errorf("the model on the disk needs %+v, %v", n, ok)
	}
	// A repo that loses a part later does not hide that the model is here.
	delete(files, "m.rad.part-01")
	publish(s, &rangeHub{}, files)
	s.hfRepoCache.Set("o/r@main", s.hfRepoFake.(*hfFake).files["o/r"])
	wantTexts(t, radianceHTMX(s, "GET", partsRepo, nil).Body.String(), []string{">Downloaded</ins>"}, []string{"lacks"})
}

// Parts that make no model are refused with the reason, and nothing starts.
func TestRadiancePartsRefused(t *testing.T) {
	whole := lateRadFile("qwen4", "ktq")
	for name, tc := range map[string]struct {
		change func(files map[string][]byte)
		// inList is set when the names alone show the problem, so the list
		// has it. In the other cases the note beside the file has it.
		inList bool
		want   string
	}{
		"a gap":          {func(f map[string][]byte) { delete(f, "m.rad.part-02") }, true, "The repo lacks part 02."},
		"no last part":   {func(f map[string][]byte) { delete(f, "m.rad.part-04") }, false, "The parts in the repo are 4194304 bytes together, but the model is 4194310 bytes."},
		"no first part":  {func(f map[string][]byte) { delete(f, "m.rad.part-00") }, false, "m.rad.part-01 does not start like a .rad file"},
		"half a part":    {func(f map[string][]byte) { f["m.rad.part-04"] = f["m.rad.part-04"][:3] }, false, "A part is missing, or an upload is not complete."},
		"too many parts": {func(f map[string][]byte) { f["m.rad.part-05"] = make([]byte, radPartSize) }, false, "The parts in the repo are 5.0 MiB together, but the model is 4.0 MiB."},
	} {
		t.Run(name, func(t *testing.T) {
			files := radParts(whole)
			tc.change(files)
			s, _ := partsServer(t, files)

			rec := radianceAPI(s, "POST", "/api/radiance/models/download", partsJSON)
			if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("download: %d %s, want %q", rec.Code, rec.Body, tc.want)
			}
			if len(s.radianceDLs.all()) != 0 || len(s.downloader.ListActive()) != 0 {
				t.Error("a download started")
			}
			if _, err := os.Stat(filepath.Join(s.radModelsDir(), "o--r")); !os.IsNotExist(err) {
				t.Errorf("the model's folder is there: %v", err)
			}

			page := radianceHTMX(s, "GET", partsRepo, nil).Body.String()
			if got := strings.Contains(page, tc.want); got != tc.inList {
				t.Errorf("the list has the reason: %v, want %v", got, tc.inList)
			}
			if got := strings.Contains(page, ">Download ("); got == tc.inList {
				t.Errorf("the list has a button: %v", got)
			}
			wantTexts(t, needNote(t, s, "m.rad"), []string{"the parts are not complete", tc.want}, nil)
			if got := getNeed(t, s, "m.rad"); !strings.Contains(got.Problem, tc.want) || got.Arch != "" {
				t.Errorf("needs: %+v", got)
			}
		})
	}
}

// A host that does not answer is no fault of the parts.
func TestRadiancePartsHostRefuses(t *testing.T) {
	s, hub := partsServer(t, radParts(lateRadFile("qwen4", "ktq")))
	hub.refuse = http.StatusServiceUnavailable
	rec := radianceAPI(s, "POST", "/api/radiance/models/download", partsJSON)
	if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "the header of m.rad.part-00 could not be read") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if note := needNote(t, s, "m.rad"); note != "" {
		t.Errorf("note %q", note)
	}
	hub.mu.Lock()
	hub.refuse = 0
	hub.mu.Unlock()
	getParts(t, s)
}

// A file of another format version downloads, as a whole one does, and the
// note says that Radiance does not load it.
func TestRadiancePartsFormat(t *testing.T) {
	file := radiancetest.RadFileVersion(1)
	s, _ := partsServer(t, map[string][]byte{"m.rad.part0": file[:100], "m.rad.part1": file[100:]})
	wantTexts(t, needNote(t, s, "m.rad"), []string{"format 1: Radiance 2 does not load it"}, nil)
	getParts(t, s)
}

// The disk needs room for the model once, less what is there already.
func TestRadiancePartsDiskSpace(t *testing.T) {
	file := lateRadFile("qwen4", "ktq")
	s, _ := partsServer(t, radParts(file))
	files, err := s.radianceTargetFiles(t.Context(), radianceTarget{Repo: "o/r", File: "m.rad"})
	if err != nil {
		t.Fatal(err)
	}
	root := s.radModelsDir()
	if got := missingBytes(root, wantedFiles("o/r", files)); got != int64(len(file)) {
		t.Errorf("missing %d bytes, want %d", got, len(file))
	}
	f := &radUpdateFixture{s: s, root: root}
	f.put(t, "o--r/m.rad.part", string(file[:radPartSize+5]))
	if got := missingBytes(root, wantedFiles("o/r", files)); got != int64(len(file)-radPartSize-5) {
		t.Errorf("missing %d bytes beside an unfinished file, want %d", got, len(file)-radPartSize-5)
	}
}

// A download that a restart stopped starts again by itself, from the
// unfinished file.
func TestRadiancePartsAfterRestart(t *testing.T) {
	file := lateRadFile("qwen4", "ktq")
	s, _ := partsServer(t, radParts(file))
	f := &radUpdateFixture{s: s, root: s.radModelsDir()}
	f.put(t, "o--r/m.rad.part", string(file[:2*radPartSize+7]))
	if v := radianceDownloadState(t, s, partsQuery+fmt.Sprintf("&size=%d", len(file))); v.State != downloadUnfinished || v.Percent != 50 {
		t.Errorf("before: %+v", v)
	}
	owner := encodeDownloadOwner(downloadOwner{Kind: ownerRadiance, Target: &radianceTarget{Repo: "o/r", File: "m.rad"}})
	s.resumeInterruptedDownloads([]huggingface.Interrupted{{ID: "x", ModelID: "o/r", Filename: "m.rad", Owners: []string{owner}}})
	waitParts(t, s)
	if f.read(t, "o--r/m.rad") != string(file) {
		t.Error("the file is not the whole one")
	}
}

// Update compares the file with the repo's parts, also one that the user put
// together, and downloads a changed model as one file again.
func TestRadiancePartsUpdate(t *testing.T) {
	const rel = "o--r/m.rad"
	file := lateRadFile("qwen4", "ktq")
	s, hub := partsServer(t, radParts(file))
	f := &radUpdateFixture{s: s, root: s.radModelsDir()}
	f.put(t, rel, string(file))
	if v := f.check(t, rel); v.State != "ready" || len(v.Changed) != 0 {
		t.Errorf("a file put together by hand: %+v", v)
	}
	if _, ok := s.hashes.LookupParts(filepath.Join(f.root, rel), []int64{radPartSize, radPartSize, radPartSize, radPartSize, int64(len(file) - 4*radPartSize)}); !ok {
		t.Error("the hashes of the parts are not kept")
	}

	// A part with the same size and other content.
	changed := slices.Clone(file)
	changed[radPartSize+9] = 'x'
	publish(s, hub, radParts(changed))
	v := f.check(t, rel)
	if v.State != "ready" || changedPaths(v) != "m.rad" || v.Changed[0].SizeBytes != int64(len(file)) {
		t.Fatalf("after a change: %+v", v)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/models/update?path="+url.QueryEscape(rel), ""); rec.Code != http.StatusOK {
		t.Fatalf("update: %d %s", rec.Code, rec.Body)
	}
	testutil.Eventually(t, func() bool { return f.read(t, rel) == string(changed) }, "the update did not arrive")
	testutil.Eventually(t, s.downloader.Idle, "the update did not end")
	if v := f.check(t, rel); v.State != "ready" || len(v.Changed) != 0 {
		t.Errorf("after the update: %+v", v)
	}

	// Parts that are not complete are no update.
	for name, want := range map[string]string{"m.rad.part-02": "The repo lacks part 02.", "m.rad.part-04": "A part is missing"} {
		parts := radParts(changed)
		delete(parts, name)
		publish(s, hub, parts)
		if v := f.check(t, rel); v.State != "failed" || !strings.Contains(v.Error, want) || !strings.Contains(v.Error, "The copy on disk stays.") {
			t.Errorf("without %s: %+v", name, v)
		}
	}
	if f.read(t, rel) != string(changed) {
		t.Error("the file on the disk changed")
	}
}
