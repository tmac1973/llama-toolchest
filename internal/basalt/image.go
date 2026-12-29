package basalt

import "github.com/tmac1973/llama-toolchest/internal/managed"

// ImageRepo is toolchest's own Basalt image, built and published by
// .github/workflows/basalt-image.yml. Its tags are Basalt's releases, such
// as "0.11.0". There is no "latest": each instance pins a version.
const ImageRepo = "ghcr.io/tmac1973/basalt"

// DefaultImage is the image of a new instance: the version that this
// toolchest was tested with.
const DefaultImage = ImageRepo + ":0.11.0"

// Releases are the releases of toolchest's own image.
var Releases = managed.Releases{Repo: ImageRepo}

// IsVersion reports whether a tag is a Basalt release.
func IsVersion(tag string) bool { return Releases.IsVersion(tag) }

// Versions are the releases among tags, the newest first, each once.
func Versions(tags []string) []string { return Releases.Versions(tags) }

// ImageVersion is the release in the name of an image of ImageRepo, and ""
// for any other image.
func ImageVersion(image string) string { return Releases.ImageVersion(image) }

// NewerVersion is the newest of versions when it is newer than an image of
// ImageRepo. It is "" when there is none, and for any other image.
func NewerVersion(image string, versions []string) string {
	return Releases.NewerVersion(image, versions)
}
