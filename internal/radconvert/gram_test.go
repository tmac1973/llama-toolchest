package radconvert

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// hessianBytes is a <input>.safetensors calibration file for a k x k matrix
// whose value at row i, column j >= i is 1000*i + j.
func hessianBytes(t *testing.T, k int, meta map[string]string) []byte {
	t.Helper()
	size := int(triangleSize(k)) * 4
	hdr, err := json.Marshal(map[string]any{
		"__metadata__":  meta,
		"hessian_upper": map[string]any{"dtype": "F32", "shape": []int{size / 4}, "data_offsets": []int{0, size}},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := binary.LittleEndian.AppendUint64(nil, uint64(len(hdr)))
	out = append(out, hdr...)
	for i := range k {
		for j := i; j < k; j++ {
			out = binary.LittleEndian.AppendUint32(out, math.Float32bits(float32(1000*i+j)))
		}
	}
	return out
}

func TestFinishCalibrationDirWritesWholeMatrices(t *testing.T) {
	dir := t.TempDir()
	// More rows than one block, and not a multiple of it.
	const k = 150
	write := func(name string, meta map[string]string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), hessianBytes(t, k, meta), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const layer = "model.language_model.layers.3."
	write(layer+"input.safetensors", map[string]string{
		"k": "150", "rows": "1218",
		"linears": layer + "self_attn.q_proj," + layer + "self_attn.k_proj",
	})
	write("lm_head.input.safetensors", map[string]string{"k": "150", "rows": "7", "linears": "lm_head"})
	// Some plugins use Radiance's own weight names, and a rotated input.
	write("blk.0.attn_in.safetensors", map[string]string{
		"k": "150", "rows": "9", "linears": "blk.0.attn_kv", "domain": "128",
	})

	n, err := finishCalibrationDir(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ rows, domain int }{
		"blk.3.attn_q": {1218, 0}, "blk.3.attn_qg": {1218, 0}, "blk.3.attn_qkv": {1218, 0}, "blk.3.attn_k": {1218, 0},
		"output": {7, 0}, "blk.0.attn_kv": {9, 128},
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(want) || len(entries) != len(want) {
		t.Fatalf("weights = %d, files = %v; want %d of each", n, entries, len(want))
	}
	for name, w := range want {
		raw, err := os.ReadFile(gramPath(dir, name))
		if err != nil {
			t.Error(err)
			continue
		}
		le := binary.LittleEndian
		if string(raw[:8]) != "RADGRAM2" || le.Uint32(raw[8:]) != k || le.Uint32(raw[12:]) != 0 ||
			le.Uint64(raw[16:]) != uint64(w.rows) || le.Uint32(raw[24:]) != uint32(w.domain) || len(raw) != 32+k*k*4 {
			t.Fatalf("%s: header = %x, %d bytes", name, raw[:32], len(raw))
		}
		for i := range k {
			for j := range k {
				got := math.Float32frombits(le.Uint32(raw[32+(i*k+j)*4:]))
				if want := float32(1000*min(i, j) + max(i, j)); got != want {
					t.Fatalf("%s: value at %d,%d = %v, want %v", name, i, j, got, want)
				}
			}
		}
	}

	// A second call has nothing to do.
	if again, err := finishCalibrationDir(t.Context(), dir); err != nil || again != n {
		t.Errorf("second call = %d, %v; want %d", again, err, n)
	}
}

func TestFinishCalibrationDirRefusesBrokenFiles(t *testing.T) {
	good := map[string]string{"k": "4", "rows": "1", "linears": "a"}
	with := func(key, value string) map[string]string {
		m := map[string]string{}
		for k, v := range good {
			m[k] = v
		}
		m[key] = value
		return m
	}
	for name, raw := range map[string][]byte{
		"cut off":           hessianBytes(t, 4, good)[:60],
		"short data":        hessianBytes(t, 4, good)[:len(hessianBytes(t, 4, good))-4],
		"another width":     hessianBytes(t, 4, with("k", "5")),
		"a huge width":      hessianBytes(t, 4, with("k", "4000000000")),
		"no weight":         hessianBytes(t, 4, with("linears", "")),
		"a path as a name":  hessianBytes(t, 4, with("linears", "../../a")),
		"not a tensor file": []byte("this is not a tensor file"),
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "x.safetensors")
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := finishCalibrationDir(t.Context(), dir); err == nil || !strings.Contains(err.Error(), "x.safetensors") {
			t.Errorf("%s: error = %v, want one that names the file", name, err)
		}
		// The recorded data stays, so nothing is lost when a later version
		// can read it.
		if !exists(path) {
			t.Errorf("%s: the file is gone", name)
		}
	}
}
