package forks

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Avalon's experimental HRX runtime, the library its installer downloads
// when AVALON_HRX=1. The tag, file and hash are that installer's.
const (
	hrxTag       = "hrx-avalon-1213"
	hrxFile      = "libamdhip64.so.7"
	hrxSHA256    = "eb68267d2f32e2430efddbaf618796f9f52bda0f708b475eea9b594c4008806b"
	hrxURL       = "https://github.com/freriadoc/Avalon/releases/download/" + hrxTag + "/" + hrxFile
	hrxMaxQueues = "6"
	// hrxSymbol is the HIP entry Avalon looks up to tell HRX from ROCm.
	// A build without it can hang if the library is preloaded.
	hrxSymbol = "hipHRXSetDeviceEventSink"
)

// HRXPath is the HRX library in the data folder.
func HRXPath(dataDir string) string {
	return filepath.Join(dataDir, "hrx", hrxTag, hrxFile)
}

// InstallHRX downloads Avalon's HRX library when the copy in the data
// folder is missing or its SHA-256 does not match. A matching file is
// left as it is.
func InstallHRX(dataDir string) error {
	return installHRX(dataDir, hrxURL, hrxSHA256, httpGet)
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

// installHRX fetches url and stores it at HRXPath when the file there
// does not already have wantSHA. get is httpGet in production and a test
// server in tests.
func installHRX(dataDir, rawURL, wantSHA string, get func(string) (io.ReadCloser, error)) error {
	dest := HRXPath(dataDir)
	if got, err := fileSHA256(dest); err == nil && got == wantSHA {
		return nil
	}
	body, err := get(rawURL)
	if err != nil {
		return fmt.Errorf("downloading the HRX runtime: %w", err)
	}
	defer body.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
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
	if sum != wantSHA {
		os.Remove(part)
		return fmt.Errorf("HRX runtime hash is %s, want %s", sum, wantSHA)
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
// Avalon's HRX hooks. Preloading the library onto a build without them
// can hang, so start refuses that build.
func BinarySupportsHRX(path string) error {
	ok, err := fileContains(path, hrxSymbol)
	if err != nil {
		return fmt.Errorf("reading the build for HRX support: %w", err)
	}
	if !ok {
		return fmt.Errorf("this build has no HRX support (it does not contain %s); build Avalon again", hrxSymbol)
	}
	return nil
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
