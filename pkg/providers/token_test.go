package providers

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/marcosnils/bin/pkg/httpclient"
	gitlab "gitlab.com/gitlab-org/api/client-go"
)

// TestTokensStayOnTheirHost installs a release asset hosted on the instance
// itself or elsewhere, and checks which hosts receive the instance's token.
func TestTokensStayOnTheirHost(t *testing.T) {
	const token = "instance-token"

	providers := []struct {
		name string
		host string
		// api answers the instance's API requests with a release linking to asset
		api func(path, asset string) string
		new func(t *testing.T) (Provider, error)
	}{
		{
			name: "gitlab",
			host: "gitlab.test",
			api: func(path, asset string) string {
				switch {
				case strings.HasSuffix(path, "/packages"):
					return `[]`
				case strings.Contains(path, "/releases/"):
					return fmt.Sprintf(`{"tag_name": "v1.0.0", "assets": {"links": [{"name": "tool", "url": %q}]}}`, asset)
				default:
					return `{"visibility": "public", "web_url": "https://gitlab.test/owner/tool"}`
				}
			},
			new: func(t *testing.T) (Provider, error) {
				client, err := gitlab.NewClient(token, gitlab.WithBaseURL("https://gitlab.test/api/v4"), gitlab.WithHTTPClient(httpclient.Client))
				return &gitLab{client: client, token: token, owner: "owner", repo: "tool"}, err
			},
		},
		{
			name: "forgejo",
			host: "forge.test",
			api: func(path, asset string) string {
				if strings.HasSuffix(path, "/version") {
					return `{"version": "11.0.0+gitea-1.22.0"}`
				}
				return fmt.Sprintf(`{"tag_name": "v1.0.0", "assets": [{"name": "tool", "browser_download_url": %q}]}`, asset)
			},
			new: func(t *testing.T) (Provider, error) {
				t.Setenv("FORGEJO_TOKEN_forge_test", token)
				return New("forge.test/owner/tool", "forgejo")
			},
		},
		{
			name: "github enterprise",
			host: "ghes.test",
			api: func(path, asset string) string {
				return fmt.Sprintf(`{"tag_name": "v1.0.0", "assets": [{"name": "tool", "url": %q}]}`, asset)
			},
			new: func(t *testing.T) (Provider, error) {
				t.Setenv("GHES_BASE_URL", "https://ghes.test/api/v3/")
				t.Setenv("GHES_UPLOAD_URL", "https://ghes.test/api/uploads/")
				t.Setenv("GHES_AUTH_TOKEN", token)
				t.Setenv("GITHUB_AUTH_TOKEN", "github.com-token")
				return New("github.com/owner/tool", "")
			},
		},
	}

	assets := []struct {
		name  string
		asset func(host string) string
		want  bool // the asset's first host receives the token
	}{
		{"on the instance", func(h string) string { return "https://" + h + "/asset" }, true},
		{"on the instance, explicit port and upper case", func(h string) string { return "https://" + strings.ToUpper(h) + ":443/asset" }, true},
		{"on the instance, redirecting elsewhere", func(h string) string { return "https://" + h + "/redirect" }, true},
		{"on another host", func(string) string { return "https://other.test/asset" }, false},
		{"on a host ending like the instance", func(h string) string { return "https://evil" + h + "/asset" }, false},
		{"on another port of the instance", func(h string) string { return "https://" + h + ":8443/asset" }, false},
		{"on the instance without TLS", func(h string) string { return "http://" + h + "/asset" }, false},
	}

	for _, p := range providers {
		for _, a := range assets {
			t.Run(p.name+"/"+a.name, func(t *testing.T) {
				var mu sync.Mutex
				downloads := map[string]string{} // origin and path to the credentials received
				handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					scheme := "http"
					if r.TLS != nil {
						scheme = "https"
					}
					switch r.URL.Path {
					case "/asset", "/redirect":
						mu.Lock()
						downloads[scheme+"://"+strings.ToLower(r.Host)+r.URL.Path] = r.Header.Get("Authorization") + r.Header.Get("PRIVATE-TOKEN")
						mu.Unlock()
						if r.URL.Path == "/redirect" {
							http.Redirect(w, r, "https://other.test/asset", http.StatusFound)
							return
						}
						fmt.Fprint(w, "tool binary")
					default:
						w.Header().Set("Content-Type", "application/json")
						fmt.Fprint(w, p.api(r.URL.Path, a.asset(p.host)))
					}
				})
				plain, secure := httptest.NewServer(handler), httptest.NewTLSServer(handler)
				defer plain.Close()
				defer secure.Close()

				// every host name resolves to the test servers
				orig := httpclient.Client.Transport
				httpclient.Client.Transport = &http.Transport{
					TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
					DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
						srv := secure
						if strings.HasSuffix(addr, ":80") {
							srv = plain
						}
						return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
					},
				}
				t.Cleanup(func() { httpclient.Client.Transport = orig })

				provider, err := p.new(t)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := provider.Fetch(&FetchOpts{Version: "v1.0.0"}); err != nil {
					t.Fatal(err)
				}

				first := strings.ToLower(a.asset(p.host))
				for u, got := range downloads {
					if u == first && a.want {
						if !strings.HasSuffix(got, token) || strings.Contains(got, "github.com") {
							t.Errorf("%s received %q, want the instance's token", u, got)
						}
					} else if got != "" {
						t.Errorf("%s received %q, want no credentials", u, got)
					}
				}
				if _, ok := downloads[first]; !ok {
					t.Errorf("%s was not requested, got %v", first, downloads)
				}
			})
		}
	}
}

func TestForgejoTokenHosts(t *testing.T) {
	t.Setenv("CODEBERG_TOKEN", "codeberg")
	t.Setenv("FORGEJO_TOKEN_git_example_com", "example")
	for host, want := range map[string]string{
		"codeberg.org":             "codeberg",
		"CODEBERG.org":             "codeberg",
		"git.example.com":          "example",
		"git.example.com:3000":     "example",
		"codeberg.org.example.com": "",
		"codeberg.example.com":     "",
		"notcodeberg.org":          "",
		"code.forgejo.org":         "",
	} {
		if got := forgejoToken(&url.URL{Scheme: "https", Host: host}); got != want {
			t.Errorf("%s: got token %q, want %q", host, got, want)
		}
	}
}
