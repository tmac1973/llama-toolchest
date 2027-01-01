package containerapi

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

var testDigest = "sha256:" + strings.Repeat("ab", 32)

// fakeRegistry is a registry on a port of this machine, by its host name,
// which registryClient trusts. Its requests are in asked.
func fakeRegistry(t *testing.T, answer http.HandlerFunc) (host string, asked *[]string) {
	t.Helper()
	asked = &[]string{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.RequestURI())
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	old := registryClient
	t.Cleanup(func() { registryClient = old })
	registryClient = srv.Client()
	registryClient.CheckRedirect = registryRedirect
	return strings.TrimPrefix(srv.URL, "https://"), asked
}

func TestRemoteDigest(t *testing.T) {
	host, asked := fakeRegistry(t, func(w http.ResponseWriter, r *http.Request) {
		for _, want := range manifestTypes {
			if !strings.Contains(r.Header.Get("Accept"), want) {
				t.Errorf("Accept lacks %s", want)
			}
		}
		if strings.Contains(r.URL.Path, "/gone/") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", testDigest)
	})
	for ref, path := range map[string]string{
		"/lab/radiance:2.1":           "/v2/lab/radiance/manifests/2.1",
		"/lab/radiance":               "/v2/lab/radiance/manifests/latest",
		"/lab/radiance@" + testDigest: "/v2/lab/radiance/manifests/" + testDigest,
	} {
		*asked = nil
		digest, err := RemoteDigest(context.Background(), host+ref)
		if err != nil || digest != testDigest {
			t.Errorf("%s: %q, %v", ref, digest, err)
		}
		if got := strings.Join(*asked, ", "); got != "HEAD "+path {
			t.Errorf("%s: asked %s", ref, got)
		}
	}
	_, err := RemoteDigest(context.Background(), host+"/gone/radiance:1")
	var refused *RegistryError
	if !errors.As(err, &refused) || refused.Status != http.StatusNotFound || refused.NoAccess() || !strings.HasSuffix(err.Error(), ": HTTP 404") {
		t.Errorf("an image that is gone: %v", err)
	}
}

// TestRemoteDigestToken gets a token first, as GHCR, Quay and Docker Hub
// want it, and gives it to the registry alone.
func TestRemoteDigestToken(t *testing.T) {
	var host string
	login := func() string {
		return `Bearer realm="https://` + host + `/token?a=b",service="registry.test",scope="repository:lab/radiance:pull,push"`
	}
	tokenName := "token"
	answer := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			q := r.URL.Query()
			if q.Get("a") != "b" || q.Get("service") != "registry.test" || q.Get("scope") != "repository:lab/radiance:pull,push" || r.Header.Get("Authorization") != "" {
				t.Errorf("token request %s, %q", r.URL, r.Header.Get("Authorization"))
			}
			fmt.Fprintf(w, `{%q:"anonymous"}`, tokenName)
			return
		}
		if r.Header.Get("Authorization") != "Bearer anonymous" || strings.Contains(r.URL.Path, "private") {
			w.Header().Set("WWW-Authenticate", login())
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Docker-Content-Digest", testDigest)
	}
	host, asked := fakeRegistry(t, answer)
	for _, tokenName = range []string{"token", "access_token"} {
		if digest, err := RemoteDigest(context.Background(), host+"/lab/radiance:1"); err != nil || digest != testDigest {
			t.Errorf("%s: %q, %v", tokenName, digest, err)
		}
	}
	*asked = nil
	_, err := RemoteDigest(context.Background(), host+"/lab/private:1")
	var refused *RegistryError
	if !errors.As(err, &refused) || !refused.NoAccess() || len(*asked) != 3 {
		t.Errorf("a private image: %v after %v", err, *asked)
	}
}

// TestRemoteDigestOff names the registry that does not answer and the
// reason, without the address of the request.
func TestRemoteDigestOff(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	host := strings.TrimPrefix(srv.URL, "http://")
	srv.Close()
	_, err := RemoteDigest(context.Background(), host+"/lab/radiance:1")
	if err == nil || !strings.HasPrefix(err.Error(), host+": ") || strings.Contains(err.Error(), "/v2/") {
		t.Errorf("a registry that is off: %v", err)
	}
}

