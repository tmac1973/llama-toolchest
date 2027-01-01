package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/huggingface"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// hubTags are tags as Docker Hub lists them, the last one updated first.
func hubTags(names ...string) []containerapi.Tag {
	day := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	var out []containerapi.Tag
	for i, n := range names {
		out = append(out, containerapi.Tag{Name: n, Updated: day.AddDate(0, 0, -i)})
	}
	return out
}

func TestRadianceUpdates(t *testing.T) {
	const hub = "stilldeadcode/radiance:"
	for _, tc := range []struct {
		name, image, plugins, version string
		tags, builds                  []string
		want                          string // image tag, its build, waiting, new build
	}{
		{"no set", hub + "2.13.0", "", "", []string{"2.14.0", "2.13.0"}, nil, "2.14.0 - - -"},
		{"no set, newest", hub + "2.14.0", "", "", []string{"2.14.0", "2.13.0"}, nil, "- - - -"},
		{"a set by hand", hub + "2.13.0", "mine", "", []string{"2.14.0", "2.13.0"}, nil, "2.14.0 - - -"},
		{"a build for the newest image", hub + "2.13.0", "radiance-ktq-2.13.0-r0.7.14", "2.13.0",
			[]string{"2.14.0", "2.13.0"}, []string{"2.14.0-r0.7.19", "2.14.0-r0.7.18", "2.13.0-r0.7.14"}, "2.14.0 r0.7.19 - -"},
		{"only for the image before it", hub + "2.13.0", "radiance-ktq-2.13.0-r0.7.14", "2.13.0",
			[]string{"2.15.0", "2.14.0", "2.13.0"}, []string{"2.14.0-r0.7.19", "2.13.0-r0.7.14"}, "2.14.0 r0.7.19 2.15.0 -"},
		{"no build yet", hub + "2.14.0", "radiance-ktq-2.14.0-r0.7.19", "2.14.0",
			[]string{"2.16.0", "2.15.0", "2.14.0"}, []string{"2.14.0-r0.7.19"}, "- - 2.16.0 -"},
		{"a newer build, by number", hub + "2.14.0", "radiance-ktq-2.14.0-r0.7.9", "2.14.0",
			[]string{"2.14.0"}, []string{"2.14.0-r0.7.10", "2.14.0-r0.7.9"}, "- - - r0.7.10"},
		{"an older build is no update", hub + "2.14.0", "radiance-ktq-2.14.0-r0.7.10", "2.14.0",
			[]string{"2.14.0"}, []string{"2.14.0-r0.7.9"}, "- - - -"},
		{"both", hub + "2.13.0", "radiance-ktq-2.13.0-r0.7.13", "2.13.0",
			[]string{"2.14.0", "2.13.0"}, []string{"2.14.0-r0.7.19", "2.13.0-r0.7.14"}, "2.14.0 r0.7.19 - r0.7.14"},
		{"a set for another release", hub + "2.14.0", "radiance-ktq-2.13.0-r0.7.14", "2.14.0",
			[]string{"2.14.0"}, []string{"2.14.0-r0.7.1", "2.13.0-r0.7.14"}, "- - - r0.7.1"},
		{"the release is not known", hub + "latest", "radiance-ktq-2.14.0-r0.7.18", "",
			[]string{"2.15.0", "2.14.0"}, []string{"2.15.0-r0.8.0", "2.14.0-r0.7.19"}, "- - - -"},
		{"latest, by its label", hub + "latest", "radiance-ktq-2.14.0-r0.7.19", "2.14.0",
			[]string{"latest", "2.15.0", "2.14.0"}, []string{"2.15.0-r0.8.0", "2.14.0-r0.7.19"}, "2.15.0 r0.8.0 - -"},
		{"no builds", hub + "2.13.0", "radiance-ktq-2.13.0-r0.7.14", "2.13.0", []string{"2.14.0", "2.13.0"}, nil, "- - - -"},
		{"no tags", hub + "2.14.0", "radiance-ktq-2.14.0-r0.7.18", "2.14.0", nil, []string{"2.14.0-r0.7.19"}, "- - - r0.7.19"},
		// By number, whatever was pushed last, and only releases.
		{"a fix of an old release", hub + "2.13.0", "radiance-ktq-2.13.0-r0.7.14", "2.13.0",
			[]string{"2.16.0-rc1", "2.13.1", "2.14.0", "2.13.0"}, []string{"2.14.0-r0.7.19", "2.13.1-r0.7.15", "2.13.0-r0.7.14"}, "2.14.0 r0.7.19 - -"},
		{"the newest is not the last pushed", hub + "2.14.0", "radiance-ktq-2.14.0-r0.7.19", "2.14.0",
			[]string{"2.13.1", "2.14.0"}, []string{"2.14.0-r0.7.19", "2.13.1-r0.7.15"}, "- - - -"},
		{"another repository", "localhost/radiance:mine", "radiance-ktq-2.14.0-r0.7.18", "2.14.0",
			[]string{"2.15.0", "2.14.0"}, []string{"2.15.0-r0.8.0", "2.14.0-r0.7.19"}, "- - - r0.7.19"},
	} {
		var builds []radiance.KTQBuild
		for _, b := range tc.builds {
			build, ok := radiance.ParseKTQTag("ktq-" + b)
			if !ok {
				t.Fatal(b)
			}
			builds = append(builds, build)
		}
		o := radianceUpdates(radiance.Instance{Image: tc.image, Plugins: tc.plugins}, tc.version, hubTags(tc.tags...), builds)
		text := func(s string) string {
			if s == "" {
				return "-"
			}
			return s
		}
		build := func(b *radiance.KTQBuild, release string) string {
			if b == nil {
				return "-"
			}
			if b.RadianceVersion != release {
				t.Errorf("%s: %s is not for Radiance %s", tc.name, b.Tag, release)
			}
			return b.Build
		}
		if got := strings.Join([]string{text(o.ImageTag), build(o.Set, o.ImageTag), text(o.Waiting), build(o.NewBuild, tc.version)}, " "); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

const (
	ktqSet19 = "radiance-ktq-2.14.0-r0.7.19"
	ktqSet18 = "radiance-ktq-2.14.0-r0.7.18"
	ktqSet14 = "radiance-ktq-2.13.0-r0.7.14"
)

// ktqMainServer is a ktqServer with the stored instance main on an image
// and a radiance-ktq build that is on the disk, and a plugin table that
// loads its model. Docker Hub has 2.14.0 and 2.13.0.
func ktqMainServer(t *testing.T, image, set string) (*Server, *radiancetest.FakeEngine, *fakeKTQ) {
	t.Helper()
	s, eng, site := ktqServer(t)
	s.radianceTagsFn = func(context.Context) ([]containerapi.Tag, error) { return hubTags("2.14.0", "2.13.0"), nil }
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	radiancetest.WritePluginSet(t, s.cfg.ModelsPath(), set)
	radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/inkling.rad", "mistrallarge5", "ktq")
	if _, err := s.radiance.Add(radiance.Instance{ID: "main", GPUs: []int{0}, Image: image, Plugins: set, APIKey: "remote-key",
		PrevImage: rad250, PrevPlugins: "older", Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.radianceMgr.Stop("main") })
	if _, err := s.ktqBuildList(context.Background(), time.Minute); err != nil {
		t.Fatal(err)
	}
	return s, eng, site
}

func radianceTable(s *Server) string {
	return radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
}

// wantTexts checks that a page has the texts of want, and none of not.
func wantTexts(t *testing.T, page string, want, not []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(page, w) {
			t.Errorf("lacks %q:\n%s", w, page)
		}
	}
	for _, n := range not {
		if strings.Contains(page, n) {
			t.Errorf("has %q:\n%s", n, page)
		}
	}
}

// Update moves the image and radiance-ktq together, with one restart, and
// Roll back returns to both.
func TestRadianceUpdateWithPlugins(t *testing.T) {
	s, eng, site := ktqMainServer(t, rad2130, ktqSet14)
	delete(eng.Images, rad2140)
	wantTexts(t, radianceTable(s), []string{"update available: 2.14.0 with plugins r0.7.19", `hx-post="/api/radiance/instances/main/update"`,
		"Update main to Radiance 2.14.0 with radiance-ktq r0.7.19? llama-toolchest gets the image and the plugins and checks the config with them first. Roll back goes back to 2.13.0 with radiance-ktq r0.7.14 (Radiance 2.13.0)."},
		[]string{"plugin update", "is out."})
	cid := startMain(t, s)
	wantTexts(t, radianceTable(s), []string{"first. Then the instance restarts, and its models unload. Roll back"}, nil)
	stops, creates := eng.Called("stop "), eng.Called("create llama-toolchest-radiance-main")

	rec := waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil))
	wantTexts(t, rec.Body.String(), []string{"Saved. The instance restarts on " + rad2140 + " with the plugin set radiance-ktq r0.7.19 (Radiance 2.14.0)."}, nil)
	if got := pair(t, s); got != [4]string{rad2140, ktqSet19, rad2130, ktqSet14} {
		t.Errorf("after Update: %q", got)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	spec, _ := eng.Spec(radiance.ContainerName("main"))
	if s.radianceStatus("main").ContainerID == cid || spec.Image != rad2140 || !strings.Contains(strings.Join(spec.Env, " "), "/rad-plugins/"+ktqSet19+":") {
		t.Errorf("the container: %s %q", spec.Image, spec.Env)
	}
	if p, d, st, cr := eng.Called("pull "+rad2140), site.sent(), eng.Called("stop ")-stops, eng.Called("create llama-toolchest-radiance-main")-creates; p != 1 || d != 1 || st != 1 || cr != 1 {
		t.Errorf("%d pulls, %d downloads, %d stops, %d containers; want one of each", p, d, st, cr)
	}
	wantTexts(t, radianceTable(s), []string{"Go back to " + rad2130 + " with radiance-ktq r0.7.14 (Radiance 2.13.0)?"}, []string{"update available", "plugin update", "is out."})
	for _, action := range []string{"update", "update-plugins"} {
		if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/"+action, ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "newe") {
			t.Errorf("%s again: %d %s", action, rec.Code, rec.Body)
		}
	}

	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil); rec.Code != http.StatusOK {
		t.Fatalf("Roll back: %d %s", rec.Code, rec.Body)
	}
	if got := pair(t, s); got != [4]string{rad2130, ktqSet14, rad2140, ktqSet19} {
		t.Errorf("after Roll back: %q", got)
	}
	waitRadianceState(t, s, "main", process.StateRunning)

	// The set is on the disk now, so it is not downloaded again; the API
	// answers when the update is done.
	rec = radianceAPI(s, "POST", "/api/radiance/instances/main/update", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"plugins":"`+ktqSet19+`"`) || !strings.Contains(rec.Body.String(), "The instance restarts on ") || site.sent() != 1 {
		t.Errorf("API: %d %s, %d downloads", rec.Code, rec.Body, site.sent())
	}
	waitRadianceState(t, s, "main", process.StateRunning)
}

// A newer build for the same Radiance release moves the set alone.
func TestRadianceUpdatePlugins(t *testing.T) {
	s, eng, site := ktqMainServer(t, rad2140, ktqSet18)
	wantTexts(t, radianceTable(s), []string{"plugin update: r0.7.19", `hx-post="/api/radiance/instances/main/update-plugins"`,
		"Update main to radiance-ktq r0.7.19? llama-toolchest gets the plugins and checks the config with them first. Roll back goes back to radiance-ktq r0.7.18 (Radiance 2.14.0)."},
		[]string{"update available", "is out."})

	// The dialog shows the download.
	hold := make(chan struct{})
	site.set(func(f *fakeKTQ) { f.hold = hold })
	rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/update-plugins", nil)
	wantTexts(t, rec.Body.String(), []string{"Getting the plugin set radiance-ktq r0.7.19 (Radiance 2.14.0)…"}, nil)
	poll := "/api/radiance/instances/save/" + saveToken.FindStringSubmatch(rec.Body.String())[1]
	testutil.EventuallyMsg(t, func() bool {
		body := radianceHTMX(s, "GET", poll, nil).Body.String()
		return strings.Contains(body, "Getting the plugin set") && strings.Contains(body, fmt.Sprintf("%% of %d B", len(site.archive)))
	}, func() string { return radianceHTMX(s, "GET", poll, nil).Body.String() })
	close(hold)
	rec = waitRadianceSave(t, s, rec)
	if !strings.Contains(rec.Header().Get("HX-Trigger"), "radianceFormDone") || s.radianceActive("main") {
		t.Errorf("done: %v %s", rec.Header(), rec.Body)
	}
	if got := pair(t, s); got != [4]string{rad2140, ktqSet19, rad2140, ktqSet18} {
		t.Errorf("after the update: %q", got)
	}
	if n := eng.Called("pull "); n != 0 {
		t.Errorf("%d pulls", n)
	}
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/update-plugins", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "There is no newer build of radiance-ktq") {
		t.Errorf("again: %d %s", rec.Code, rec.Body)
	}
	radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil)
	if got := pair(t, s); got != [4]string{rad2140, ktqSet18, rad2140, ktqSet19} {
		t.Errorf("after Roll back: %q", got)
	}
}

// An update that fails leaves the instance and its container as they are,
// and the dialog has the reason with the new image and set chosen.
func TestRadianceUpdateWithPluginsFails(t *testing.T) {
	for name, tc := range map[string]struct {
		before func(*testing.T, *Server, *radiancetest.FakeEngine, *fakeKTQ)
		during func(*testing.T, *Server)
		want   string
	}{
		"the check refuses the set": {
			before: func(_ *testing.T, _ *Server, eng *radiancetest.FakeEngine, _ *fakeKTQ) {
				eng.PluginsExit = 1
				eng.PluginsLogs = []string{"E plugin '/x/old.so' was built against ABI version 53; this engine is version 54 -- refused"}
			},
			want: "Radiance refused the plugins: plugin",
		},
		"a damaged download": {
			before: func(_ *testing.T, _ *Server, _ *radiancetest.FakeEngine, site *fakeKTQ) {
				site.set(func(f *fakeKTQ) { f.badSum = true })
			},
			want: "The plugin set radiance-ktq r0.7.19 (Radiance 2.14.0) was not added: ",
		},
		"the user stops the download": {
			before: func(t *testing.T, _ *Server, _ *radiancetest.FakeEngine, site *fakeKTQ) {
				hold := make(chan struct{})
				t.Cleanup(func() { close(hold) })
				site.set(func(f *fakeKTQ) { f.hold = hold })
			},
			during: func(t *testing.T, s *Server) {
				waitKTQPart(t, s, ktq19)
				s.downloader.Cancel(huggingface.StartToID(radiance.KTQRepo, ktqArchiveName(ktq19)))
			},
			want: "was not added: the download was stopped",
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, eng, site := ktqMainServer(t, rad2130, ktqSet14)
			cid := startMain(t, s)
			stored, _ := s.radiance.Instance("main")
			tc.before(t, s, eng, site)
			rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil)
			if tc.during != nil {
				tc.during(t, s)
			}
			rec = waitRadianceSave(t, s, rec)
			wantTexts(t, rec.Body.String(), []string{tc.want, `<option value="2.14.0" selected>`, `<option value="` + ktqSet19 + `" selected>`}, nil)
			if now, _ := s.radiance.Instance("main"); !reflect.DeepEqual(now, stored) {
				t.Errorf("the instance changed: %+v", now)
			}
			if st := s.radianceStatus("main"); st.State != process.StateRunning || st.ContainerID != cid {
				t.Errorf("the container changed: %+v", st)
			}
		})
	}
}

// What the user changes while an update downloads is kept: a lock goes
// with the update, and a change of what was checked ends it.
func TestRadianceChangedDuringUpdate(t *testing.T) {
	s, _, site := ktqMainServer(t, rad2130, ktqSet14)
	update := func(during func()) *httptest.ResponseRecorder {
		t.Helper()
		hold := make(chan struct{})
		site.set(func(f *fakeKTQ) { f.hold = hold })
		rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil)
		waitKTQPart(t, s, ktq19)
		during()
		close(hold)
		return waitRadianceSave(t, s, rec)
	}

	rec := update(func() {
		inst, _ := s.radiance.Instance("main")
		inst.Models[0].MaxModelLen = 32768
		if _, err := s.radiance.Update(inst); err != nil {
			t.Fatal(err)
		}
	})
	// The dialog has the change, so a save from there keeps it.
	wantTexts(t, rec.Body.String(), []string{"Radiance instance main was changed during the update, so it was not updated. Try again.",
		`name="model_context_k" value="32"`, `<option value="2.14.0" selected>`, `<option value="` + ktqSet19 + `" selected>`}, nil)
	inst, _ := s.radiance.Instance("main")
	if got := pair(t, s); got != [4]string{rad2130, ktqSet14, rad250, "older"} || inst.Models[0].MaxModelLen != 32768 {
		t.Errorf("after a new context: %q %+v", got, inst.Models)
	}

	removeSet(t, s, ktqSet19)
	update(func() {
		if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/lock", nil); rec.Code != http.StatusOK {
			t.Fatalf("lock: %d %s", rec.Code, rec.Body)
		}
	})
	inst, _ = s.radiance.Instance("main")
	if got := pair(t, s); got != [4]string{rad2140, ktqSet19, rad2130, ktqSet14} || !inst.Locked || inst.Models[0].MaxModelLen != 32768 {
		t.Errorf("after a lock: %q %+v", got, inst)
	}
}

func TestRadianceEdited(t *testing.T) {
	old := radiance.Instance{ID: "main", GPUs: []int{0}, Image: rad2130, Plugins: ktqSet14, Env: []string{"A=1"},
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}
	for name, tc := range map[string]struct {
		change func(*radiance.Instance)
		want   bool
	}{
		"nothing":   {func(*radiance.Instance) {}, false},
		"lock":      {func(i *radiance.Instance) { i.Locked, i.IdleStopMin = true, 5 }, false},
		"image":     {func(i *radiance.Instance) { i.Image = rad2140 }, true},
		"plugins":   {func(i *radiance.Instance) { i.Plugins = "mine" }, true},
		"variables": {func(i *radiance.Instance) { i.Env = []string{"A=2"} }, true},
		"YAML":      {func(i *radiance.Instance) { i.ExtraYAML = "memory: {queue-reserve: 1}" }, true},
	} {
		now := old
		tc.change(&now)
		if got := radianceEdited(old, now, radiance.Placement{}); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// Without a build that fits, the image alone is not offered, and the
// answers say why.
func TestRadianceUpdateWaitsForPlugins(t *testing.T) {
	s, eng, site := ktqMainServer(t, rad2140, ktqSet19)
	s.radianceTagsFn = func(context.Context) ([]containerapi.Tag, error) { return hubTags("2.15.0", "2.14.0"), nil }
	const waiting = "Radiance 2.15.0 is out. radiance-ktq has no build for it yet."
	refused := func(action string, code int, want string) {
		t.Helper()
		if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/"+action, ""); rec.Code != code || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s, want %d %q", action, rec.Code, rec.Body, code, want)
		}
	}
	wantTexts(t, radianceTable(s), []string{waiting}, []string{"update available", "plugin update", ">Update<"})
	refused("update", http.StatusConflict, waiting)
	refused("update-plugins", http.StatusConflict, "There is no newer build of radiance-ktq")

	// Not without the list of the builds, and not for an unknown release.
	ktqSiteDown(t, s, site)
	wantTexts(t, radianceTable(s), nil, []string{"is out.", ">Update<"})
	for _, action := range []string{"update", "update-plugins"} {
		refused(action, http.StatusBadGateway, "The list of radiance-ktq's builds could not be read")
	}
	inst, _ := s.radiance.Instance("main")
	inst.Image = "stilldeadcode/radiance:latest"
	if _, err := s.radiance.Update(inst); err != nil {
		t.Fatal(err)
	}
	refused("update", http.StatusConflict, "The Radiance version of stilldeadcode/radiance:latest is not known")

	// An instance without radiance-ktq does not need its site.
	inst.Image, inst.Plugins = rad2140, ""
	if _, err := s.radiance.Update(inst); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, radianceTable(s), []string{"update available: 2.15.0"}, []string{"is out.", "with plugins"})
	refused("update-plugins", http.StatusConflict, "Radiance instance main does not use radiance-ktq.")
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/nosuch/update-plugins", ""); rec.Code != http.StatusNotFound {
		t.Errorf("no instance: %d %s", rec.Code, rec.Body)
	}
	eng.Images["stilldeadcode/radiance:2.15.0"] = true
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/update", ""); rec.Code != http.StatusOK || site.sent() != 0 {
		t.Errorf("update of the image: %d %s, %d downloads", rec.Code, rec.Body, site.sent())
	}
}

// An update does not wait for ever. The download goes on.
func TestKTQSetTakesTooLong(t *testing.T) {
	s, _, site := ktqServer(t)
	hold := make(chan struct{})
	site.set(func(f *fakeKTQ) { f.hold = hold })
	b, _ := radiance.ParseKTQTag(ktq19)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.getKTQSet(ctx, b, func(string) {}); err == nil || !strings.Contains(err.Error(), "the download takes too long. It goes on") {
		t.Errorf("error: %v", err)
	}
	close(hold)
	waitKTQState(t, s, ktq19, downloadDone)
}
