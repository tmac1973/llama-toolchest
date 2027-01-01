package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

const (
	rad241 = "stilldeadcode/radiance:2.4.1"
	rad250 = "stilldeadcode/radiance:2.5.0"
)

// pluginSetServer is a radianceUIServer with both images, the plugin sets
// "mine" and "other", and the stored instance main on 2.4.1. change edits
// it before it is stored.
func pluginSetServer(t *testing.T, change func(*radiance.Instance)) (*Server, *radiancetest.FakeEngine) {
	t.Helper()
	s, eng, _ := radianceUIServer(t)
	eng.Images[rad241], eng.Images[rad250] = true, true
	radiancetest.WritePluginSet(t, s.cfg.ModelsPath(), "mine")
	radiancetest.WritePluginSet(t, s.cfg.ModelsPath(), "other")
	radiancetest.WriteRadFile(t, s.cfg.ModelsPath(), "o--r/inkling.rad", "mistrallarge5", "ktq")
	inst := radiance.Instance{ID: "main", GPUs: []int{0}, Image: rad241, APIKey: "remote-key",
		Models: []radiance.ModelEntry{{Name: "inkling", File: "o--r/inkling.rad", TP: 1}}}
	if change != nil {
		change(&inst)
	}
	if _, err := s.radiance.Add(inst); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.radianceMgr.Stop("main") })
	return s, eng
}

// pair is the image and plugin set of main, now and before.
func pair(t *testing.T, s *Server) [4]string {
	t.Helper()
	inst, err := s.radiance.Instance("main")
	if err != nil {
		t.Fatal(err)
	}
	return [4]string{inst.Image, inst.Plugins, inst.PrevImage, inst.PrevPlugins}
}

func removeSet(t *testing.T, s *Server, name string) {
	t.Helper()
	if err := os.RemoveAll(radiance.PluginSetDir(s.cfg.ModelsPath(), name)); err != nil {
		t.Fatal(err)
	}
}

