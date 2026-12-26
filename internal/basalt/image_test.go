package basalt

import (
	"slices"
	"testing"
)

func TestVersions(t *testing.T) {
	got := Versions([]string{"0.9.0", "latest", "0.11.0", "sha-1a2b3c", "0.10.2", "v0.12.0", "0.12", "0.012.0", "0.9.0", "0.12.0-rc1", "0.-1.0"})
	if !slices.Equal(got, []string{"0.11.0", "0.10.2", "0.9.0"}) {
		t.Errorf("versions = %v", got)
	}
}

func TestNewerVersion(t *testing.T) {
	published := []string{"0.9.0", "0.11.0", "latest"}
	for image, want := range map[string]string{
		ImageRepo + ":0.9.0":                "0.11.0",
		ImageRepo + ":0.10.0":               "0.11.0",
		ImageRepo + ":0.11.0":               "",
		ImageRepo + ":0.12.0":               "",
		ImageRepo + ":test":                 "",
		ImageRepo:                           "",
		ImageRepo + ":0.9.0@sha256:0123":    "",
		"basalt:0.9.0":                      "",
		"ghcr.io/someone-else/basalt:0.9.0": "",
	} {
		if got := NewerVersion(image, published); got != want {
			t.Errorf("newer than %s: %q, want %q", image, got, want)
		}
	}
	if got := NewerVersion(ImageRepo+":0.9.0", nil); got != "" {
		t.Errorf("newer than 0.9.0 without a list: %q", got)
	}
	if ImageVersion(DefaultImage) == "" {
		t.Errorf("the default image %s has no version", DefaultImage)
	}
}
