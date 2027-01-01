package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/containerapi"
	"github.com/tmac1973/llama-toolchest/internal/modelsource"
	"github.com/tmac1973/llama-toolchest/internal/process"
	"github.com/tmac1973/llama-toolchest/internal/radiance"
	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
	"github.com/tmac1973/llama-toolchest/internal/testutil"
)

// New builds of images other than the stock one (#1110).

const labImage = "ghcr.io/x/radiance-lab:latest"

// labBuild is the digest of a build of labImage, and labRef its name.
func labBuild(n string) string { return "sha256:" + strings.Repeat(n, 64) }
func labRef(n string) string   { return "ghcr.io/x/radiance-lab@" + labBuild(n) }

// labServer has the instance main on labImage, whose build 1 is on the
// disk. The registry has the build that remote says, a letter, or gives the
// error err.
type labServer struct {
	*Server
	t      *testing.T
	eng    *radiancetest.FakeEngine
	remote atomic.Value
	err    error
	asked  atomic.Int32
}

func newLabServer(t *testing.T, change func(*radiance.Instance)) *labServer {
	t.Helper()
	s, eng := pluginSetServer(t, func(inst *radiance.Instance) {
		inst.Image = labImage
		if change != nil {
			change(inst)
		}
	})
	eng.PluginsLogs = radiancetest.PluginLines("mistrallarge5 @ ktq")
	eng.Images[labImage] = true
	eng.RepoDigests = map[string][]string{labImage: {"docker.io/other/radiance@" + labBuild("9"), labRef("1")}}
	l := &labServer{Server: s, t: t, eng: eng}
	l.publish("1")
	s.radianceDigests.read = func(_ context.Context, image string) (string, error) {
		l.asked.Add(1)
		if l.err != nil {
			return "", l.err
		}
		if _, tag := containerapi.SplitRef(image); containerapi.IsDigest(tag) {
			return tag, nil
		}
		return labBuild(l.remote.Load().(string)), nil
	}
	return l
}

// publish puts a build under the tag, and forgets what the registry said.
func (l *labServer) publish(build string) {
	l.remote.Store(build)
	l.radianceDigests.byImage = nil
}

func (l *labServer) instance(id string) radiance.Instance {
	l.t.Helper()
	inst, err := l.radiance.Instance(id)
	if err != nil {
		l.t.Fatal(err)
	}
	return inst
}

// want checks the builds of main, now and for Roll back: "" is by the tag.
func (l *labServer) want(when, now, before string) {
	l.t.Helper()
	full := func(n string) string {
		if n == "" {
			return ""
		}
		return labBuild(n)
	}
	if inst := l.instance("main"); inst.Image != labImage || inst.PrevImage != labImage || inst.ImageDigest != full(now) || inst.PrevImageDigest != full(before) {
		l.t.Errorf("%s: %s %s, before %s %s; want %s, before %s", when, inst.Image, inst.ImageDigest, inst.PrevImage, inst.PrevImageDigest, full(now), full(before))
	}
}

// post asks for an action on main and checks the answer.
func (l *labServer) post(action string, code int, want string) {
	l.t.Helper()
	rec := radianceAPI(l.Server, "POST", "/api/radiance/instances/main/"+action, "")
	if rec.Code != code || !strings.Contains(rec.Body.String(), want) {
		l.t.Errorf("%s: %d %s; want %d %q", action, rec.Code, rec.Body, code, want)
	}
}

// table is the page after the registry has answered for each image.
func (l *labServer) table() string {
	l.t.Helper()
	for _, inst := range l.radiance.Instances() {
		if !radianceStockImage(inst.Image) {
			l.radianceNewBuild(context.Background(), inst, time.Minute)
		}
	}
	return radianceTable(l.Server)
}

