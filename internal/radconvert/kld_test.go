package radconvert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseKLDReportAndConfigs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "kld-out-sample.json"))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := ParseKLDReport(raw)
	if err != nil {
		t.Fatalf("ParseKLDReport: %v", err)
	}
	if rep.MeanKLD != 0.0184 || rep.Top1Agreement != 0.9642 || rep.ScoredPositions != 16384 {
		t.Errorf("parsed report = %+v", rep)
	}
	// Radiance 2.13+ nested "all" + "kld" schema with p99_9 / p99_99.
	rad213 := `{
		"docs": 32,
		"all": {
			"positions": 1131,
			"kld": {"mean": 0.033244, "median": 0.012156, "p99": 0.32794, "p99_9": 1.592, "p99_99": 5.0698},
			"top1_agreement": 0.91335
		}
	}`
	rep2, err := ParseKLDReport([]byte(rad213))
	if err != nil {
		t.Fatalf("ParseKLDReport(radiance 2.13): %v", err)
	}
	if rep2.MeanKLD != 0.033244 || rep2.MedianKLD != 0.012156 || rep2.P99KLD != 0.32794 || rep2.P999KLD != 1.592 || rep2.P9999KLD != 5.0698 || rep2.Top1Agreement != 0.91335 || rep2.ScoredPositions != 1131 {
		t.Errorf("parsed radiance 2.13 report = %+v", rep2)
	}
	if _, err := ParseKLDReport([]byte(`{}`)); err == nil {
		t.Errorf("empty JSON should fail ParseKLDReport")
	}
	if _, err := ParseKLDReport([]byte(`not json`)); err == nil {
		t.Errorf("invalid JSON should fail ParseKLDReport")
	}

	// Combined calibration + kld-record config sets kld-top: 64 and calib-layers.
	calYAML, err := WriteCalibConfig("/models/rad/org--m", 2, "/data/starter.jsonl", "/data/calib", "0:24", true, "/data/kldref")
	if err != nil {
		t.Fatalf("WriteCalibConfig: %v", err)
	}
	s := string(calYAML)
	for _, want := range []string{"calib-dir: /data/calib", "calib-layers: \"0:24\"", "kld-record: /data/kldref", "kld-top: 64"} {
		if !strings.Contains(s, want) {
			t.Errorf("WriteCalibConfig missing %q:\n%s", want, s)
		}
	}

	refYAML, err := WriteKLDRefConfig("/models/rad/local--m/m.rad", 2, "/data/kldref", "/data/kld.json")
	if err != nil {
		t.Fatalf("WriteKLDRefConfig: %v", err)
	}
	if !strings.Contains(string(refYAML), "kld-ref: /data/kldref") || !strings.Contains(string(refYAML), "kld-out: /data/kld.json") {
		t.Errorf("WriteKLDRefConfig unexpected:\n%s", string(refYAML))
	}
}
