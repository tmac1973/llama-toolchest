package containerapi

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
)

// ghcrBase is GitHub's container registry; tests point it at a fake.
var ghcrBase = "https://ghcr.io"

const (
	// ghcrPageSize and ghcrMaxPages: at most 1,000 tags are read.
	ghcrPageSize = 100
	ghcrMaxPages = 10
)

// ghcrToken gets a token to read a public image. The registry wants one, and
// gives it without a login.
func ghcrToken(ctx context.Context, repo string) (string, error) {
	var auth struct {
		Token string `json:"token"`
	}
	q := url.Values{"service": {"ghcr.io"}, "scope": {"repository:" + repo + ":pull"}}
	if _, err := registryGet(ctx, ghcrBase+"/token?"+q.Encode(), "", &auth); err != nil {
		return "", fmt.Errorf("GHCR: %s: %w", repo, err)
	}
	return auth.Token, nil
}

// GHCRTags lists the tags of a public image on ghcr.io ("owner/name"), in
// the registry's order. The registry gives no dates.
func GHCRTags(ctx context.Context, repo string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	token, err := ghcrToken(ctx, repo)
	if err != nil {
		return nil, err
	}
	var tags []string
	next := fmt.Sprintf("%s/v2/%s/tags/list?n=%d", ghcrBase, repo, ghcrPageSize)
	for range ghcrMaxPages {
		var page struct {
			Tags []string `json:"tags"`
		}
		link, err := registryGet(ctx, next, token, &page)
		if err != nil {
			return nil, fmt.Errorf("GHCR: %s: %w", repo, err)
		}
		tags = append(tags, page.Tags...)
		if next = ghcrNextPage(link); next == "" {
			break
		}
	}
	return tags, nil
}

// ghcrNextPage is the address of the next page in a Link header such as
// `</v2/owner/name/tags/list?last=0.9.0&n=100>; rel="next"`. It is "" on
// the last page, and for an address on another host, which must not get
// the token.
func ghcrNextPage(link string) string {
	target, params, ok := strings.Cut(strings.TrimPrefix(link, "<"), ">")
	if !ok || !strings.Contains(params, `rel="next"`) {
		return ""
	}
	base, err := url.Parse(ghcrBase)
	if err != nil {
		return ""
	}
	next, err := base.Parse(target)
	if err != nil || next.Scheme != base.Scheme || next.Host != base.Host {
		return ""
	}
	return next.String()
}

// The types of a manifest: that of one image, and that of a list with an
// image for each platform.
var manifestTypes = []string{
	"application/vnd.oci.image.manifest.v1+json", "application/vnd.docker.distribution.manifest.v2+json",
	"application/vnd.oci.image.index.v1+json", "application/vnd.docker.distribution.manifest.list.v2+json",
}

// GHCRImageSize is how many bytes a pull of a public image on ghcr.io gets,
// for this machine's platform: the sum of its layers, which are compressed.
func GHCRImageSize(ctx context.Context, repo, tag string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	token, err := ghcrToken(ctx, repo)
	if err != nil {
		return 0, err
	}
	fail := func(err error) (int64, error) { return 0, fmt.Errorf("GHCR: %s:%s: %w", repo, tag, err) }
	// A list has the digest of the image, which is asked for next.
	for ref := tag; ref != ""; {
		var manifest struct {
			Layers []struct {
				Size int64 `json:"size"`
			} `json:"layers"`
			Manifests []struct {
				Digest   string `json:"digest"`
				Platform struct {
					OS           string `json:"os"`
					Architecture string `json:"architecture"`
				} `json:"platform"`
			} `json:"manifests"`
		}
		if _, err := registryGet(ctx, ghcrBase+"/v2/"+repo+"/manifests/"+url.PathEscape(ref), token, &manifest, manifestTypes...); err != nil {
			return fail(err)
		}
		var size int64
		for _, layer := range manifest.Layers {
			size += layer.Size
		}
		if size > 0 {
			return size, nil
		}
		listed := ref != tag
		ref = ""
		for _, m := range manifest.Manifests {
			if !listed && m.Platform.OS == "linux" && m.Platform.Architecture == runtime.GOARCH {
				ref = m.Digest
			}
		}
	}
	return fail(errors.New("the registry does not say the size"))
}