func TestRadianceNewBuildAnswers(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*labServer, *radiance.Instance)
		build  string // the new one, "" for none
		from   string
		err    string
		asks   bool
	}{
		"a new build":           {nil, "2", "1", "", true},
		"the same build":        {func(l *labServer, _ *radiance.Instance) { l.publish("1") }, "", "", "Radiance instance main already runs the newest build of " + labImage + ".", true},
		"a new one, stays on 1": {func(_ *labServer, i *radiance.Instance) { i.ImageDigest = labBuild("1") }, "2", "", "", true},
		"stays on the newest":   {func(_ *labServer, i *radiance.Instance) { i.ImageDigest = labBuild("2") }, "", "", "already runs the newest build", true},
		"stays on one, not pulled": {func(l *labServer, i *radiance.Instance) {
			i.ImageDigest = labBuild("1")
			l.eng.Images = map[string]bool{}
		}, "2", "", "", true},
		"the tag of another name": {func(l *labServer, _ *radiance.Instance) {
			l.eng.RepoDigests[labImage] = []string{"docker.io/other/radiance@" + labBuild("9")}
		}, "2", "", "", true},
		"fixed by its digest": {func(_ *labServer, i *radiance.Instance) { i.Image = labRef("1") }, "", "", "The image is fixed to one build by its digest.", false},
		"no registry": {func(_ *labServer, i *radiance.Instance) { i.Image = "radiance:dev" }, "", "",
			"radiance:dev is a local build. There is no registry to ask for a newer one.", false},
		"localhost":     {func(_ *labServer, i *radiance.Instance) { i.Image = "localhost/radiance:dev" }, "", "", "localhost/radiance:dev is a local build.", false},
		"built here":    {func(l *labServer, _ *radiance.Instance) { l.eng.RepoDigests[labImage] = nil }, "", "", labImage + " is a local build.", false},
		"not pulled":    {func(l *labServer, _ *radiance.Instance) { l.eng.Images = map[string]bool{} }, "", "", "The image " + labImage + " is not on the disk yet. Starting the instance gets its newest build.", false},
		"no engine":     {func(l *labServer, _ *radiance.Instance) { l.engine = nil }, "", "", "--radiance-socket", false},
		"not reachable": {func(l *labServer, _ *radiance.Instance) { l.err = errors.New("no route to host") }, "", "", "the registry could not be asked for a new build of " + labImage + ": no route to host", true},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLabServer(t, nil)
			l.publish("2")
			inst := l.instance("main")
			if tc.change != nil {
				tc.change(l, &inst)
			}
			to, err := l.radianceNewBuild(context.Background(), inst, time.Minute)
			if tc.err != "" {
				conflict := errors.As(err, new(*radianceConflict))
				if err == nil || !strings.Contains(err.Error(), tc.err) || conflict == (name == "not reachable") {
					t.Errorf("error %v, conflict %v; want %q", err, conflict, tc.err)
				}
			} else if want := (radianceMove{Image: labImage, Digest: labBuild(tc.build)}); err != nil || to.Digest != want.Digest || to.Image != want.Image ||
				to.From != map[bool]string{true: "", false: labBuild(tc.from)}[tc.from == ""] {
				t.Errorf("got %+v, %v; want %+v from %q", to, err, want, tc.from)
			}
			if asked := l.asked.Load() > 0; asked != tc.asks {
				t.Errorf("asked the registry: %v, want %v", asked, tc.asks)
			}
		})
	}
}

