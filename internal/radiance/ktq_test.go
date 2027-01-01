package radiance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/radiance/radiancetest"
)

// ktqSite is a server with these answers, by path; any other path is 404.
func ktqSite(t *testing.T, answers map[string]string) KTQClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := answers[r.URL.Path]
		switch {
		case !ok:
			http.NotFound(w, r)
		case body == "down":
			w.WriteHeader(http.StatusBadGateway)
		default:
			fmt.Fprint(w, body)
		}
	}))
	t.Cleanup(srv.Close)
	return KTQClient{Site: srv.URL}
}

const (
	ktqListPath     = "/api/v1/repos/ktquant/radiance-ktq/releases"
	ktqTestTag      = "ktq-2.14.0-r0.7.19"
	ktqManifestPath = "/ktquant/radiance-ktq/releases/download/" + ktqTestTag + "/plugin-manifest.json"
)

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestKTQBuilds(t *testing.T) {
	ctx := context.Background()
	got, err := ktqSite(t, map[string]string{ktqListPath: readTestdata(t, "ktq-releases.json")}).Builds(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 21 releases, of which ktq-2.13.0-r0.0.1-next is a pre-release.
	if len(got) != 20 {
		t.Errorf("%d builds", len(got))
	}
	first := got[0]
	if first.Tag != ktqTestTag || first.RadianceVersion != "2.14.0" || first.Build != "r0.7.19" || first.SizeBytes != 155542070 ||
		first.File != "radiance-ktq-2.14.0-r0.7.19-linux-x86_64-gfx1201.tar.gz" || first.Published.Format("2006-01-02") != "2026-12-31" ||
		first.SetName() != "radiance-ktq-2.14.0-r0.7.19" {
		t.Errorf("first: %+v", first)
	}

	// The order is by number, not by text or date.
	release := func(tag, more string) string {
		return fmt.Sprintf(`{"tag_name":%q,"assets":[{"name":"x.tar.gz.sha256","size":1},{"name":"x.tar.gz","size":5}]%s}`, tag, more)
	}
	got, err = ktqSite(t, map[string]string{ktqListPath: "[" + strings.Join([]string{
		release("ktq-2.9.0-r0.7.9", ""), release("ktq-2.10.0-r0.7.9", ""), release("ktq-2.10.0-r0.7.10", ""), release("ktq-2.10.0-r0.7", ""),
		release("ktq-2.11.0-r1", `,"draft":true`), release("ktq-2.11.0-r2", `,"prerelease":true`),
		release("v2.12.0", ""), release("ktq-2.12.0-r1/../x", ""), `{"tag_name":"ktq-2.12.0-r1","assets":[{"name":"notes.txt"}]}`,
	}, ",") + "]"}).Builds(ctx)
	var tags []string
	for _, b := range got {
		tags = append(tags, b.Tag)
	}
	if want := "ktq-2.10.0-r0.7.10 ktq-2.10.0-r0.7.9 ktq-2.10.0-r0.7 ktq-2.9.0-r0.7.9"; err != nil || strings.Join(tags, " ") != want {
		t.Errorf("got  %q, %v\nwant %q", tags, err, want)
	}

	// The archive of a build is the one with all plugins.
	got, err = ktqSite(t, map[string]string{ktqListPath: `[{"tag_name":"ktq-2.14.0-r0.8.0","assets":[
		{"name":"radiance-ktq-community-2.14.0-r0.8.0-linux-x86_64-gfx1201.tar.gz","size":1},
		{"name":"radiance-ktq-2.14.0-r0.8.0-linux-x86_64-gfx1201.tar.gz","size":3},
		{"name":"radiance-ktq-core-2.14.0-r0.8.0-linux-x86_64-gfx1201.tar.gz","size":2}]}]`}).Builds(ctx)
	if err != nil || len(got) != 1 || got[0].SizeBytes != 3 {
		t.Errorf("parts of a release: %+v, %v", got, err)
	}

	for name, tc := range map[string]struct{ answer, want string }{
		"no repository": {"", "has no repository ktquant/radiance-ktq"},
		"down":          {"down", "answered HTTP 502"},
		"a login page":  {"<html>", "could not be read"},
		"too large":     {strings.Repeat(" ", ktqListLimit+1), "is too large"},
	} {
		answers := map[string]string{}
		if tc.answer != "" {
			answers[ktqListPath] = tc.answer
		}
		if _, err := ktqSite(t, answers).Builds(ctx); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := (KTQClient{Site: "http://127.0.0.1:1"}).Builds(ctx); err == nil || !strings.HasPrefix(err.Error(), "127.0.0.1:1 did not answer: ") {
		t.Errorf("no server: %v", err)
	}
}

func TestKTQManifest(t *testing.T) {
	ctx := context.Background()
	good := readTestdata(t, "ktq-manifest.json")
	m, err := ktqSite(t, map[string]string{ktqManifestPath: good}).Manifest(ctx, ktqTestTag)
	if err != nil {
		t.Fatal(err)
	}
	if m.File != "radiance-ktq-2.14.0-r0.7.19-linux-x86_64-gfx1201.tar.gz" || m.SizeBytes != 155542070 ||
		m.SHA256 != "92f376792698c28c38f6e6e3047293f6bd6bd005ea7543a9ae413a6fcbe70fb6" {
		t.Errorf("manifest %+v", m)
	}
	if !m.Supports([]string{"gfx1100", "gfx1200"}) || m.Supports([]string{"gfx1100"}) || m.Supports(nil) {
		t.Errorf("GPUs %q", m.GPUTargets)
	}

	for name, tc := range map[string]struct{ old, now, want string }{
		"another format":   {`"schema_version": 1`, `"schema_version": 2`, "its format is version 2"},
		"another build":    {`"version": "ktq-2.14.0-r0.7.19"`, `"version": "ktq-2.14.0-r0.7.18"`, `it is for "ktq-2.14.0-r0.7.18"`},
		"another Radiance": {`"radiance_version": "2.14.0"`, `"radiance_version": "2.13.0"`, `it is for Radiance "2.13.0"`},
		"a short checksum": {`92f376`, ``, "its SHA-256 is"},
		"a path":           {`"filename": "radiance-ktq`, `"filename": "../radiance-ktq`, "its file name is"},
		"another name":     {`r0.7.19-linux-x86_64-gfx1201.tar.gz`, `r0.7.1.tar.gz`, "its file name is"},
		"no size":          {`"size_bytes": 155542070`, `"size_bytes": 0`, "its size is 0 bytes"},
		"too large":        {`"size_bytes": 155542070`, `"size_bytes": 1073741825`, "its size is 1073741825 bytes"},
		"another system":   {`"arch": "x86_64"`, `"arch": "aarch64"`, "no file for linux on x86_64"},
	} {
		if strings.Count(good, tc.old) != 1 {
			t.Fatalf("%s: %d matches of %s", name, strings.Count(good, tc.old), tc.old)
		}
		bad := strings.Replace(good, tc.old, tc.now, 1)
		_, err := ktqSite(t, map[string]string{ktqManifestPath: bad}).Manifest(ctx, ktqTestTag)
		if err == nil || !strings.Contains(err.Error(), "the manifest of "+ktqTestTag+" cannot be used: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// Since r0.8.0 a release has several plugins. The archive with all of
	// them is the one of radiance-ktq, wherever it is in the list.
	const tag8 = "ktq-2.14.0-r0.8.0"
	path8 := strings.Replace(ktqManifestPath, ktqTestTag, tag8, 1)
	plugins := readTestdata(t, "ktq-manifest-plugins.json")
	m, err = ktqSite(t, map[string]string{path8: plugins}).Manifest(ctx, tag8)
	if err != nil || m.File != "radiance-ktq-2.14.0-r0.8.0-linux-x86_64-gfx1201.tar.gz" || m.SizeBytes != 166921797 ||
		m.SHA256 != "f5798ce361fe294ede08ad111c93a524f296953358b9ef8b18475ab01000eb23" || !m.Supports([]string{"gfx1201"}) {
		t.Errorf("several plugins: %+v, %v", m, err)
	}
	parts := strings.Replace(plugins, `"name": "radiance-ktq",`, `"name": "other",`, 1)
	if _, err := ktqSite(t, map[string]string{path8: parts}).Manifest(ctx, tag8); !errors.Is(err, ErrKTQManifest) {
		t.Errorf("only parts: %v", err)
	}
	for _, tag := range []string{"ktq-2.14.0-r0.7.20", "ktq-2.14.0-r0.7.19/..", "latest", ""} {
		if _, err := ktqSite(t, map[string]string{ktqManifestPath: good}).Manifest(ctx, tag); !errors.Is(err, ErrKTQUnknown) {
			t.Errorf("tag %q: %v", tag, err)
		}
	}
}

func TestUnpackPlugins(t *testing.T) {
	// Everyone can read a set, also when toolchest's files are its own.
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })
	dir := func(name string) tar.Header { return tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o700} }
	file := func(name string) tar.Header { return tar.Header{Name: name, Mode: 0o4600} }
	good := []tar.Header{dir("ktq/"), file("ktq/LICENSE"), dir("ktq/kernels/"), file("ktq/kernels/k.so"), file("ktq/architectures/deep/a.so")}
	many := append([]tar.Header{}, good...)
	for i := range unpackMaxEntries {
		many = append(many, file(fmt.Sprintf("ktq/f%d", i)))
	}
	whole := radiancetest.PluginArchive(t, good...)

	// A file that says that it has 5 GiB.
	var huge bytes.Buffer
	gz := gzip.NewWriter(&huge)
	tar.NewWriter(gz).WriteHeader(&tar.Header{Name: "ktq/kernels/k.so", Typeflag: tar.TypeReg, Mode: 0o644, Size: 5 << 30})
	gz.Close()

	for name, tc := range map[string]struct {
		archive []byte
		want    string // "" is a set
	}{
		"good":             {whole, ""},
		"with ./":          {radiancetest.PluginArchive(t, dir("./"), dir("./ktq/"), file("./ktq/kernels/k.so"), file("./ktq/LICENSE")), ""},
		"up":               {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), file("../x")), `leads out of it: "../x"`},
		"up inside":        {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), file("ktq/../../x")), "leads out of it"},
		"absolute":         {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), file("/etc/x")), `leads out of it: "/etc/x"`},
		"a symlink":        {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), tar.Header{Name: "ktq/l", Typeflag: tar.TypeSymlink, Linkname: "/etc"}), "not a file or a folder"},
		"a hard link":      {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), tar.Header{Name: "ktq/l", Typeflag: tar.TypeLink, Linkname: "ktq/kernels/k.so"}), "not a file or a folder"},
		"a device":         {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), tar.Header{Name: "ktq/d", Typeflag: tar.TypeChar}), "not a file or a folder"},
		"two folders":      {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), file("other/x")), "more than one folder at its top"},
		"no folder":        {radiancetest.PluginArchive(t, file("k.so")), "more than one folder at its top"},
		"the same file":    {radiancetest.PluginArchive(t, file("ktq/kernels/k.so"), file("ktq/kernels/k.so")), "file exists"},
		"too many entries": {radiancetest.PluginArchive(t, many...), "more than 10000 entries"},
		"too large":        {huge.Bytes(), "more than 4 GiB"},
		"no plugins":       {radiancetest.PluginArchive(t, file("ktq/LICENSE"), file("ktq/kernels/readme.txt")), "no Radiance plugins"},
		"cut off":          {whole[:len(whole)-20], "could not be read"},
		"not an archive":   {[]byte("<html>"), "could not be read"},
	} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "models", "rad-plugins")
			archive := filepath.Join(root, ".download", "a.tar.gz")
			// What a try that was stopped left.
			stale := filepath.Join(root, ".set.part", "kernels", "stale.so")
			for p, body := range map[string][]byte{archive: tc.archive, stale: nil} {
				if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := UnpackPlugins(archive, root, "set")
			if (err == nil) != (tc.want == "") || (err != nil && !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			var names []string
			entries, _ := os.ReadDir(root)
			for _, e := range entries {
				names = append(names, e.Name())
			}
			left, _ := os.ReadDir(filepath.Join(root, ".download"))
			want := ".download"
			if tc.want == "" {
				want = ".download set"
			}
			if strings.Join(names, " ") != want || len(left) != 0 {
				t.Errorf("on the disk: %q, downloads %v", names, left)
			}
			if out, _ := os.ReadDir(base); len(out) != 1 {
				t.Errorf("outside the folder: %v", out)
			}
			if tc.want != "" {
				return
			}
			for p, mode := range map[string]os.FileMode{"": os.ModeDir | 0o755, "kernels": os.ModeDir | 0o755, "kernels/k.so": 0o644, "LICENSE": 0o644} {
				if info, err := os.Stat(filepath.Join(root, "set", p)); err != nil || info.Mode() != mode {
					t.Errorf("%q: %v, %v", p, info, err)
				}
			}
			if _, err := os.Stat(filepath.Join(root, "set", "kernels", "stale.so")); err == nil {
				t.Error("a file of the earlier try is in the set")
			}
		})
	}
}

// A folder with the set's name that holds something else stays as it is.
func TestUnpackPluginsKeepsAFolder(t *testing.T) {
	root := t.TempDir()
	mine := filepath.Join(root, "set", "notes.txt")
	os.MkdirAll(filepath.Dir(mine), 0o755)
	os.WriteFile(mine, []byte("mine"), 0o644)
	archive := filepath.Join(root, "a.tar.gz")
	os.WriteFile(archive, radiancetest.PluginArchive(t, tar.Header{Name: "ktq/kernels/k.so", Mode: 0o644}), 0o644)
	if err := UnpackPlugins(archive, root, "set"); err == nil {
		t.Error("no error")
	}
	if b, _ := os.ReadFile(mine); string(b) != "mine" {
		t.Errorf("the folder changed: %q", b)
	}
}
