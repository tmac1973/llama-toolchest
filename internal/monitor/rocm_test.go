//go:build linux

package monitor

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/tmac1973/llama-toolchest/internal/builder"
)

// TestParseROCmGPUNames checks that rocmGPUNames keeps only the GPU
// agents of rocminfo output, in order, under a name that is never blank.
func TestParseROCmGPUNames(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want []string
	}{
		{
			// Issue #68: rocminfo lists the host CPU as an agent, and the
			// old name-blacklist let non-AMD CPUs (e.g. an Intel Xeon) leak
			// through and get labelled as "GPU 0". Selecting by Device Type
			// must drop the CPU agent regardless of its vendor. Abridged
			// rocminfo output: an Intel Xeon CPU agent followed by an AMD GPU.
			name: "skips the CPU",
			out: `ROCk module is loaded
=====================
HSA System Attributes
=====================
Runtime Version:         1.1
*******
Agent 1
*******
  Name:                    Intel(R) Xeon(R) W-2225 CPU @ 4.10GHz
  Uuid:                    CPU-XX
  Marketing Name:          Intel(R) Xeon(R) W-2225 CPU @ 4.10GHz
  Device Type:             CPU
  Pool Info:
    Pool 1
      Segment:               GLOBAL; FLAGS: FINE GRAINED
*******
Agent 2
*******
  Name:                    gfx1100
  Uuid:                    GPU-XX
  Marketing Name:          AMD Radeon RX 7900 XTX
  Device Type:             GPU
  Pool Info:
    Pool 1
      Segment:               GLOBAL; FLAGS: COARSE GRAINED
`,
			want: []string{"AMD Radeon RX 7900 XTX"},
		},
		{
			// GPU agents are returned in order and the CPU between/around
			// them is skipped.
			name: "multi GPU",
			out: `*******
Agent 1
*******
  Name:                    AMD Ryzen 9 7950X
  Marketing Name:          AMD Ryzen 9 7950X 16-Core Processor
  Device Type:             CPU
*******
Agent 2
*******
  Name:                    gfx1100
  Marketing Name:          AMD Radeon RX 7900 XTX
  Device Type:             GPU
*******
Agent 3
*******
  Name:                    gfx1100
  Marketing Name:          AMD Radeon RX 7900 XTX
  Device Type:             GPU
`,
			want: []string{"AMD Radeon RX 7900 XTX", "AMD Radeon RX 7900 XTX"},
		},
		{
			// A GPU agent with no marketing name: the gfx id stands in so
			// the entry is never blank.
			name: "falls back to the name",
			out: `*******
Agent 1
*******
  Name:                    AMD Eng Sample
  Marketing Name:          AMD Eng Sample
  Device Type:             CPU
*******
Agent 2
*******
  Name:                    gfx1151
  Marketing Name:
  Device Type:             GPU
`,
			want: []string{"gfx1151"},
		},
		{
			// Only a CPU agent: nothing is returned, so readGPUNameSysfs
			// falls back to a generic label rather than the CPU name.
			name: "no GPU",
			out: `*******
Agent 1
*******
  Name:                    Intel(R) Xeon(R) W-2225 CPU @ 4.10GHz
  Marketing Name:          Intel(R) Xeon(R) W-2225 CPU @ 4.10GHz
  Device Type:             CPU
`,
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := rocmGPUNames(builder.ParseROCmGPUAgents(tc.out))
			if len(tc.want) == 0 {
				if len(got) != 0 {
					t.Errorf("rocmGPUNames = %v; want empty", got)
				}
				return
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("rocmGPUNames = %v; want %v", got, tc.want)
			}
		})
	}
}