// The whole way: the offer, the update, and Roll back twice.
func TestRadianceUpdateBuild(t *testing.T) {
	l := newLabServer(t, nil)
	wantTexts(t, l.table(), []string{"<kbd>" + labImage + "</kbd>"}, []string{"new build", ">Update</button>", "Roll back"})
	l.post("update", http.StatusConflict, "already runs the newest build of "+labImage)

	l.publish("2")
	l.post("start", http.StatusAccepted, "")
	waitRadianceState(t, l.Server, "main", process.StateRunning)
	wantTexts(t, l.table(), []string{"new build of latest", "The registry has a newer build under this tag.",
		"Update main to the new build of " + labImage + "? llama-toolchest gets the image and checks the config with it first. " +
			"Then the instance restarts, and its models unload. Roll back goes back to the build it uses now."}, []string{"Docker Hub"})

	l.post("update", http.StatusOK, "Saved. The instance restarts on the new build of latest.")
	l.want("updated", "2", "1")
	waitRadianceState(t, l.Server, "main", process.StateRunning)
	if l.eng.Called("pull "+labRef("2")) != 1 || l.eng.Called("pull ") != 1 {
		t.Errorf("pulls: %v", l.eng.Calls)
	}
	wantTexts(t, l.table(), []string{`<kbd title="The instance stays on this build of the image: sha256:222222222222." style="cursor:help;">` + labImage + "</kbd>",
		"Go back to the build of latest from before (sha256:111111111111)?"}, []string{"new build of"})
	l.post("update", http.StatusConflict, "already runs the newest build")

	// The first build is on the disk, so nothing is pulled.
	l.post("rollback", http.StatusOK, `"image_digest":"`+labBuild("1")+`"`)
	l.want("rolled back", "1", "2")
	waitRadianceState(t, l.Server, "main", process.StateRunning)
	wantTexts(t, l.table(), []string{"new build of latest", "from before (sha256:222222222222)"}, nil)
	l.post("rollback", http.StatusOK, "")
	l.want("rolled back again", "2", "1")
	waitRadianceState(t, l.Server, "main", process.StateRunning)
	if l.eng.Called("pull ") != 1 {
		t.Errorf("pulls: %v", l.eng.Calls)
	}
}

// A build that is neither on the disk nor in the registry is refused before
// the instance stops.
func TestRadianceRollbackBuildGone(t *testing.T) {
	l := newLabServer(t, func(inst *radiance.Instance) {
		inst.ImageDigest, inst.PrevImage, inst.PrevImageDigest = labBuild("1"), labImage, labBuild("3")
	})
	l.post("start", http.StatusAccepted, "")
	waitRadianceState(t, l.Server, "main", process.StateRunning)
	l.err = &containerapi.RegistryError{Status: http.StatusNotFound}
	l.post("rollback", http.StatusBadGateway, "the build sha256:333333333333 of "+labImage+" is not on the disk, and the registry does not give it: HTTP 404")
	l.want("refused", "1", "3")
	if st := l.radianceStatus("main"); st.State != process.StateRunning {
		t.Errorf("state %s", st.State)
	}
	l.err = nil
	l.publish("1")
	l.post("rollback", http.StatusOK, "")
	l.want("the registry has it", "3", "1")
}

// Two instances on one tag: each moves by itself.
func TestRadianceUpdateBuildOfOne(t *testing.T) {
	l := newLabServer(t, nil)
	two := l.instance("main")
	two.ID, two.GPUs, two.Models[0].Name = "two", []int{1}, "second"
	if _, err := l.radiance.Add(two); err != nil {
		t.Fatal(err)
	}
	l.publish("2")
	l.post("update", http.StatusOK, "")
	l.want("main", "2", "1")
	if inst := l.instance("two"); inst.ImageDigest != "" || inst.ImageRef() != labImage || inst.PrevImage != "" {
		t.Errorf("the other instance: %+v", inst)
	}
	wantTexts(t, l.table(), []string{"Update two to the new build"}, []string{"Update main to"})
}

