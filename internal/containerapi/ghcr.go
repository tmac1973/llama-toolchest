package containerapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ghcrBase is GitHub's container registry; tests point it at a fake.
var ghcrBase = "https://ghcr.io"

const (
	// ghcrTimeout bounds one tag list, with all its pages.
	ghcrTimeout = 10 * time.Second
	// ghcrPageSize and ghcrMaxPages: at most 1,000 tags are read.
	ghcrPageSize = 100
	ghcrMaxPages = 10
)

// GHCRTags lists the tags of a public image on ghcr.io ("owner/name"), in
// the registry's order. The registry gives no dates. It wants a token also
// for a public image, and gives one without a login.
func GHCRTags(ctx context.Context, repo string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, ghcrTimeout)
	defer cancel()
	var auth struct {
		Token string `json:"token"`
	}
	q := url.Values{"service": {"ghcr.io"}, "scope": {"repository:" + repo + ":pull"}}
	if _, err := ghcrGet(ctx, ghcrBase+"/token?"+q.Encode(), "", &auth); err != nil {
		return nil, fmt.Errorf("GHCR: %s: %w", repo, err)
	}
	var tags []string
	next := fmt.Sprintf("%s/v2/%s/tags/list?n=%d", ghcrBase, repo, ghcrPageSize)
	for range ghcrMaxPages {
		var page struct {
			Tags []string `json:"tags"`
		}
		link, err := ghcrGet(ctx, next, auth.Token, &page)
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

// ghcrGet reads the JSON answer of one request into out, and returns the
// answer's Link header.
func ghcrGet(ctx context.Context, u, token string, out any) (link string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
		return "", fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out); err != nil {
		return "", fmt.Errorf("reading the answer: %w", err)
	}
	return resp.Header.Get("Link"), nil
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