// TestRemoteDigestErrors are the answers that give no digest. Each comes
// with an error that is no RegistryError, unless the registry refused.
func TestRemoteDigestErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		answer http.HandlerFunc
		want   string
		asked  int
	}{
		"no digest": {func(http.ResponseWriter, *http.Request) {}, "does not say which build", 1},
		"a wrong digest": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Docker-Content-Digest", "sha256:12/../x")
		},
			"does not say which build", 1},
		"too many requests": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }, "HTTP 429", 1},
		"a login of another kind": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", `Basic realm="https://x.test/"`)
			w.WriteHeader(http.StatusUnauthorized)
		}, "wants a login", 1},
		"a token without encryption": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="http://x.test/token"`)
			w.WriteHeader(http.StatusUnauthorized)
		}, "wants a login", 1},
		"a redirect without encryption": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://x.test/")
			w.WriteHeader(http.StatusTemporaryRedirect)
		}, "not followed", 1},
		"redirects without an end": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
		}, "not followed", 5},
	} {
		host, asked := fakeRegistry(t, tc.answer)
		_, err := RemoteDigest(context.Background(), host+"/lab/radiance:1")
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(*asked) != tc.asked {
			t.Errorf("%s: %v after %v", name, err, *asked)
		}
	}
}

// TestRemoteDigestNames are names that send no request.
func TestRemoteDigestNames(t *testing.T) {
	host, asked := fakeRegistry(t, func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Docker-Content-Digest", testDigest) })
	for _, ref := range []string{"", "radiance:2.4.1", "localhost/radiance:1", "localhost:5000/radiance:1",
		host + "/lab/../radiance:1", host + "/lab//radiance:1", host + "/lab/radiance?x=1", host + "/lab/radiance:a/b", host + "/lab/radiance:a b",
		host + "/lab/radiance@sha256:12", host + "/Lab/radiance:1", "me@" + host + "/lab/radiance:1"} {
		if digest, err := RemoteDigest(context.Background(), ref); err == nil || len(*asked) > 0 {
			t.Errorf("%q: %q after %v", ref, digest, *asked)
		}
	}
}

// TestRegistryRedirect follows a registry to another host, which does not
// get the token.
func TestRegistryRedirect(t *testing.T) {
	for host, want := range map[string]string{"a.test": "Bearer x", "b.a.test": "", "b.test": ""} {
		first, _ := http.NewRequest("HEAD", "https://a.test/v2/", nil)
		next, _ := http.NewRequest("HEAD", "https://"+host+"/v2/", nil)
		next.Header.Set("Authorization", "Bearer x")
		if err := registryRedirect(next, []*http.Request{first}); err != nil || next.Header.Get("Authorization") != want {
			t.Errorf("%s: %q, %v", host, next.Header.Get("Authorization"), err)
		}
	}
}

func TestRemoteDigestHangs(t *testing.T) {
	stop := make(chan struct{})
	defer close(stop)
	host, _ := fakeRegistry(t, func(http.ResponseWriter, *http.Request) { <-stop })
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := RemoteDigest(ctx, host+"/lab/radiance:1"); err == nil || err.Error() != host+" did not answer in time" {
		t.Errorf("a registry that hangs: %v", err)
	}
}

// TestPublicDigest does not reach a registry of this machine, which
// RemoteDigest does.
func TestPublicDigest(t *testing.T) {
	host, asked := fakeRegistry(t, func(w http.ResponseWriter, _ *http.Request) { w.Header().Set("Docker-Content-Digest", testDigest) })
	tr := publicTransport()
	tr.TLSClientConfig = &tls.Config{RootCAs: x509.NewCertPool()}
	old := publicClient
	defer func() { publicClient = old }()
	publicClient = &http.Client{CheckRedirect: registryRedirect, Transport: tr}
	if _, err := PublicDigest(context.Background(), host+"/lab/radiance:1"); err == nil || !strings.Contains(err.Error(), "is not a public address") || len(*asked) > 0 {
		t.Errorf("asked %v: %v", *asked, err)
	}
	for ip, want := range map[string]bool{"140.82.112.33": true, "2606:50c0::1": true, "127.0.0.1": false, "::1": false, "10.1.2.3": false,
		"192.168.1.2": false, "169.254.169.254": false, "100.100.1.1": false, "fd00::1": false, "::ffff:192.168.1.2": false, "0.0.0.0": false} {
		if got := isPublic(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: public %v", ip, got)
		}
	}
}

func TestIsLocalRef(t *testing.T) {
	for ref, want := range map[string]bool{"radiance": true, "radiance:2.4.1": true, "localhost/radiance:1": true, "localhost:5000/radiance:1": true,
		"stilldeadcode/radiance:2.4.1": false, "ghcr.io/x/radiance:1": false, "localhost.example.com/radiance:1": false} {
		if got := IsLocalRef(ref); got != want {
			t.Errorf("%s: %v", ref, got)
		}
	}
}
