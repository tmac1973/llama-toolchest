package radconvert

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStockRecipesFixtures(t *testing.T) {
	tests := []struct {
		file       string
		wantFamily string
		wantCalib  bool
		minBPW     float64
		maxBPW     float64
		wantHint   string
	}{
		{
			file:       "gemma4-31b-dense-bf16-w4a8g-df2.recipe",
			wantFamily: "W4A8",
			wantCalib:  true,
			minBPW:     4.0,
			maxBPW:     6.5,
			wantHint:   "gemma4",
		},
		{
			file:       "inkling2-mini-iq4r-v4.recipe",
			wantFamily: "IQ4R",
			wantCalib:  true,
			minBPW:     4.0,
			maxBPW:     5.5,
			wantHint:   "inkling2",
		},
	}
	for _, tc := range tests {
		raw, err := os.ReadFile(filepath.Join("testdata", tc.file))
		if err != nil {
			t.Fatalf("read %s: %v", tc.file, err)
		}
		rec := ParseStockRecipe(tc.file, "/opt/radiance/share/radiance/recipes/"+tc.file, string(raw))
		if rec.QuantFamily != tc.wantFamily {
			t.Errorf("%s QuantFamily = %q, want %q", tc.file, rec.QuantFamily, tc.wantFamily)
		}
		if rec.NeedsCalib != tc.wantCalib {
			t.Errorf("%s NeedsCalib = %v, want %v", tc.file, rec.NeedsCalib, tc.wantCalib)
		}
		if rec.EstBPW < tc.minBPW || rec.EstBPW > tc.maxBPW {
			t.Errorf("%s EstBPW = %.2f, want in [%.2f, %.2f]", tc.file, rec.EstBPW, tc.minBPW, tc.maxBPW)
		}
		if rec.Description == "" {
			t.Errorf("%s Description is empty", tc.file)
		}
		foundHint := false
		for _, h := range rec.ArchHints {
			if h == tc.wantHint {
				foundHint = true
			}
		}
		if !foundHint {
			t.Errorf("%s ArchHints = %v, want %q", tc.file, rec.ArchHints, tc.wantHint)
		}
		if err := ValidateRecipe(rec.Content); err != nil {
			t.Errorf("%s ValidateRecipe failed: %v", tc.file, err)
		}
	}
}

func TestStripCalibration(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "inkling2-mini-iq4r-v4.recipe"))
	if err != nil {
		t.Fatal(err)
	}
	stripped := StripCalibration(string(raw))
	if err := ValidateRecipe(stripped); err != nil {
		t.Fatalf("stripped recipe failed validation: %v\n%s", err, stripped)
	}
	rec := ParseStockRecipe("inkling2-mini-iq4r-v4.recipe", "", stripped)
	if rec.NeedsCalib {
		t.Errorf("stripped recipe still has NeedsCalib=true:\n%s", stripped)
	}
	if !strings.Contains(stripped, "tcq_order=1") {
		t.Errorf("StripCalibration dropped neighboring option tcq_order=1:\n%s", stripped)
	}
}

func TestValidateRecipeErrors(t *testing.T) {
	cases := []struct {
		name string
		text string
	}{
		{"empty", "   \n"},
		{"unmatched quote", `blk.*.attn.weight rtn codes="i4`},
		{"path traversal", `blk.*.attn.weight gptq codes=i4 calib=../secret`},
		{"missing quantizer", `blk.*.attn.weight`},
		{"bad option", `blk.*.attn.weight rtn badopt`},
		{"unknown quantizer", `blk.*.attn.weight bogusquant codes=i4`},
	}
	for _, tc := range cases {
		if err := ValidateRecipe(tc.text); err == nil {
			t.Errorf("%s: expected error, got nil", tc.name)
		}
	}
	if err := ValidateRecipe("# pure bf16 identity recipe\n"); err != nil {
		t.Errorf("bf16 comment-only recipe failed: %v", err)
	}
}

func TestParseStockRecipeDraftAndSetFlags(t *testing.T) {
	content := `# gemma4-31b-dense-bf16-w4a8-df2.recipe -- Gemma 4 31B with RedHatAI's DFlash2 speculator.
#   rad-convert <gemma-4-31B-it> --draft-model <RedHatAI/gemma-4-31B-it-speculator.dflash2> \
#       --set quantization_config.quant_method=compressed-tensors -o out.rad
dflash.fc.weight rtn codes=i8 group=128 scale=f16 clamp=sym
blk.*.attn_q.weight rtn codes=i4 group=128 scale=f16
`
	rec := ParseStockRecipe("gemma4-31b-dense-bf16-w4a8-df2.recipe", "", content)
	if !rec.NeedsDraftModel {
		t.Errorf("expected NeedsDraftModel=true")
	}
	if rec.SuggestedDraftRepo != "RedHatAI/gemma-4-31B-it-speculator.dflash2" {
		t.Errorf("SuggestedDraftRepo = %q, want RedHatAI/gemma-4-31B-it-speculator.dflash2", rec.SuggestedDraftRepo)
	}
	if len(rec.ExtraSetFlags) != 1 || rec.ExtraSetFlags[0] != "quantization_config.quant_method=compressed-tensors" {
		t.Errorf("ExtraSetFlags = %v", rec.ExtraSetFlags)
	}
}