func startMain(t *testing.T, s *Server) (container string) {
	t.Helper()
	if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/start", nil); rec.Code != http.StatusAccepted && rec.Code != http.StatusOK {
		t.Fatalf("start: %d %s", rec.Code, rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	return s.radianceStatus("main").ContainerID
}

// A new set restarts a running instance, and Roll back changes the image
// and the set together.
func TestRadiancePluginSetChangeAndRollback(t *testing.T) {
	s, eng := pluginSetServer(t, nil)
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	cid := startMain(t, s)

	form := radianceForm("2.4.1", "0")
	form.Set("plugins", "mine")
	rec := waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", form))
	if !strings.Contains(rec.Body.String(), "Saved. The instance restarts with the plugin set mine.") {
		t.Errorf("message: %s", rec.Body)
	}
	if got := pair(t, s); got != [4]string{rad241, "mine", rad241, ""} {
		t.Errorf("after the set: %q", got)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	spec, _ := eng.Spec(radiance.ContainerName("main"))
	if s.radianceStatus("main").ContainerID == cid || !strings.Contains(strings.Join(spec.Env, " "), "RADIANCE_HOME="+s.cfg.ModelsPath()+"/rad-plugins/mine:") {
		t.Errorf("not restarted with the set: %q", spec.Env)
	}
	// An edit of something else keeps the pair.
	form.Set("auto_start", "on")
	waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", form))
	if got := pair(t, s); got != [4]string{rad241, "mine", rad241, ""} {
		t.Errorf("after another edit: %q", got)
	}
	table := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String()
	for _, want := range []string{"rad-plugins/mine of the models folder", "Go back to " + rad241 + " without a plugin set?"} {
		if !strings.Contains(table, want) {
			t.Errorf("table lacks %q:\n%s", want, table)
		}
	}

	// Both at once, without a set.
	form = radianceForm("2.5.0", "0")
	rec = waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", form))
	if !strings.Contains(rec.Body.String(), "restarts on "+rad250+" without a plugin set.") {
		t.Errorf("message: %s", rec.Body)
	}
	waitRadianceState(t, s, "main", process.StateRunning)
	if table := radianceHTMX(s, "GET", "/api/radiance/instances", nil).Body.String(); !strings.Contains(table, "Go back to "+rad241+" with mine?") {
		t.Errorf("table:\n%s", table)
	}

	for _, want := range [][4]string{{rad241, "mine", rad250, ""}, {rad250, "", rad241, "mine"}} {
		if rec := radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil); rec.Code != http.StatusOK {
			t.Fatalf("Roll back: %d %s", rec.Code, rec.Body)
		}
		if got := pair(t, s); got != want {
			t.Errorf("Roll back: %q, want %q", got, want)
		}
		waitRadianceState(t, s, "main", process.StateRunning)
		spec, _ := eng.Spec(radiance.ContainerName("main"))
		if has := strings.Contains(strings.Join(spec.Env, " "), "RADIANCE_HOME="); spec.Image != want[0] || has != (want[1] != "") {
			t.Errorf("container after Roll back: %s %q", spec.Image, spec.Env)
		}
	}
}

// A set for another Radiance release is refused by a save and by Roll
// back, and nothing changes.
func TestRadiancePluginSetRefused(t *testing.T) {
	s, eng := pluginSetServer(t, func(inst *radiance.Instance) { inst.PrevImage, inst.PrevPlugins = rad250, "other" })
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	cid := startMain(t, s)
	stored, _ := s.radiance.Instance("main")
	eng.PluginsExit = 1
	eng.PluginsLogs = []string{"E plugin '/x/old.so' was built against ABI version 53; this engine is version 54 -- refused"}

	form := radianceForm("2.4.1", "0")
	form.Set("plugins", "mine")
	rec := waitRadianceSave(t, s, radianceHTMX(s, "PUT", "/api/radiance/instances/main", form))
	if body := rec.Body.String(); !strings.Contains(body, "Radiance refused the plugins: plugin") || !strings.Contains(body, `<option value="mine" selected>mine</option>`) {
		t.Errorf("save: %s", body)
	}
	rec = radianceHTMX(s, "POST", "/api/radiance/instances/main/rollback", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Radiance refused the plugins: plugin") {
		t.Errorf("Roll back: %d %s", rec.Code, rec.Body)
	}
	if now, _ := s.radiance.Instance("main"); !reflect.DeepEqual(now, stored) {
		t.Errorf("the instance changed: %+v", now)
	}
	if st := s.radianceStatus("main"); st.State != process.StateRunning || st.ContainerID != cid {
		t.Errorf("the container changed: %+v", st)
	}
}

func TestRadiancePluginSetMissing(t *testing.T) {
	const gone = "The plugin set mine is not in "
	s, eng := pluginSetServer(t, func(inst *radiance.Instance) {
		inst.Plugins, inst.PrevImage, inst.PrevPlugins = "mine", "stilldeadcode/radiance:2.3.0", "other"
	})
	cid := startMain(t, s)
	stored, _ := s.radiance.Instance("main")
	removeSet(t, s, "mine")
	removeSet(t, s, "other")
	refused := func(method, path string, form url.Values, want string) {
		t.Helper()
		rec := radianceHTMX(s, method, path, form)
		if !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		if now, _ := s.radiance.Instance("main"); !reflect.DeepEqual(now, stored) {
			t.Errorf("%s %s changed the instance: %+v", method, path, now)
		}
	}
	form := radianceForm("2.4.1", "0")
	form.Set("plugins", "mine")
	refused("PUT", "/api/radiance/instances/main", form, gone)
	refused("POST", "/api/radiance/instances/main/restart", nil, gone)
	refused("POST", "/api/radiance/instances/main/update", nil, gone)
	// Its image is not on the disk either.
	refused("POST", "/api/radiance/instances/main/rollback", nil, "The plugin set other is not in ")
	if st := s.radianceStatus("main"); st.State != process.StateRunning || st.ContainerID != cid {
		t.Errorf("the running container changed: %+v", st)
	}
	if n := eng.Called("pull "); n != 0 {
		t.Errorf("%d pulls", n)
	}
	s.radianceMgr.Stop("main")
	refused("POST", "/api/radiance/instances/main/start", nil, gone)
	if rec := radianceAPI(s, "POST", "/api/radiance/instances/main/start", ""); rec.Code != http.StatusConflict {
		t.Errorf("start: %d", rec.Code)
	}

	// The dialog keeps it selected.
	body := radianceHTMX(s, "GET", "/api/radiance/instances/form?id=main", nil).Body.String()
	if !strings.Contains(body, `<option value="mine" selected>mine (missing)</option>`) || !strings.Contains(body, "No plugin sets on the disk.") {
		t.Errorf("dialog:\n%s", body)
	}
}

// Update keeps the set, and the pair to go back to is the one before it.
func TestRadianceUpdateKeepsThePluginPair(t *testing.T) {
	s, eng := pluginSetServer(t, func(inst *radiance.Instance) {
		inst.Plugins, inst.PrevImage, inst.PrevPlugins = "mine", "stilldeadcode/radiance:2.3.0", "other"
	})
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	waitRadianceSave(t, s, radianceHTMX(s, "POST", "/api/radiance/instances/main/update", nil))
	if got := pair(t, s); got != [4]string{rad250, "mine", rad241, "mine"} {
		t.Errorf("after Update: %q", got)
	}
}

func TestRadiancePluginSetsListAndDelete(t *testing.T) {
	s, _ := pluginSetServer(t, func(inst *radiance.Instance) {
		inst.Plugins, inst.PrevImage, inst.PrevPlugins = "mine", rad250, "other"
	})
	dir := s.cfg.ModelsPath()
	for _, set := range []string{"by-hand", "free", "radiance-ktq-2.14.0-r0.7.19"} {
		radiancetest.WritePluginSet(t, dir, set)
	}
	if _, err := s.radiance.Add(radiance.Instance{ID: "hand", GPUs: []int{1}, Image: rad241,
		Env:    []string{"RADIANCE_HOME=" + dir + "/rad-plugins/by-hand:/opt/radiance/share/radiance"},
		Models: []radiance.ModelEntry{{Name: "minicpm", File: "o--r/minicpm.rad", TP: 1}}}); err != nil {
		t.Fatal(err)
	}

	type set struct {
		Name            string   `json:"name"`
		RadianceVersion string   `json:"radiance_version"`
		Build           string   `json:"build"`
		SizeBytes       int64    `json:"size_bytes"`
		UsedBy          []string `json:"used_by"`
		RollbackOf      []string `json:"rollback_of"`
	}
	list := func() (out []set) {
		t.Helper()
		if err := json.Unmarshal(radianceAPI(s, "GET", "/api/radiance/plugins", "").Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	want := []set{
		{"by-hand", "", "", 17, []string{"hand"}, []string{}},
		{"free", "", "", 14, []string{}, []string{}},
		{"mine", "", "", 14, []string{"main"}, []string{}},
		{"other", "", "", 15, []string{}, []string{"main"}},
		{"radiance-ktq-2.14.0-r0.7.19", "2.14.0", "r0.7.19", 37, []string{}, []string{}},
	}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	page := radianceHTMX(s, "GET", "/api/radiance/plugins", nil).Body.String()
	for _, want := range []string{"Plugin sets", "radiance-ktq r0.7.19 (Radiance 2.14.0)", "main (for Roll back)", "Instance hand uses this set.", "/api/radiance/plugins?name=free"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q:\n%s", want, page)
		}
	}
	if n := strings.Count(page, "hx-delete="); n != 2 {
		t.Errorf("%d sets can be deleted, want 2", n)
	}

	for _, tc := range []struct {
		name, want string
		code       int
	}{
		{"mine", "Instance main uses this set.", http.StatusConflict},
		{"by-hand", "Instance hand uses this set.", http.StatusConflict},
		{"other", "Roll back of instance main needs this set.", http.StatusConflict},
		{"nosuch", "there is no plugin set nosuch", http.StatusNotFound},
		{"../rad", "is not the name of a plugin set", http.StatusBadRequest},
		{"..", "is not the name of a plugin set", http.StatusBadRequest},
		{"", "is not the name of a plugin set", http.StatusBadRequest},
		{"free", "", http.StatusNoContent},
	} {
		rec := radianceAPI(s, "DELETE", "/api/radiance/plugins?name="+url.QueryEscape(tc.name), "")
		if rec.Code != tc.code || !strings.Contains(rec.Body.String(), tc.want) {
			t.Errorf("delete %q: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	if got := list(); len(got) != 4 || got[1].Name != "mine" {
		t.Errorf("after the deletes: %+v", got)
	}
	for _, f := range []string{"rad/o--r/inkling.rad", "rad-plugins/mine/architectures/plugin.so"} {
		if _, err := os.Stat(dir + "/" + f); err != nil {
			t.Error(err)
		}
	}

	for _, set := range []string{"by-hand", "mine", "other", "radiance-ktq-2.14.0-r0.7.19"} {
		removeSet(t, s, set)
	}
	if page := strings.TrimSpace(radianceHTMX(s, "GET", "/api/radiance/plugins", nil).Body.String()); page != "" {
		t.Errorf("without a set the page shows %q", page)
	}
	s.cfg.RadianceEnabled = false
	if rec := radianceAPI(s, "GET", "/api/radiance/plugins", ""); rec.Code != http.StatusConflict {
		t.Errorf("while Radiance is off: %d", rec.Code)
	}
}