// A plugin set that does not fit the new build refuses it, and nothing
// changes.
func TestRadianceUpdateBuildRefused(t *testing.T) {
	l := newLabServer(t, func(inst *radiance.Instance) { inst.Plugins = "mine" })
	l.publish("2")
	l.eng.PluginsLogs = radiancetest.PluginLines("qwen4 @ iq8r")
	l.post("update", http.StatusBadRequest, "No plugin of "+labImage+" or of mine can load inkling")
	if inst := l.instance("main"); inst.ImageDigest != "" || inst.PrevImage != "" || inst.Plugins != "mine" {
		t.Errorf("changed: %+v", inst)
	}
	// The dialog then opens with the image as it was written.
	rec := waitRadianceSave(t, l.Server, radianceHTMX(l.Server, "POST", "/api/radiance/instances/main/update", nil))
	wantTexts(t, rec.Body.String(), []string{"No plugin of " + labImage, `value="` + labImage + `"`}, []string{"about 1 GB", labBuild("2")})
}

// An edit keeps the build of an image that stays, and cannot set one.
func TestRadianceEditBuild(t *testing.T) {
	l := newLabServer(t, func(inst *radiance.Instance) {
		inst.ImageDigest, inst.PrevImage, inst.PrevImageDigest = labBuild("2"), labImage, labBuild("1")
	})
	l.eng.Images[labRef("2")] = true
	edit := func(image, more string) {
		t.Helper()
		body := `{"gpus":[0],"image":"` + image + `","image_digest":"` + labBuild("7") + `","prev_image_digest":"` + labBuild("8") + `"` + more +
			`,"models":[{"name":"inkling","file":"o--r/inkling.rad","tp":1,"max_model_len":4096}]}`
		if rec := radianceAPI(l.Server, "PUT", "/api/radiance/instances/main", body); rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", image, rec.Code, rec.Body)
		}
	}
	edit(labImage, "")
	l.want("the same image", "2", "1")
	edit(labImage, `,"plugins":"other"`)
	l.want("another plugin set", "2", "2")
	edit(rad250, "")
	if inst := l.instance("main"); inst.Image != rad250 || inst.ImageDigest != "" || inst.PrevImage != labImage || inst.PrevImageDigest != labBuild("2") || inst.PrevPlugins != "other" {
		t.Errorf("another image: %+v", inst)
	}
	l.post("rollback", http.StatusOK, "")
	if inst := l.instance("main"); inst.ImageRef() != labRef("2") || inst.PrevImage != rad250 || inst.PrevImageDigest != "" {
		t.Errorf("back: %+v", inst)
	}

	body := strings.Replace(strings.Replace(radianceMainJSON, `"main"`, `"new"`, 1), `"gpus":[0]`, `"gpus":[1],"image_digest":"`+labBuild("7")+`"`, 1)
	body = strings.Replace(strings.Replace(body, `"inkling"`, `"n1"`, 1), `"minicpm"`, `"n2"`, 1)
	if rec := radianceAPI(l.Server, "POST", "/api/radiance/instances", body); rec.Code != http.StatusCreated || l.instance("new").ImageDigest != "" {
		t.Errorf("a new instance: %d %s", rec.Code, rec.Body)
	}
}

// The stock image has releases, and no builds to ask for.
func TestRadianceStockImageHasNoBuilds(t *testing.T) {
	l := newLabServer(t, func(inst *radiance.Instance) { inst.Image = rad241 })
	wantTexts(t, l.table(), []string{"update available: 2.5.0"}, []string{"new build"})
	if l.asked.Load() != 0 {
		t.Errorf("%d requests to a registry", l.asked.Load())
	}
}

// The page does not wait for a registry that does not answer.
func TestRadianceBuildsPageDoesNotWait(t *testing.T) {
	l := newLabServer(t, nil)
	stop := make(chan struct{})
	l.radianceDigests.read = func(context.Context, string) (string, error) { <-stop; return labBuild("2"), nil }
	page := make(chan string, 1)
	go func() { page <- radianceTable(l.Server) }()
	select {
	case p := <-page:
		wantTexts(t, p, []string{labImage}, []string{"new build"})
	case <-time.After(5 * time.Second):
		t.Fatal("the page waits")
	}
	close(stop)
	testutil.Eventually(t, func() bool { return strings.Contains(radianceTable(l.Server), "new build of latest") }, "the answer does not show")
}

