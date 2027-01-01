package radiance

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// radiance-ktq is the plugin set for models in the KTQ and EXL3 formats
// (#1076). Its publisher has a release for each build, and a build fits
// one Radiance release.

const (
	// KTQName is the plugin set's name.
	KTQName = "radiance-ktq"
	// KTQSite is the server with radiance-ktq's releases, and KTQRepo the
	// repository there.
	KTQSite = "https://git.stilldeadco.de"
	KTQRepo = "ktquant/radiance-ktq"

	ktqTimeout = 15 * time.Second
	// The list of 50 releases is about 600 KB, mostly release notes.
	ktqListLimit     = 4 << 20
	ktqManifestLimit = 64 << 10
	// ktqMaxArchive is the largest download; a build is about 156 MB.
	ktqMaxArchive = 1 << 30
)

var (
	ktqTag  = regexp.MustCompile(`^ktq-(\d+\.\d+\.\d+)-(r\d+(?:\.\d+)*)$`)
	ktqFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.tar\.gz$`)
	// ktqPart is an archive with only some of a release's plugins. Since
	// r0.8.0 a release has two of them beside the one with all plugins.
	ktqPart   = regexp.MustCompile(`^radiance-ktq-(core|community)-`)
	sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ErrKTQUnknown is a build that the site does not have.
var ErrKTQUnknown = errors.New("radiance-ktq has no such build")

// ErrKTQManifest is a manifest that was read but that toolchest cannot use.
var ErrKTQManifest = errors.New("cannot be used")

// KTQBuild is one published build of radiance-ktq.
type KTQBuild struct {
	// Tag is the release's tag, "ktq-2.14.0-r0.7.19": the Radiance
	// release it is for, and the build.
	Tag, RadianceVersion, Build string
	// File is the release's archive, and SizeBytes its size.
	File      string
	SizeBytes int64
	Published time.Time
}

// ParseKTQTag reads the tag of a build. Only a tag that it accepts may go
// into an address or a path.
func ParseKTQTag(tag string) (KTQBuild, bool) {
	m := ktqTag.FindStringSubmatch(tag)
	if m == nil {
		return KTQBuild{}, false
	}
	return KTQBuild{Tag: tag, RadianceVersion: m[1], Build: m[2]}, true
}

// SetName is the name of the plugin set that the build becomes.
func (b KTQBuild) SetName() string { return "radiance-" + b.Tag }

// KTQSetBuild is the build that a plugin set is, by its name; false for
// every other set, and for no set.
func KTQSetBuild(name string) (KTQBuild, bool) {
	tag, ok := strings.CutPrefix(name, "radiance-")
	if !ok {
		return KTQBuild{}, false
	}
	return ParseKTQTag(tag)
}

// KTQManifest is what a release says of its archive.
type KTQManifest struct {
	File      string
	SizeBytes int64
	SHA256    string
	// GPUTargets are the GPU architectures that the plugins are built for.
	GPUTargets []string
}

// Supports reports whether the build has plugins for one of these GPU
// architectures.
func (m KTQManifest) Supports(archs []string) bool {
	return slices.ContainsFunc(archs, func(a string) bool { return slices.Contains(m.GPUTargets, a) })
}

// KTQClient reads radiance-ktq's releases.
type KTQClient struct {
	// Site is the server, KTQSite outside tests.
	Site string
}

// FileURL is the address of a release's file.
func (c KTQClient) FileURL(tag, file string) string {
	return c.Site + "/" + KTQRepo + "/releases/download/" + url.PathEscape(tag) + "/" + url.PathEscape(file)
}

// Builds lists the published builds: those for the newest Radiance release
// first, and of these the newest build first. Drafts, pre-releases and
// releases without an archive are left out.
func (c KTQClient) Builds(ctx context.Context) ([]KTQBuild, error) {
	var releases []struct {
		Tag        string    `json:"tag_name"`
		Draft      bool      `json:"draft"`
		Prerelease bool      `json:"prerelease"`
		Published  time.Time `json:"published_at"`
		Assets     []struct {
			Name string `json:"name"`
			Size int64  `json:"size"`
		} `json:"assets"`
	}
	err := c.get(ctx, c.Site+"/api/v1/repos/"+KTQRepo+"/releases?limit=50", ktqListLimit, &releases)
	if errors.Is(err, ErrKTQUnknown) {
		return nil, fmt.Errorf("%s has no repository %s", c.Site, KTQRepo)
	}
	if err != nil {
		return nil, err
	}
	var out []KTQBuild
	for _, r := range releases {
		b, ok := ParseKTQTag(r.Tag)
		if !ok || r.Draft || r.Prerelease {
			continue
		}
		for _, a := range r.Assets {
			if ktqFile.MatchString(a.Name) && !ktqPart.MatchString(a.Name) {
				b.File, b.SizeBytes, b.Published = a.Name, a.Size, r.Published
				out = append(out, b)
				break
			}
		}
	}
	slices.SortStableFunc(out, func(a, b KTQBuild) int {
		return cmp.Or(CompareVersions(b.RadianceVersion, a.RadianceVersion), CompareVersions(b.Build, a.Build))
	})
	return out, nil
}

// CompareVersions compares two versions or two builds number by number, so
// that r0.7.10 is newer than r0.7.9.
func CompareVersions(a, b string) int {
	numbers := func(s string) (out []int) {
		for _, p := range strings.Split(strings.TrimPrefix(s, "r"), ".") {
			n, _ := strconv.Atoi(p)
			out = append(out, n)
		}
		return out
	}
	return slices.Compare(numbers(a), numbers(b))
}

// Manifest reads what the release of a build says of its archive, and
// refuses one that does not belong to the tag. An unknown tag is
// ErrKTQUnknown.
func (c KTQClient) Manifest(ctx context.Context, tag string) (KTQManifest, error) {
	b, ok := ParseKTQTag(tag)
	if !ok {
		return KTQManifest{}, ErrKTQUnknown
	}
	type asset struct {
		File       string   `json:"filename"`
		OS         string   `json:"os"`
		Arch       string   `json:"arch"`
		GPUTargets []string `json:"gpu_targets"`
		SizeBytes  int64    `json:"size_bytes"`
		SHA256     string   `json:"sha256"`
	}
	var raw struct {
		Schema          int    `json:"schema_version"`
		Version         string `json:"version"`
		RadianceVersion string `json:"radiance_version"`
		// Assets are the archives up to r0.7.20. Since r0.8.0 a release has
		// several plugins with archives of their own; the one that is named
		// as the set has all of them.
		Assets  []asset `json:"assets"`
		Plugins []struct {
			Name   string  `json:"name"`
			Assets []asset `json:"assets"`
		} `json:"plugins"`
	}
	if err := c.get(ctx, c.FileURL(tag, "plugin-manifest.json"), ktqManifestLimit, &raw); err != nil {
		return KTQManifest{}, err
	}
	bad := func(format string, a ...any) (KTQManifest, error) {
		return KTQManifest{}, fmt.Errorf("the manifest of %s %w: %s", tag, ErrKTQManifest, fmt.Sprintf(format, a...))
	}
	switch {
	case raw.Schema != 1:
		return bad("its format is version %d, and toolchest knows version 1", raw.Schema)
	case raw.Version != tag:
		return bad("it is for %q", raw.Version)
	case raw.RadianceVersion != b.RadianceVersion:
		return bad("it is for Radiance %q", raw.RadianceVersion)
	}
	assets := raw.Assets
	for _, p := range raw.Plugins {
		if p.Name == KTQName {
			assets = append(assets, p.Assets...)
		}
	}
	for _, a := range assets {
		if a.OS != "linux" || a.Arch != "x86_64" {
			continue
		}
		switch {
		// The downloader knows a download by its file name, so the name
		// must keep two builds apart.
		case !ktqFile.MatchString(a.File) || !strings.Contains(a.File, b.RadianceVersion+"-"+b.Build):
			return bad("its file name is %q", a.File)
		case !sha256Hex.MatchString(a.SHA256):
			return bad("its SHA-256 is %q", a.SHA256)
		case a.SizeBytes <= 0 || a.SizeBytes > ktqMaxArchive:
			return bad("its size is %d bytes", a.SizeBytes)
		}
		return KTQManifest{File: a.File, SizeBytes: a.SizeBytes, SHA256: a.SHA256, GPUTargets: a.GPUTargets}, nil
	}
	return bad("it has no file for linux on x86_64")
}

// get reads a JSON answer of at most limit bytes. HTTP 404 is
// ErrKTQUnknown.
func (c KTQClient) get(ctx context.Context, address string, limit int64, out any) error {
	ctx, cancel := context.WithTimeout(ctx, ktqTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var ue *url.Error // its text has the whole address
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("%s did not answer: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ErrKTQUnknown
	default:
		return fmt.Errorf("%s answered HTTP %d", req.URL.Host, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(body)) > limit {
		return fmt.Errorf("the answer of %s is too large", req.URL.Host)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("the answer of %s could not be read: %w", req.URL.Host, err)
	}
	return nil
}

const (
	// unpackMaxBytes and unpackMaxEntries stop an archive that would fill
	// the disk; a build is about 460 MB in 40 files.
	unpackMaxBytes   = 4 << 30
	unpackMaxEntries = 10000
)

// UnpackPlugins makes the plugin set <destRoot>/<name> from an archive, a
// .tar.gz with one folder, whose files become the set's. The set appears
// only when it is whole. The archive is deleted, also after an error,
// which leaves no set.
func UnpackPlugins(archive, destRoot, name string) (err error) {
	part := filepath.Join(destRoot, "."+name+".part")
	defer func() {
		err = errors.Join(err, os.RemoveAll(part), os.Remove(archive))
	}()
	// What an earlier try left.
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	if err := os.MkdirAll(part, 0o755); err != nil {
		return err
	}
	if err := untar(archive, part); err != nil {
		return err
	}
	if len(pluginFiles(part)) == 0 {
		return errors.New("the archive has no Radiance plugins")
	}
	// Radiance runs as another user, so everyone must be able to read the
	// set, whatever the archive and the umask say.
	err = filepath.WalkDir(part, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(p, 0o755)
		}
		return os.Chmod(p, 0o644)
	})
	if err != nil {
		return err
	}
	return os.Rename(part, filepath.Join(destRoot, name))
}

// untar unpacks the files and folders in an archive's one top folder into
// dir, an empty folder. It refuses every other kind of entry, so nothing
// that it writes can lead out of dir.
func untar(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("the archive could not be read: %w", err)
	}
	var top string
	var total int64
	tr := tar.NewReader(gz)
	for n := 1; ; n++ {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the archive could not be read: %w", err)
		}
		if n > unpackMaxEntries {
			return fmt.Errorf("the archive has more than %d entries", unpackMaxEntries)
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeDir {
			return fmt.Errorf("the archive has an entry that is not a file or a folder: %q", h.Name)
		}
		if !filepath.IsLocal(h.Name) {
			return fmt.Errorf("the archive has a path that leads out of it: %q", h.Name)
		}
		first, rest, _ := strings.Cut(path.Clean(h.Name), "/")
		if first == "." { // the entry "./"
			continue
		}
		if top == "" {
			top = first
		}
		if first != top || (rest == "" && h.Typeflag == tar.TypeReg) {
			return fmt.Errorf("the archive has more than one folder at its top: %q", h.Name)
		}
		dest := filepath.Join(dir, filepath.FromSlash(rest))
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dest, 0o755); err != nil {
				return err
			}
			continue
		}
		if total += h.Size; total > unpackMaxBytes {
			return fmt.Errorf("the archive has more than %d GiB of files", unpackMaxBytes>>30)
		}
		if err := writeEntry(dest, tr); err != nil {
			return fmt.Errorf("unpacking %q: %w", h.Name, err)
		}
	}
}

// writeEntry writes a file that is not there yet.
func writeEntry(dest string, r io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Close())
}
