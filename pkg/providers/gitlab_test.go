package providers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	gitlab "gitlab.com/gitlab-org/api/client-go"
)

func TestNewGitLab(t *testing.T) {
	cases := []struct {
		name          string
		rawURL        string
		expectedOwner string
		expectedRepo  string
		expectedTag   string
		wantErr       bool
	}{
		{name: "owner/repo", rawURL: "https://gitlab.com/owner/repo", expectedOwner: "owner", expectedRepo: "repo"},
		{name: "releases tag", rawURL: "https://gitlab.com/owner/repo/releases/v1.0", expectedOwner: "owner", expectedRepo: "repo", expectedTag: "v1.0"},
		{name: "too few segments", rawURL: "https://gitlab.com/owner", wantErr: true},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			u, err := url.Parse(test.rawURL)
			if err != nil {
				t.Fatalf("url.Parse failed: %v", err)
			}
			p, err := newGitLab(u)
			if test.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			gl, ok := p.(*gitLab)
			if !ok {
				t.Fatalf("expected *gitLab, got %T", p)
			}
			if gl.owner != test.expectedOwner {
				t.Errorf("expected owner %q, got %q", test.expectedOwner, gl.owner)
			}
			if gl.repo != test.expectedRepo {
				t.Errorf("expected repo %q, got %q", test.expectedRepo, gl.repo)
			}
			if gl.tag != test.expectedTag {
				t.Errorf("expected tag %q, got %q", test.expectedTag, gl.tag)
			}
			if gl.GetID() != "gitlab" {
				t.Errorf("expected id gitlab, got %s", gl.GetID())
			}
		})
	}
}

func TestGitLabGetLatestVersion(t *testing.T) {
	cases := []struct {
		name            string
		releases        string
		expectedVersion string
		expectedURL     string
	}{
		{
			name: "highest version",
			releases: `[
				{"tag_name": "nightly", "commit": {"web_url": "https://gitlab.com/owner/repo/-/commit/3"}},
				{"tag_name": "v1.2.0", "commit": {"web_url": "https://gitlab.com/owner/repo/-/commit/2"}},
				{"tag_name": "v1.10.0", "commit": {"web_url": "https://gitlab.com/owner/repo/-/commit/1"}}
			]`,
			expectedVersion: "v1.10.0",
			expectedURL:     "https://gitlab.com/owner/repo/-/commit/1",
		},
		{
			name: "newest release when no tag is a semantic version",
			releases: `[
				{"tag_name": "v1.5", "commit": {"web_url": "https://gitlab.com/owner/repo/-/commit/2"}},
				{"tag_name": "v1.4", "commit": {"web_url": "https://gitlab.com/owner/repo/-/commit/1"}}
			]`,
			expectedVersion: "v1.5",
			expectedURL:     "https://gitlab.com/owner/repo/-/commit/2",
		},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/v4/projects/owner/repo/releases" {
					http.NotFound(w, r)
					return
				}
				fmt.Fprint(w, test.releases)
			}))
			defer srv.Close()

			client, err := gitlab.NewClient("", gitlab.WithBaseURL(srv.URL))
			if err != nil {
				t.Fatal(err)
			}
			g := &gitLab{client: client, owner: "owner", repo: "repo"}
			version, u, err := g.GetLatestVersion()
			if err != nil {
				t.Fatal(err)
			}
			if version != test.expectedVersion {
				t.Errorf("expected version %q, got %q", test.expectedVersion, version)
			}
			if u != test.expectedURL {
				t.Errorf("expected URL %q, got %q", test.expectedURL, u)
			}
		})
	}
}
