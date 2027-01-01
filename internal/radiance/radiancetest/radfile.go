package radiancetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// RadFile is the start of a .rad file with this architecture and
// quantisation: the header, then the string blob. It has no weights.
func RadFile(arch, quant string) []byte {
	const header = 248
	// The blob starts with an empty string, and the quantisation is last.
	strs := []byte("\x00" + arch + "\x00" + quant + "\x00")
	h := struct {
		Magic, Version                                               uint32
		Bytes, Arch, Name, Quant, Recipe, Created, Strings, StrBytes uint64
	}{0x31444152, 2, uint64(header + len(strs)), 1, 0, uint64(2 + len(arch)), 0, 0, header, uint64(len(strs))}
	var b bytes.Buffer
	binary.Write(&b, binary.LittleEndian, h)
	b.Write(make([]byte, header-b.Len()))
	b.Write(strs)
	return b.Bytes()
}

// RadFileVersion is a RadFile whose header has another format version.
func RadFileVersion(version uint32) []byte {
	out := RadFile("qwen4", "iq8r")
	binary.LittleEndian.PutUint32(out[4:], version)
	return out
}

// WriteRadFile puts a RadFile at file, a path in <modelsDir>/rad/.
func WriteRadFile(t testing.TB, modelsDir, file, arch, quant string) {
	t.Helper()
	p := filepath.Join(modelsDir, "rad", filepath.FromSlash(file))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, RadFile(arch, quant), 0o644); err != nil {
		t.Fatal(err)
	}
}

// PluginLines is the output of rad-info --plugins for an image whose
// architecture plugins serve pairs, each "<arch> @ <quant>" or
// "<arch> @ (unquantised)".
func PluginLines(pairs ...string) []string {
	return slices.Concat([]string{
		"I device: host backend, 1 device(s) [0:host]",
		"plugins on /opt/radiance/share/radiance",
		"   0 glm              0.1.0    kernels          4 kernel(s),   1 schema(s), built for gfx1201,gfx12-generic",
		"     /opt/radiance/share/radiance/kernels/glm.so",
	}, func() (rows []string) {
		for _, pair := range pairs {
			rows = append(rows, "   1 plugin           0.1.0    architecture  "+pair, "     /opt/radiance/share/radiance/architectures/plugin.so")
		}
		return rows
	}())
}

// WritePluginSet makes a plugin set with one architecture plugin in
// <modelsDir>/rad-plugins/.
func WritePluginSet(t testing.TB, modelsDir, name string) {
	t.Helper()
	dir := filepath.Join(modelsDir, "rad-plugins", name, "architectures")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.so"), []byte("plugin of "+name), 0o644); err != nil {
		t.Fatal(err)
	}
}

// PluginArchive is a .tar.gz with these entries, in order.
func PluginArchive(t testing.TB, entries ...tar.Header) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, h := range entries {
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		body := []byte("content of " + h.Name)
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len(body))
		}
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write(body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
