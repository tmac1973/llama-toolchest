package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// projectBuildsServer returns a test server whose builder holds one
// successful build of each project.
func projectBuildsServer(t *testing.T) *Server {
	t.Helper()
	s := newTestServer(t)
	dir := s.cfg.DataDir
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	records := `[
	  {"id":"b9000-rocm","profile":"rocm","git_ref":"b9000","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","commit_count":9000},
	  {"id":"sd-master-1000-abc-rocm","project":"stable-diffusion.cpp","profile":"rocm","git_ref":"master-1000-abc","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","commit_count":99999,"has_web_ui":true},
	  {"id":"ace-master-rocm","project":"acestep.cpp","profile":"rocm","git_ref":"master","git_sha":"0123456789abcdef0123456789abcdef01234567","status":"success","commit_count":300}
	]`
	if err := os.WriteFile(filepath.Join(dir, "config", "builds.json"), []byte(records), 0o644); err != nil {
		t.Fatal(err)
	}
	s.builder = builder.NewBuilder(dir)
	return s
}

// The router must never run an sd or ace build, even when one is named
// explicitly as the active build.
func TestResolveBuildIgnoresOtherProjects(t *testing.T) {
	s := projectBuildsServer(t)
	if got := s.resolveBuild("sd-master-1000-abc-rocm"); got == nil || got.ID != "b9000-rocm" {
		t.Errorf("resolveBuild(sd build) = %v, want the llama.cpp build", got)
	}
	if got := s.resolveBuild(""); got == nil || got.ID != "b9000-rocm" {
		t.Errorf("resolveBuild(\"\") = %v, want b9000-rocm", got)
	}
}

func TestResolveBackendBuild(t *testing.T) {
	s := projectBuildsServer(t)
	if got := s.resolveBackendBuild("sd", ""); got == nil || got.ID != "sd-master-1000-abc-rocm" {
		t.Errorf("sd = %v", got)
	}
	if got := s.resolveBackendBuild("ace", "ace-master-rocm"); got == nil || got.ID != "ace-master-rocm" {
		t.Errorf("ace by ID = %v", got)
	}
	// A build of the wrong project is not used even when named.
	if got := s.resolveBackendBuild("sd", "b9000-rocm"); got == nil || got.ID != "sd-master-1000-abc-rocm" {
		t.Errorf("sd with a llama.cpp ID = %v, want the newest sd build", got)
	}
	if got := s.resolveBackendBuild("whisper", ""); got != nil {
		t.Errorf("unknown kind = %v, want nil", got)
	}
}

func TestBuildsListShowsAllProjects(t *testing.T) {
	s := projectBuildsServer(t)
	req := httptest.NewRequest("GET", "/api/builds", nil)
	req.Header.Set("HX-Request", "true")
	rec := httptest.NewRecorder()
	s.handleListBuilds(rec, req)
	for _, id := range []string{"b9000-rocm", "sd-master-1000-abc-rocm", "ace-master-rocm"} {
		if !strings.Contains(rec.Body.String(), id) {
			t.Errorf("builds table lacks %s", id)
		}
	}
}

// The flag preview applies the project's own switches, as the build does.
func TestProfileOptionsPreviewPerProject(t *testing.T) {
	s := newTestServer(t)
	get := func(query string) string {
		req := httptest.NewRequest("GET", "/api/builds/options?"+query, nil)
		req.Header.Set("HX-Request", "true")
		rec := httptest.NewRecorder()
		s.handleProfileOptions(rec, req)
		return rec.Body.String()
	}

	sd := get("project=stable-diffusion.cpp&profile=cuda")
	if !strings.Contains(sd, "-DSD_CUDA=ON") || strings.Contains(sd, "LLAMA_OPENSSL") {
		t.Errorf("sd.cpp cuda preview lacks SD_CUDA or still has LLAMA_OPENSSL:\n%s", sd)
	}
	if !strings.Contains(sd, "SD_SERVER_BUILD_FRONTEND") {
		t.Error("sd.cpp preview lacks the web UI switch")
	}
	llama := get("profile=cuda")
	if strings.Contains(llama, "SD_CUDA") || !strings.Contains(llama, "LLAMA_OPENSSL") {
		t.Errorf("llama.cpp preview changed:\n%s", llama)
	}
	if cpu := get("project=acestep.cpp&profile=cpu"); !strings.Contains(cpu, "can only be built with the rocm, cuda, vulkan, metal profiles") {
		t.Errorf("acestep.cpp cpu preview lacks the profile warning:\n%s", cpu)
	}
}

