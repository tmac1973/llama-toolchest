package forks

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/tmac1973/llama-toolchest/internal/atomicfile"
)

// Avalon's experimental HRX runtime, the library its installer downloads
// when AVALON_HRX=1. The release is not pinned here: each Avalon build
// reads install.sh from the source it compiles and records that release.
const (
	// HRXSpecFile is the recorded release, next to the build's llama-server.
	HRXSpecFile  = "hrx.json"
	hrxMaxQueues = "6"
	// hrxSymbol is the HIP entry Avalon looks up to tell HRX from ROCm.
	// A build without it can hang if the library is preloaded.
	hrxSymbol = "hipHRXSetDeviceEventSink"
)

var (
	hrxAssign = regexp.MustCompile(`^([A-Z][A-Z0-9_]*)=(.*)$`)
	hrxFileRe = regexp.MustCompile(`releases/download/\$HRX_TAG/([A-Za-z0-9][A-Za-z0-9._+-]*)`)
	hrxTagOK  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
	hrxFileOK = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
	hrxSHAOK  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// HRXSpec is the HRX library one Avalon build's installer downloads.
type HRXSpec struct {
	Tag    string `json:"tag"`
	SHA256 string `json:"sha256"`
	URL    string `json:"url"`
	File   string `json:"file"`
}

// HRXPath is the HRX library for spec in the data folder. Each release
// keeps its own file, so a newer build does not replace an older one's.
func HRXPath(dataDir string, spec HRXSpec) string {
	return filepath.Join(dataDir, "hrx", spec.Tag, spec.File)
}

// ParseHRXInstaller reads the HRX release from an Avalon install.sh.
// ok is false when the installer does not set HRX_TAG. A tag without a
// hash, a repository URL, or a file name is an error.
func ParseHRXInstaller(text string) (spec HRXSpec, ok bool, err error) {
	vals := map[string]string{}
	var file string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if m := hrxFileRe.FindStringSubmatch(line); m != nil && file == "" {
			file = m[1]
		}
		m := hrxAssign.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		vals[m[1]] = unquote(strings.TrimSpace(m[2]))
	}
	tag := vals["HRX_TAG"]
	if tag == "" {
		return HRXSpec{}, false, nil
	}
	repo := strings.TrimRight(vals["REPO_URL"], "/")
	spec = HRXSpec{Tag: tag, SHA256: vals["HRX_SHA256"], File: file, URL: repo + "/releases/download/" + tag + "/" + file}
	if err := spec.validate(); err != nil {
		return HRXSpec{}, false, fmt.Errorf("install.sh: %w", err)
	}
	return spec, true, nil
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

func (s HRXSpec) validate() error {
	switch {
	case !hrxTagOK.MatchString(s.Tag):
		return fmt.Errorf("HRX release tag %q", s.Tag)
	case !hrxFileOK.MatchString(s.File):
		return fmt.Errorf("HRX file %q", s.File)
	case !hrxSHAOK.MatchString(s.SHA256):
		return fmt.Errorf("HRX SHA-256 %q", s.SHA256)
	}
	u, err := url.Parse(s.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("HRX URL %q", s.URL)
	}
	want := "/releases/download/" + s.Tag + "/" + s.File
	if !strings.HasSuffix(u.Path, want) {
		return fmt.Errorf("HRX URL %q", s.URL)
	}
	return nil
}

// RecordHRXSpec reads install.sh in an Avalon checkout and writes the
// release it names into the build's directory. A checkout whose installer
// does not set HRX_TAG records nothing. Every build calls this, so the
// recorded release is the one in the source that was compiled.
func RecordHRXSpec(srcDir, outDir string) (HRXSpec, bool, error) {
	text, err := os.ReadFile(filepath.Join(srcDir, "install.sh"))
	if err != nil {
		if os.IsNotExist(err) {
			return HRXSpec{}, false, nil
		}
		return HRXSpec{}, false, err
	}
	spec, ok, err := ParseHRXInstaller(string(text))
	if err != nil || !ok {
		return HRXSpec{}, false, err
	}
	if err := WriteHRXSpec(outDir, spec); err != nil {
		return HRXSpec{}, false, err
	}
	return spec, true, nil
}

// WriteHRXSpec stores spec as HRXSpecFile in dir.
func WriteHRXSpec(dir string, spec HRXSpec) error {
	if err := spec.validate(); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return atomicfile.Write(filepath.Join(dir, HRXSpecFile), raw)
}

// ReadHRXSpec reads the release recorded next to a build's programs.
func ReadHRXSpec(dir string) (HRXSpec, error) {
	raw, err := os.ReadFile(filepath.Join(dir, HRXSpecFile))
	if err != nil {
		return HRXSpec{}, fmt.Errorf("reading the HRX release recorded for this build: %w", err)
	}
	var spec HRXSpec
	if err := json.Unmarshal(raw, &spec); err != nil {
		return HRXSpec{}, fmt.Errorf("HRX release record: %w", err)
	}
	if err := spec.validate(); err != nil {
		return HRXSpec{}, err
	}
	return spec, nil
}

// InstallHRX downloads spec's library when the copy in the data folder is
// missing or its SHA-256 does not match. A matching file is left as it is.
func InstallHRX(dataDir string, spec HRXSpec) error {
	if err := spec.validate(); err != nil {
		return err
	}
	return installHRX(dataDir, spec, httpGet)
}

func httpGet(rawURL string) (io.ReadCloser, error) {
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(rawURL)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", rawURL, resp.Status)
	}
	return resp.Body, nil
}

