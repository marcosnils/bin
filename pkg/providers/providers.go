package providers

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"

	"github.com/caarlos0/log"
	"github.com/marcosnils/bin/pkg/assets"
	"github.com/marcosnils/bin/pkg/httpclient"
)

var ErrInvalidProvider = errors.New("invalid provider")

type File struct {
	Data        io.Reader
	Name        string
	Version     string
	Length      int64
	PackagePath string
	// SelectedAsset is the top-level release asset name that was chosen,
	// stored so the same artefact can be defaulted on the next upgrade
	SelectedAsset string
}

func (f *File) Hash() ([]byte, error) {
	h := sha256.New()
	if _, err := io.Copy(h, f.Data); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

type FetchOpts struct {
	All            bool
	PackageName    string
	PackagePath    string
	SkipPatchCheck bool
	Version        string
	NamePattern    string
	// PreviousAsset is the top-level asset name selected on the previous
	// install/upgrade, and PreviousVersion is the version it was selected at.
	// On upgrades these let bin re-select the same artefact across versions.
	PreviousAsset   string
	PreviousVersion string
	// AutoSelectPrevious selects the asset matching PreviousAsset without
	// prompting when exactly one candidate matches. Used by `ensure`, which
	// re-installs an already-chosen artefact at a known version.
	AutoSelectPrevious bool
}

type Provider interface {
	// Fetch returns the file metadata to retrieve a specific binary given
	// for a provider
	Fetch(*FetchOpts) (*File, error)
	// GetLatestVersion returns the version and the URL of the
	// latest version for this binary
	GetLatestVersion() (string, string, error)

	// GetID returns the unique identiifer of this provider
	GetID() string
}

var (
	httpUrlPrefix         = regexp.MustCompile("^https?://")
	dockerUrlPrefix       = regexp.MustCompile("^docker://")
	goinstallUrlPrefix    = regexp.MustCompile("^goinstall://")
	cargoinstallUrlPrefix = regexp.MustCompile("^cargoinstall://")
)

func New(u, provider string) (Provider, error) {
	if dockerUrlPrefix.MatchString(u) {
		return newDocker(u)
	}
	if goinstallUrlPrefix.MatchString(u) || provider == "goinstall" {
		return newGoInstall(u)
	}
	if cargoinstallUrlPrefix.MatchString(u) || provider == "cargoinstall" {
		return newCargoInstall(u)
	}
	if !httpUrlPrefix.MatchString(u) {
		u = fmt.Sprintf("https://%s", u)
	}

	purl, err := url.Parse(u)
	if err != nil {
		return nil, err
	}

	if strings.Contains(purl.Host, "github") || provider == "github" {
		return newGitHub(purl)
	}

	if strings.Contains(purl.Host, "gitlab") || provider == "gitlab" {
		return newGitLab(purl)
	}

	if isCodebergHost(purl) || provider == "codeberg" {
		return newForgejo(purl, "codeberg")
	}

	if provider == "forgejo" {
		return newForgejo(purl, "forgejo")
	}

	if strings.Contains(purl.Host, "get.helm.sh") || provider == "helm" {
		return newHelm(purl)
	}

	if strings.Contains(purl.Host, "releases.hashicorp.com") || provider == "hashicorp" {
		return newHashiCorp(purl)
	}

	if provider == "" && isForgejo(purl) {
		return newForgejo(purl, "forgejo")
	}

	return nil, fmt.Errorf("Can't find provider for url %s", u)
}

// setCredentials adds an instance's credentials to the download of an asset
// hosted on that instance. Releases can link to assets on any host, which must
// not receive them.
func setCredentials(gf *assets.FilteredAsset, instance *url.URL, header, value string) {
	u, err := url.Parse(gf.URL)
	if err != nil || !httpclient.SameOrigin(u, instance) {
		log.Debugf("%s is not hosted on %s, downloading it without credentials", gf.Name, instance.Host)
		return
	}
	if gf.ExtraHeaders == nil {
		gf.ExtraHeaders = map[string]string{}
	}
	gf.ExtraHeaders[header] = value
}

// BinaryPathSetter is implemented by providers that need the path of the
// binary already installed on disk, e.g. to read metadata from it before
// checking for updates.
type BinaryPathSetter interface {
	SetBinaryPath(path string)
}
