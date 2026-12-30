package managed

import (
	"slices"
	"strconv"
	"strings"
)

// Releases are the releases of an engine's image. A release has a tag of
// the form "0.11.0", with Suffix after it.
type Releases struct {
	// Repo is the image without a tag, such as "ghcr.io/tmac1973/basalt".
	Repo string
	// Suffix is what each tag has after the version, such as "-cuda13" for
	// an image that comes in several builds; "" when there is one.
	Suffix string
}

// parse reads the version in a tag; ok is false for a tag that is not a
// release.
func (r Releases) parse(tag string) (v [3]int, ok bool) {
	version, ok := strings.CutSuffix(tag, r.Suffix)
	parts := strings.Split(version, ".")
	if !ok || len(parts) != len(v) {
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

func (r Releases) compare(a, b string) int {
	x, _ := r.parse(a)
	y, _ := r.parse(b)
	return slices.Compare(x[:], y[:])
}

// IsVersion reports whether a tag is a release.
func (r Releases) IsVersion(tag string) bool {
	_, ok := r.parse(tag)
	return ok
}

// Versions are the releases among tags, the newest first, each once.
func (r Releases) Versions(tags []string) []string {
	out := slices.DeleteFunc(slices.Clone(tags), func(tag string) bool { return !r.IsVersion(tag) })
	slices.SortFunc(out, func(a, b string) int { return r.compare(b, a) })
	return slices.Compact(out)
}

// Number is the version in a release's tag, without Suffix.
func (r Releases) Number(tag string) string { return strings.TrimSuffix(tag, r.Suffix) }

// Image is the image of a release.
func (r Releases) Image(tag string) string { return r.Repo + ":" + tag }

// ImageVersion is the release in the name of an image of Repo, and "" for
// any other image.
func (r Releases) ImageVersion(image string) string {
	if tag, ok := strings.CutPrefix(image, r.Repo+":"); ok && r.IsVersion(tag) {
		return tag
	}
	return ""
}

// NewerVersion is the newest of versions when it is newer than an image of
// Repo. It is "" when there is none, and for any other image.
func (r Releases) NewerVersion(image string, versions []string) string {
	have, all := r.ImageVersion(image), r.Versions(versions)
	if have == "" || len(all) == 0 || r.compare(all[0], have) <= 0 {
		return ""
	}
	return all[0]
}
