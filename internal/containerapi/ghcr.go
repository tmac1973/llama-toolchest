package containerapi

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// ghcrBase is GitHub's container registry; tests point it at a fake.
var ghcrBase = "https://ghcr.io"

const (
	// ghcrPageSize and ghcrMaxPages: at most 1,000 tags are read.
	ghcrPageSize = 100
	ghcrMaxPages = 10
)

// GHCRTags lists the tags of a public image on ghcr.io ("owner/name"), in
// the registry's order. The registry gives no dates. It wants a token also
// for a public image, and gives one without a login.
func GHCRTags(ctx context.Context, repo string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	var auth struct {
		Token string `json:"token"`
	}
	q := url.Values{"service": {"ghcr.io"}, "scope": {"repository:" + repo + ":pull"}}
	if _, err := registryGet(ctx, ghcrBase+"/token?"+q.Encode(), "", &auth); err != nil {
		return nil, fmt.Errorf("GHCR: %s: %w", repo, err)
	}
	var tags []string
	next := fmt.Sprintf("%s/v2/%s/tags/list?n=%d", ghcrBase, repo, ghcrPageSize)
	for range ghcrMaxPages {
		var page struct {
			Tags []string `json:"tags"`
		}
		link, err := registryGet(ctx, next, auth.Token, &page)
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