func TestImageDigests(t *testing.T) {
	var none imageDigests
	if _, err := none.get(context.Background(), "x/y:1", time.Minute); err == nil {
		t.Error("a digest without a way to read it")
	}
	reads := map[string]int{}
	c := imageDigests{read: func(_ context.Context, image string) (string, error) {
		reads[image]++
		return "digest of " + image, nil
	}}
	get := func(image string) {
		t.Helper()
		if got, err := c.get(context.Background(), image, time.Minute); err != nil || got != "digest of "+image {
			t.Errorf("%s: %q, %v", image, got, err)
		}
	}
	get("a")
	get("a")
	get("b")
	if reads["a"] != 1 || reads["b"] != 1 {
		t.Errorf("reads %v", reads)
	}
	c.byImage["a"].aged = imageTagsTTL
	get("a")
	if reads["a"] != 2 {
		t.Errorf("an old answer: reads %v", reads)
	}
	c.byImage["a"].asked = time.Now().Add(-imageDigestKeep - time.Minute)
	get("b")
	if len(c.byImage) != 1 {
		t.Errorf("kept %d, want only b", len(c.byImage))
	}
}

// The pages say when the registry of a card's image does not give it.
func TestCardImageProblem(t *testing.T) {
	const (
		private = "Its registry does not give it without a login: the image is private, or it does not exist any more. A download will probably fail."
		gone    = "Its registry does not have it any more, so a download will fail."
		ghcr    = "ghcr.io/x/radiance-lab:1"
	)
	for name, tc := range map[string]struct {
		image  string
		err    error
		onDisk bool
		want   string
		asks   bool
	}{
		"there":            {ghcr, nil, false, "", true},
		"a login":          {ghcr, &containerapi.RegistryError{Status: http.StatusUnauthorized}, false, private, true},
		"forbidden":        {ghcr, &containerapi.RegistryError{Status: http.StatusForbidden}, false, private, true},
		"gone":             {ghcr, &containerapi.RegistryError{Status: http.StatusNotFound}, false, gone, true},
		"busy":             {ghcr, &containerapi.RegistryError{Status: http.StatusTooManyRequests}, false, "", true},
		"no network":       {ghcr, errors.New("no route to host"), false, "", true},
		"on the disk":      {ghcr, &containerapi.RegistryError{Status: http.StatusNotFound}, true, "", false},
		"the author's own": {"localhost/radiance-lab:1", &containerapi.RegistryError{Status: http.StatusNotFound}, false, "", false},
	} {
		t.Run(name, func(t *testing.T) {
			s := radianceCardServer(t, map[string]string{"o/r/README.md": "`" + tc.image + "`"}, map[string][]modelsource.RepoFile{"o/r": nil})
			s.engine.(*radiancetest.FakeEngine).Images[tc.image] = tc.onDisk
			asked := false
			s.cardDigests.read = func(_ context.Context, image string) (string, error) {
				asked = image == tc.image
				return labBuild("1"), tc.err
			}
			var want, not []string
			if want = []string{tc.want}; tc.want == "" {
				want, not = nil, []string{private, gone}
			}
			wantTexts(t, getRadianceCard(t, s, "o--r/m.rad"), append(want, tc.image), not)
			wantTexts(t, radianceHTMX(s, "GET", "/api/radiance/models/image?repo=o/r", nil).Body.String(), append(want, tc.image), not)
			api := radianceAPI(s, "GET", "/api/radiance/models/image?repo=o/r", "").Body.String()
			if has := strings.Contains(api, `"problem"`); has != (tc.want != "") || !strings.Contains(api, tc.want) {
				t.Errorf("API: %s", api)
			}
			if asked != tc.asks {
				t.Errorf("asked the registry: %v, want %v", asked, tc.asks)
			}
		})
	}
}