// TestKFDIndexByBDF guards the rocm-smi row mapping: rocm-smi orders
// its rows by PCI bus address while KFD topology (the order behind
// llama-server's ROCm<N> device names) can run the other way entirely
// — on a real quad-GPU board KFD listed c7, 83, 43, 03 while rocm-smi
// listed 03, 43, 83, c7. The PCI address is the only identity both
// share, so rows must resolve to KFD positions through it; matching by
// row position or by rocm-smi's "cardN" label paired one card's
// utilization with another card's VRAM (and produced duplicate GPU
// indices when a BMC display device shifted the DRM card numbering).
func TestKFDIndexByBDF(t *testing.T) {
	tmp := t.TempDir()
	// PCI device directories named by bus address, as sysfs does.
	bdfs := []string{"0000:c7:00.0", "0000:83:00.0", "0000:43:00.0", "0000:03:00.0"}
	var kfdDirs []string
	for i, bdf := range bdfs {
		target := filepath.Join(tmp, bdf)
		if err := os.Mkdir(target, 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(tmp, "renderD"+strconv.Itoa(128+i))
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		kfdDirs = append(kfdDirs, link)
	}

	m := kfdIndexByBDF(kfdDirs)
	if len(m) != 4 {
		t.Fatalf("kfdIndexByBDF returned %d entries; want 4", len(m))
	}
	// rocm-smi reports addresses uppercase; the map is keyed lowercase.
	for want, bdf := range bdfs {
		if got, ok := m[bdf]; !ok || got != want {
			t.Errorf("m[%q] = %d, %v; want %d, true", bdf, got, ok, want)
		}
	}
	if _, ok := m["0000:c9:00.0"]; ok {
		t.Error("BMC-style device not in KFD list must be absent from the map")
	}
}

// rocmGPUArchs must return the gfx target of each GPU agent, in
// the same order as rocmGPUNames, skipping CPU agents — it feeds
// the iGPU tagging that drives the model-config guard rails.
func TestParseROCmGPUArchs(t *testing.T) {
	out := `*******
Agent 1
*******
  Name:                    AMD Ryzen 7 9800X3D 8-Core Processor
  Marketing Name:          AMD Ryzen 7 9800X3D 8-Core Processor
  Device Type:             CPU
*******
Agent 2
*******
  Name:                    gfx1201
  Marketing Name:          AMD Radeon RX 9070 XT
  Device Type:             GPU
  Pool Info:
    Pool 1
      Name:                nested-pool-must-not-override
*******
Agent 3
*******
  Name:                    gfx1036
  Marketing Name:          AMD Ryzen 7 9800X3D 8-Core Processor
  Device Type:             GPU
`
	got := rocmGPUArchs(builder.ParseROCmGPUAgents(out))
	want := []string{"gfx1201", "gfx1036"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("rocmGPUArchs = %v; want %v", got, want)
	}
}

// The values an R9700 reports at idle: pwm1 51 of 255, 1083 RPM.
func TestReadFanHwmon(t *testing.T) {
	write := func(dir string, files map[string]string) {
		for name, v := range files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(v+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	dir := t.TempDir()
	write(dir, map[string]string{"pwm1": "51", "pwm1_max": "255", "fan1_input": "1083"})
	if pct, rpm, ok := readFanHwmon(dir); !ok || pct != 20 || rpm != 1083 {
		t.Errorf("got %d%% %d RPM ok=%v, want 20%% 1083 RPM", pct, rpm, ok)
	}

	// No pwm1_max: the scale is 0-255.
	dir = t.TempDir()
	write(dir, map[string]string{"pwm1": "255"})
	if pct, rpm, ok := readFanHwmon(dir); !ok || pct != 100 || rpm != 0 {
		t.Errorf("got %d%% %d RPM ok=%v, want 100%% and no RPM", pct, rpm, ok)
	}

	// Fans stopped while the card is cool: still a fan.
	dir = t.TempDir()
	write(dir, map[string]string{"pwm1": "0", "fan1_input": "0"})
	if pct, rpm, ok := readFanHwmon(dir); !ok || pct != 0 || rpm != 0 {
		t.Errorf("got %d%% %d RPM ok=%v, want a stopped fan", pct, rpm, ok)
	}

	// A card without a fan.
	if _, _, ok := readFanHwmon(t.TempDir()); ok {
		t.Error("a hwmon directory without fan files reported a fan")
	}
}

func TestCheckKFDCoverage(t *testing.T) {
	if err := checkKFDCoverage(2, 2); err != nil {
		t.Errorf("every KFD GPU listed: got %v, want nil", err)
	}
	// rocm-smi skipped one card: its rows would carry indices with a
	// gap, so GPU numbers in the UI and llama-server's devices differ.
	if err := checkKFDCoverage(1, 2); err == nil {
		t.Error("a GPU missing from rocm-smi: got nil, want an error")
	}
}

// parseKFDProperties reads the fields toolchest uses from a KFD node.
// The unique IDs are asmodean's two R9700s, which rocminfo prints as
// GPU-076bfd618766e98c and GPU-a15e10f258889315: 16 hex digits,
// zero-padded. An integrated GPU reports unique_id 0, which is no ID.
func TestParseKFDProperties(t *testing.T) {
	cases := []struct {
		props string
		want  kfdNode
	}{
		{"cpu_cores_count 16\ngfx_target_version 0\nlocation_id 0\n", kfdNode{minor: -1}},
		{"gfx_target_version 120001\ndrm_render_minor 128\nlocation_id 4352\nunique_id 534799576098859404\n",
			kfdNode{gfx: 120001, minor: 128, uniqueID: "076bfd618766e98c"}},
		{"gfx_target_version 120001\ndrm_render_minor 129\nunique_id 11627749920970674965\n",
			kfdNode{gfx: 120001, minor: 129, uniqueID: "a15e10f258889315"}},
		{"gfx_target_version 100306\ndrm_render_minor 130\nunique_id 0\n", kfdNode{gfx: 100306, minor: 130}},
		{"gfx_target_version 110000\ndrm_render_minor 131\nunique_id garbage\n", kfdNode{gfx: 110000, minor: 131}},
	}
	for _, c := range cases {
		if got := parseKFDProperties(c.props); got != c.want {
			t.Errorf("parseKFDProperties(%q) = %+v, want %+v", c.props, got, c.want)
		}
	}
}
