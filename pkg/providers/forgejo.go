package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"code.gitea.io/sdk/gitea"
	"github.com/caarlos0/log"
	"github.com/marcosnils/bin/pkg/assets"
	"github.com/marcosnils/bin/pkg/httpclient"
)

type forgejo struct {
	id     string
	url    *url.URL
	client *gitea.Client
	owner  string
	repo   string
	tag    string
	token  string
}

func (c *forgejo) Fetch(opts *FetchOpts) (*File, error) {
	var release *gitea.Release

	// If we have a tag, let's fetch from there
	var err error
	var resp *gitea.Response
	if len(c.tag) > 0 || len(opts.Version) > 0 {
		if len(opts.Version) > 0 {
			// this is used by for the `ensure` command
			c.tag = opts.Version
		}
		log.Infof("Getting %s release for %s/%s", c.tag, c.owner, c.repo)
		release, _, err = c.client.GetReleaseByTag(c.owner, c.repo, c.tag)
	} else {
		log.Infof("Getting latest release for %s/%s", c.owner, c.repo)
		release, resp, err = c.client.GetLatestRelease(c.owner, c.repo)
		if resp != nil && resp.StatusCode == http.StatusNotFound {
			err = fmt.Errorf("repository %s/%s does not have releases", c.owner, c.repo)
		}
	}

	if err != nil {
		return nil, err
	}

	version := release.TagName

	candidates := []*assets.Asset{}
	for _, a := range release.Attachments {
		candidates = append(candidates, &assets.Asset{Name: a.Name, URL: a.DownloadURL})
	}
	f := assets.NewFilter(&assets.FilterOpts{SkipScoring: opts.All, PackagePath: opts.PackagePath, SkipPathCheck: opts.SkipPatchCheck, PackageName: opts.PackageName, NamePattern: opts.NamePattern, PreferredAsset: opts.PreviousAsset, PreferredVersion: opts.PreviousVersion, CurrentVersion: version, AutoSelectPreferred: opts.AutoSelectPrevious})

	gf, err := f.FilterAssets(c.repo, candidates)
	if err != nil {
		return nil, err
	}

	gf.ExtraHeaders = map[string]string{"Accept": "application/octet-stream"}
	if c.token != "" {
		instance := &url.URL{Scheme: "https", Host: c.url.Host}
		setCredentials(gf, instance, "Authorization", fmt.Sprintf("token %s", c.token))
	}

	outFile, err := f.ProcessURL(gf)
	if err != nil {
		return nil, err
	}

	// TODO calculate file hash. Not sure if we can / should do it here
	// since we don't want to read the file unnecesarily. Additionally, sometimes
	// releases have .sha256 files, so it'd be nice to check for those also
	file := &File{Data: outFile.Source, Name: outFile.Name, Version: version, PackagePath: outFile.PackagePath, SelectedAsset: gf.Name}

	return file, nil
}

// GetLatestVersion checks the latest repo release and
// returns the corresponding name and url to fetch the version
func (c *forgejo) GetLatestVersion() (string, string, error) {
	log.Debugf("Getting latest release for %s/%s", c.owner, c.repo)
	release, _, err := c.client.GetLatestRelease(c.owner, c.repo)
	if err != nil {
		return "", "", err
	}

	return release.TagName, release.HTMLURL, nil
}

func (c *forgejo) GetID() string {
	return c.id
}

// newForgejo returns a provider for a Forgejo (or Gitea) instance. id is the
// provider ID saved in the config: "codeberg" for codeberg.org, "forgejo" for
// any other instance.
func newForgejo(u *url.URL, id string) (Provider, error) {
	s := strings.Split(u.Path, "/")
	if len(s) < 3 {
		return nil, fmt.Errorf("error parsing Forgejo URL %s, can't find owner and repo", u.String())
	}

	// it's a specific releases URL
	var tag string
	if strings.Contains(u.Path, "/releases/") {
		// For release and download URL's, the
		// path is usually /releases/tag/v0.1
		// or /releases/download/v0.1.
		ps := strings.Split(u.Path, "/")
		for i, p := range ps {
			if p == "releases" {
				tag = strings.Join(ps[i+2:], "/")
			}
		}

	}

	token := forgejoToken(u)
	opts := []gitea.ClientOption{gitea.SetHTTPClient(httpclient.Client)}
	if token != "" {
		opts = append(opts, gitea.SetToken(token))
	}
	client, err := gitea.NewClient(fmt.Sprintf("https://%s/", u.Host), opts...)
	if err != nil {
		return nil, fmt.Errorf("error initializing Forgejo client %v", err)
	}

	return &forgejo{id: id, url: u, client: client, owner: s[1], repo: s[2], tag: tag, token: token}, nil
}

// forgejoToken returns FORGEJO_TOKEN_<hostname>, e.g. FORGEJO_TOKEN_git_example_com,
// falling back to CODEBERG_TOKEN on codeberg.org.
func forgejoToken(u *url.URL) string {
	if t := os.Getenv("FORGEJO_TOKEN_" + strings.NewReplacer(".", "_", "-", "_").Replace(u.Hostname())); t != "" {
		return t
	}
	if strings.EqualFold(u.Hostname(), "codeberg.org") {
		return os.Getenv("CODEBERG_TOKEN")
	}
	return ""
}

func isCodebergHost(u *url.URL) bool {
	return strings.Contains(u.Host, "codeberg")
}

// isForgejo reports whether u's host serves the Forgejo API.
func isForgejo(u *url.URL) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("https://%s/api/forgejo/v1/version", u.Host), nil)
	if err != nil {
		return false
	}
	resp, err := httpclient.Client.Do(req)
	if err != nil {
		log.Debugf("%s is not a Forgejo instance: %v", u.Host, err)
		return false
	}
	defer resp.Body.Close()
	var v struct {
		Version string `json:"version"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&v) != nil || v.Version == "" {
		log.Debugf("%s is not a Forgejo instance: HTTP %d", u.Host, resp.StatusCode)
		return false
	}
	log.Debugf("%s is a Forgejo %s instance", u.Host, v.Version)
	return true
}
