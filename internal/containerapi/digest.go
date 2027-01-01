package containerapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// The digest of an image in its registry, which says exactly which build a
// tag has now. Any registry answers this in the same way, without a login
// for a public image (the OCI distribution API).

var (
	imageDigest = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	// remoteName is the full name of an image, registry/path, and remoteTag
	// its tag. Nothing else may come into the address of a request.
	remoteName = regexp.MustCompile(`^([A-Za-z0-9.-]+(?::[0-9]+)?)/([a-z0-9]+(?:(?:[._]|__|-+|/)[a-z0-9]+)*)$`)
	remoteTag  = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	// authParam is a parameter of a WWW-Authenticate header.
	authParam = regexp.MustCompile(`(\w+)="([^"]*)"`)
)

// IsDigest reports whether a text is the digest of an image,
// "sha256:<64 digits>".
func IsDigest(text string) bool { return imageDigest.MatchString(text) }

// IsLocalRef reports whether an image is only on the machine of who named
// it, by its name: one without a registry and an owner ("radiance:2.4.1"),
// or of localhost, which is what Podman calls an image that was built there.
func IsLocalRef(ref string) bool {
	first, _, ok := strings.Cut(ref, "/")
	return !ok || first == "localhost" || strings.HasPrefix(first, "localhost:")
}

// registryClient asks any registry. publicClient does not connect to this
// machine or the local network, for a name that a stranger wrote. Tests
// replace both.
var (
	registryClient = &http.Client{CheckRedirect: registryRedirect}
	publicClient   = &http.Client{CheckRedirect: registryRedirect, Transport: publicTransport()}
)

// registryRedirect follows a registry to another host, without the token
// that the first one gets.
func registryRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" || len(via) >= 5 {
		return errors.New("the registry sends the request to an address that is not followed")
	}
	if req.URL.Host != via[0].URL.Host {
		req.Header.Del("Authorization")
	}
	return nil
}

func publicTransport() *http.Transport {
	d := &net.Dialer{Timeout: registryTimeout, Control: func(_, address string, _ syscall.RawConn) error {
		if at, err := netip.ParseAddrPort(address); err != nil || !isPublic(at.Addr()) {
			return fmt.Errorf("%s is not a public address", address)
		}
		return nil
	}}
	return &http.Transport{DialContext: d.DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: registryTimeout, IdleConnTimeout: time.Minute}
}

// sharedAddresses are what carriers and VPNs such as Tailscale give out.
var sharedAddresses = netip.MustParsePrefix("100.64.0.0/10")

func isPublic(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !sharedAddresses.Contains(ip)
}

// RemoteDigest is the digest that the registry has under an image's tag,
// "latest" when the name has none. For a name with a digest it is that
// digest, when the registry still has it. An image that the registry does
// not give gets a RegistryError. A name without a registry is one of Docker
// Hub, and a local one (IsLocalRef) is an error without a request.
func RemoteDigest(ctx context.Context, ref string) (string, error) {
	return remoteDigest(ctx, registryClient, ref)
}

// PublicDigest is RemoteDigest for a name that a stranger wrote, such as in
// a model card. It asks only registries on the internet.
func PublicDigest(ctx context.Context, ref string) (string, error) {
	return remoteDigest(ctx, publicClient, ref)
}

func remoteDigest(ctx context.Context, client *http.Client, ref string) (string, error) {
	if IsLocalRef(ref) {
		return "", fmt.Errorf("%s is a local image", ref)
	}
	name, tag := SplitRef(QualifyRef(ref))
	if tag == "" {
		tag = "latest"
	}
	m := remoteName.FindStringSubmatch(name)
	if m == nil || !remoteTag.MatchString(tag) && !IsDigest(tag) {
		return "", fmt.Errorf("%q is not the name of an image", ref)
	}
	ctx, cancel := context.WithTimeout(ctx, registryTimeout)
	defer cancel()
	host := m[1]
	if host == "docker.io" || host == "index.docker.io" {
		host = "registry-1.docker.io"
	}
	// A HEAD does not count as a pull on Docker Hub.
	ask := func(token string) (*http.Response, error) {
		return registryAsk(ctx, client, http.MethodHead, "https://"+host+"/v2/"+m[2]+"/manifests/"+tag, token, manifestTypes...)
	}
	resp, err := ask("")
	var refused *RegistryError
	if errors.As(err, &refused) && refused.Status == http.StatusUnauthorized && refused.login != "" {
		var token string
		if token, err = registryToken(ctx, client, refused.login); err == nil {
			resp, err = ask(token)
		}
	}
	if err != nil {
		var failed *url.Error // its text has the whole address
		if errors.As(err, &failed) {
			if failed.Timeout() {
				return "", fmt.Errorf("%s did not answer in time", m[1])
			}
			err = failed.Err
		}
		return "", fmt.Errorf("%s: %w", m[1], err)
	}
	resp.Body.Close()
	digest := resp.Header.Get("Docker-Content-Digest")
	if !IsDigest(digest) {
		return "", fmt.Errorf("%s: the registry does not say which build it has", m[1])
	}
	return digest, nil
}

// registryToken gets a token without a login, from the address that the
// registry names in its WWW-Authenticate header: `Bearer realm="https://
// auth.docker.io/token",service="registry.docker.io",scope="..."`.
func registryToken(ctx context.Context, client *http.Client, login string) (string, error) {
	params := map[string]string{}
	for _, m := range authParam.FindAllStringSubmatch(login, -1) {
		params[m[1]] = m[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" || !strings.HasPrefix(login, "Bearer ") {
		return "", fmt.Errorf("the registry wants a login that llama-toolchest does not know: %q", login)
	}
	q := realm.Query()
	for _, name := range []string{"service", "scope"} {
		if params[name] != "" {
			q.Set(name, params[name])
		}
	}
	realm.RawQuery = q.Encode()
	resp, err := registryAsk(ctx, client, http.MethodGet, realm.String(), "")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var auth struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&auth); err != nil {
		return "", fmt.Errorf("reading the registry's token: %w", err)
	}
	if auth.Token == "" {
		auth.Token = auth.AccessToken
	}
	return auth.Token, nil
}