func TestBuildsPageProjectPickerOnlyWhenEnabled(t *testing.T) {
	noROCm(t)
	s := newTestServer(t)
	render := func() string {
		rec := httptest.NewRecorder()
		s.handleBuildsPage(rec, httptest.NewRequest("GET", "/builds", nil))
		return rec.Body.String()
	}
	off := render()
	for _, p := range []string{"trellis.cpp", "skin-tokens.cpp"} {
		if strings.Contains(off, p) {
			t.Errorf("%s shown while generation backends are off", p)
		}
	}
	if strings.Contains(off, `id="build-project"`) {
		t.Error("project picker shown while generation backends are off")
	}
	s.cfg.GenerationEnabled = true
	on := render()
	for _, want := range []string{`id="build-project"`, `value="stable-diffusion.cpp"`, `data-backends="rocm,cuda,vulkan,metal"`, `value="acestep.cpp"`, `value="trellis.cpp"`, `value="skin-tokens.cpp"`} {
		if !strings.Contains(on, want) {
			t.Errorf("project picker lacks %s", want)
		}
	}
}

// noROCm makes the Builds page see a machine with the CPU backend only,
// so no patch set is offered.
func noROCm(t *testing.T) {
	t.Helper()
	withBackends(t, builder.Backend{Name: "cpu", Available: true})
}

// withBackends makes the Builds page see these build backends.
func withBackends(t *testing.T, backends ...builder.Backend) {
	t.Helper()
	orig := buildsPageBackends
	buildsPageBackends = func() []builder.Backend { return backends }
	t.Cleanup(func() { buildsPageBackends = orig })
}

// A trellis.cpp version older than v0.9.1 is refused with the reason, and
// no build record is created for it.
func TestTriggerBuildOldTrellis(t *testing.T) {
	s := newTestServer(t)
	req := httptest.NewRequest("POST", "/api/builds", strings.NewReader(`{"project":"trellis.cpp","profile":"cuda","git_ref":"v0.8.1"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := serve(s, req)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "v0.9.1 or newer") {
		t.Errorf("HTTP %d: %s", rec.Code, rec.Body)
	}
	if builds := s.builder.ListAll(); len(builds) != 0 {
		t.Errorf("a refused build left records: %+v", builds)
	}
}

// triggerBuild sends a build request as JSON.
func triggerBuild(s *Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/builds", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return serve(s, req)
}

// skin-tokens.cpp is built at one commit. Any other ref is refused with
// the reason, and no build record is created for it.
func TestTriggerBuildSkinTokensOtherRef(t *testing.T) {
	s := newTestServer(t)
	for _, ref := range []string{"main", "v0.1.0", "37b2828a1c5f4d3e2b1a0f9e8d7c6b5a49382716"} {
		rec := triggerBuild(s, `{"project":"skin-tokens.cpp","profile":"cuda","git_ref":"`+ref+`"}`)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "built at commit 43aac7b only") {
			t.Errorf("%s: HTTP %d: %s", ref, rec.Code, rec.Body)
		}
	}
	if builds := s.builder.ListAll(); len(builds) != 0 {
		t.Errorf("a refused build left records: %+v", builds)
	}
}

// A second skin-tokens.cpp build while one is being prepared gets HTTP
// 409. The fake git makes the first one wait at its clone and then fail.
func TestTriggerBuildSkinTokensBusy(t *testing.T) {
	s := newTestServer(t)
	dir := t.TempDir()
	open, waiting := filepath.Join(dir, "open"), filepath.Join(dir, "waiting")
	for name, body := range map[string]string{
		"git":   "touch '" + waiting + "'\nwhile [ ! -e '" + open + "' ]; do sleep 0.01; done\nexit 1\n",
		"cmake": "exit 1\n",
		"ninja": "exit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	const body = `{"project":"skin-tokens.cpp","profile":"cuda"}`
	first := make(chan int, 1)
	go func() { first <- triggerBuild(s, body).Code }()
	testutil.Eventually(t, func() bool {
		_, err := os.Stat(waiting)
		return err == nil
	}, "the first build did not start")
	if rec := triggerBuild(s, body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "wait for that build to end") {
		t.Errorf("second build: HTTP %d: %s", rec.Code, rec.Body)
	}
	if err := os.WriteFile(open, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code := <-first; code != http.StatusBadRequest {
		t.Errorf("first build, whose clone fails: HTTP %d", code)
	}
}
