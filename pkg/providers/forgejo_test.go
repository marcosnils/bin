package providers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/marcosnils/bin/pkg/httpclient"
)

func TestNewCodeberg(t *testing.T) {
	cases := []struct {
		name          string
		rawURL        string
		expectedOwner string
		expectedRepo  string
		expectedTag   string
		wantErr       bool
	}{
		{name: "owner/repo", rawURL: "https://codeberg.org/owner/repo", expectedOwner: "owner", expectedRepo: "repo"},
		{name: "releases tag", rawURL: "https://codeberg.org/owner/repo/releases/tag/v1.0", expectedOwner: "owner", expectedRepo: "repo", expectedTag: "v1.0"},
		{name: "too few segments", rawURL: "https://codeberg.org/owner", wantErr: true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			u, err := url.Parse(test.rawURL)
			if err != nil {
				t.Fatalf("url.Parse failed: %v", err)
			}
			p, err := newForgejo(u, "codeberg")
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Skipf("codeberg client requires network: %v", err)
			}
			cb, ok := p.(*forgejo)
			if !ok {
				t.Fatalf("expected *forgejo, got %T", p)
			}
			if cb.owner != test.expectedOwner {
				t.Errorf("expected owner %q, got %q", test.expectedOwner, cb.owner)
			}
			if cb.repo != test.expectedRepo {
				t.Errorf("expected repo %q, got %q", test.expectedRepo, cb.repo)
			}
			if cb.tag != test.expectedTag {
				t.Errorf("expected tag %q, got %q", test.expectedTag, cb.tag)
			}
			if cb.GetID() != "codeberg" {
				t.Errorf("expected id codeberg, got %s", cb.GetID())
			}
		})
	}
}

func TestNewDetectsForgejo(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		wantID  string // "" means no provider is found
	}{
		{
			name: "forgejo instance",
			handler: func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/forgejo/v1/version", "/api/v1/version":
					fmt.Fprint(w, `{"version":"11.0.16+gitea-1.22.0"}`)
				default:
					http.NotFound(w, r)
				}
			},
			wantID: "forgejo",
		},
		{
			name: "gitea instance without the forgejo API",
			handler: func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/version" {
					fmt.Fprint(w, `{"version":"1.22.0"}`)
					return
				}
				http.NotFound(w, r)
			},
		},
		{
			name: "site answering every path with HTML",
			handler: func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, "<html>hello</html>")
			},
		},
		{
			name: "site answering every path with unrelated JSON",
			handler: func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, `{"status":"ok"}`)
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(tc.handler)
			defer srv.Close()
			orig := httpclient.Client.Transport
			httpclient.Client.Transport = srv.Client().Transport
			t.Cleanup(func() { httpclient.Client.Transport = orig })

			host := strings.TrimPrefix(srv.URL, "https://")
			p, err := New(host+"/owner/repo", "")
			if tc.wantID == "" {
				if err == nil {
					t.Fatalf("expected no provider, got %s", p.GetID())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.GetID() != tc.wantID {
				t.Errorf("provider: want %s, got %s", tc.wantID, p.GetID())
			}
		})
	}
}