// installHRX fetches spec.URL and stores it at HRXPath when the file
// there does not already have spec.SHA256. get is httpGet in production
// and a test server in tests. spec is trusted: InstallHRX validates it,
// and tests pass a local URL.
func installHRX(dataDir string, spec HRXSpec, get func(string) (io.ReadCloser, error)) error {
	dest := HRXPath(dataDir, spec)
	if got, err := fileSHA256(dest); err == nil && got == spec.SHA256 {
		return nil
	}
	body, err := get(spec.URL)
	if err != nil {
		return fmt.Errorf("downloading the HRX runtime: %w", err)
	}
	defer body.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	// Each download writes its own temporary file, so a model-set
	// download and a start that fetch the same release at once do not
	// write into one file.
	f, err := os.CreateTemp(filepath.Dir(dest), filepath.Base(dest)+".*.part")
	if err != nil {
		return err
	}
	part := f.Name()
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		os.Remove(part)
		return err
	}
	h := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(f, h), body)
	closeErr := f.Close()
	if copyErr != nil {
		os.Remove(part)
		return copyErr
	}
	if closeErr != nil {
		os.Remove(part)
		return closeErr
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if sum != spec.SHA256 {
		os.Remove(part)
		return fmt.Errorf("HRX runtime hash is %s, want %s", sum, spec.SHA256)
	}
	if err := os.Rename(part, dest); err != nil {
		os.Remove(part)
		return err
	}
	return nil
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// HRXReady reports whether inst can start with the HRX runtime on this
// build. A switch that is off is ready. HRX needs the fork, a ROCm
// build, and one GPU. Two GPUs are refused: the runtime is measured on
// one gfx1100.
func (f Fork) HRXReady(inst Instance, backend string, gpuCount int) error {
	if !inst.HRX {
		return nil
	}
	if !f.HRX {
		return fmt.Errorf("%s has no HRX runtime", f.Name)
	}
	if backend != "rocm" {
		return fmt.Errorf("HRX runs on a ROCm build; this build is %s", backend)
	}
	if gpuCount != 1 {
		return fmt.Errorf("HRX runs on one GPU; this instance uses %d", gpuCount)
	}
	return nil
}

// BinarySupportsHRX reports whether a llama-server build contains
// Avalon's HRX hooks. The hook is a dlsym name. Avalon compiles it into
// libggml-hip, which sits next to llama-server, so the executable alone
// does not show it. Preloading the library onto a build without the
// hook can hang, so start refuses that build.
func BinarySupportsHRX(path string) error {
	ok, err := buildContains(path, hrxSymbol)
	if err != nil {
		return fmt.Errorf("reading the build for HRX support: %w", err)
	}
	if !ok {
		return fmt.Errorf("this build has no HRX support (it does not contain %s); build Avalon again", hrxSymbol)
	}
	return nil
}

// buildContains reports whether the executable or a shared library next
// to it holds needle. Versioned libraries are regular files; the soname
// links point at those files and are not read again.
func buildContains(path, needle string) (bool, error) {
	ok, err := fileContains(path, needle)
	if err != nil || ok {
		return ok, err
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return false, err
	}
	base := filepath.Base(path)
	for _, e := range entries {
		name := e.Name()
		if name == base || !sharedLibraryName(name) {
			continue
		}
		if e.Type()&os.ModeSymlink != 0 || !e.Type().IsRegular() {
			continue
		}
		ok, err = fileContains(filepath.Join(filepath.Dir(path), name), needle)
		if err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// sharedLibraryName reports a lib*.so* file, including a versioned name
// such as libggml-hip.so.0.28.0.
func sharedLibraryName(name string) bool {
	return strings.HasPrefix(name, "lib") && strings.Contains(name, ".so")
}

// fileContains reports whether path holds needle. The read keeps the
// tail of each chunk so a match that straddles two reads still counts.
func fileContains(path, needle string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	if needle == "" {
		return true, nil
	}
	buf := make([]byte, 64*1024)
	var hold []byte
	for {
		n, err := f.Read(buf)
		window := make([]byte, 0, len(hold)+n)
		window = append(window, hold...)
		window = append(window, buf[:n]...)
		if strings.Contains(string(window), needle) {
			return true, nil
		}
		keep := len(needle) - 1
		if len(window) >= keep {
			hold = append([]byte(nil), window[len(window)-keep:]...)
		} else {
			hold = append([]byte(nil), window...)
		}
		if err == io.EOF {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
}
