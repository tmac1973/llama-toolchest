package radiance

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// seccompProfile is upstream's deploy/compose/seccomp-radiance.json at
// radiance fe12b49 (Apache-2.0): Docker's default profile plus the calls
// Radiance needs beyond it (io_uring for the n-gram table, and the NUMA
// calls mbind and set_mempolicy that ROCm makes for host memory).
//
//go:embed seccomp-radiance.json
var seccompProfile []byte

// seccompJSON is the profile as one line of JSON.
var seccompJSON = func() string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, seccompProfile); err != nil {
		panic("radiance: bad embedded seccomp profile: " + err.Error())
	}
	return buf.String()
}()

// SeccompPath is where toolchest writes the profile for Podman,
// <data>/radiance/seccomp-radiance.json.
func SeccompPath(dataDir string) string {
	return filepath.Join(dataDir, "radiance", "seccomp-radiance.json")
}

// seccompOpt returns the SecurityOpt entry that applies the profile.
// Docker's API takes the profile's JSON text. Podman's takes a file
// path, which the Podman service opens on its own host: so for Podman
// the profile is written to the data folder, and the entry names that
// file by its path on the host.
// SeccompOpt returns the container SecurityOpt entry that applies Radiance's
// seccomp profile (JSON text for Docker, host file path for Podman).
func (p Placement) SeccompOpt() (string, error) { return p.seccompOpt() }

func (p Placement) seccompOpt() (string, error) {
	if p.Engine.Engine != "podman" {
		return "seccomp=" + seccompJSON, nil
	}
	path := SeccompPath(p.DataDir)
	if err := writeIfChanged(path, seccompProfile); err != nil {
		return "", fmt.Errorf("write the seccomp profile: %w", err)
	}
	host, err := p.hostPath(path)
	if err != nil {
		return "", fmt.Errorf("seccomp profile: %w", err)
	}
	return "seccomp=" + host, nil
}

// hostPath returns where a file toolchest sees at path is on the
// engine's host: the path itself on a host install, else the path below
// the host folder of the toolchest mount that holds it.
func (p Placement) hostPath(path string) (string, error) {
	if p.Mode == PlaceHost {
		return filepath.EvalSymlinks(path)
	}
	var best string
	var host string
	for _, m := range p.Self.Mounts {
		if (m.Type != "bind" && m.Type != "volume") || !within(path, m.Target) || len(m.Target) <= len(best) {
			continue
		}
		best, host = m.Target, m.HostPath
	}
	if best == "" || host == "" {
		return "", fmt.Errorf("%s is not on a mount of the llama-toolchest container with a known host folder", path)
	}
	rel, _ := filepath.Rel(best, path)
	return filepath.Join(host, rel), nil
}

// writeIfChanged writes data to path unless the file already holds it.
func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}
