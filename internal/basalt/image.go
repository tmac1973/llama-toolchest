package basalt

import (
	"slices"
	"strconv"
	"strings"
)

// ImageRepo is toolchest's own Basalt image, built and published by
// .github/workflows/basalt-image.yml. Its tags are Basalt's releases, such
// as "0.11.0". There is no "latest": each instance pins a version.
const ImageRepo = "ghcr.io/tmac1973/basalt"

// DefaultImage is the image of a new instance: the version that this
// toolchest was tested with.
const DefaultImage = ImageRepo + ":0.11.0"

// parseVersion reads "0.11.0"; ok is false for any other text.
func parseVersion(s string) (v [3]int, ok bool) {
	parts := strings.Split(s, ".")
	if len(parts) != len(v) {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || strconv.Itoa(n) != p {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func compareVersions(a, b string) int {
	x, _ := parseVersion(a)
	y, _ := parseVersion(b)
	return slices.Compare(x[:], y[:])
}

// IsVersion reports whether a tag is a Basalt release.
func IsVersion(tag string) bool {
	_, ok := parseVersion(tag)
	return ok
}

// Versions are the releases among tags, the newest first, each once.
func Versions(tags []string) []string {
	out := slices.DeleteFunc(slices.Clone(tags), func(tag string) bool { return !IsVersion(tag) })
	slices.SortFunc(out, func(a, b string) int { return compareVersions(b, a) })
	return slices.Compact(out)
}

// ImageVersion is the release in the name of an image of ImageRepo, and ""
// for any other image.
func ImageVersion(image string) string {
	if tag, ok := strings.CutPrefix(image, ImageRepo+":"); ok && IsVersion(tag) {
		return tag
	}
	return ""
}

// NewerVersion is the newest of versions when it is newer than an image of
// ImageRepo. It is "" when there is none, and for any other image.
func NewerVersion(image string, versions []string) string {
	have, all := ImageVersion(image), Versions(versions)
	if have == "" || len(all) == 0 || compareVersions(all[0], have) <= 0 {
		return ""
	}
	return all[0]
}
