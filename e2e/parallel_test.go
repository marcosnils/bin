// Package e2e runs the bin binary against a fake GitHub Enterprise API.
package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

var binPath string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "bin-e2e")
	if err != nil {
		panic(err)
	}
	binPath = filepath.Join(dir, "bin")
	args := []string{"build", "-o", binPath}
	if os.Getenv("BIN_E2E_RACE") == "1" {
		args = append(args, "-race")
	}
	build := exec.Command("go", append(args, "..")...)
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		panic(err)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// gauge records the highest number of requests handled at the same time.
type gauge struct {
	mu            sync.Mutex
	inFlight, max int
}

func (g *gauge) enter() {
	g.mu.Lock()
	g.inFlight++
	g.max = max(g.max, g.inFlight)
	g.mu.Unlock()
	// long enough for parallel requests to overlap
	time.Sleep(150 * time.Millisecond)
}

func (g *gauge) leave() {
	g.mu.Lock()
	g.inFlight--
	g.mu.Unlock()
}

func (g *gauge) peak() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.max
}

type fakeGitHub struct {
	srv           *httptest.Server
	latest, asset gauge
	version       string // tag of every repo's latest release

	mu         sync.Mutex
	failLatest map[string]bool // repos whose latest release lookup fails
	failAsset  map[string]bool // repos whose asset download fails
}

func (f *fakeGitHub) setFailing(m map[string]bool, repos ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, r := range repos {
		m[r] = true
	}
}

func (f *fakeGitHub) failing(m map[string]bool, repo string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return m[repo]
}

func assetName(repo, tag string) string {
	return fmt.Sprintf("%s_%s_%s_%s", repo, strings.TrimPrefix(tag, "v"), runtime.GOOS, runtime.GOARCH)
}

func assetContent(repo, tag string) string {
	return fmt.Sprintf("#!/bin/sh\necho %s %s\n", repo, tag)
}

func newFakeGitHub(t *testing.T, version string) *fakeGitHub {
	f := &fakeGitHub{version: version, failLatest: map[string]bool{}, failAsset: map[string]bool{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeGitHub) serve(w http.ResponseWriter, r *http.Request) {
	// /api/v3/repos/{owner}/{repo}/releases/...
	p := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v3/repos/"), "/")
	if len(p) < 4 || p[2] != "releases" {
		http.NotFound(w, r)
		return
	}
	owner, repo := p[0], p[1]
	switch {
	case p[3] == "latest":
		f.latest.enter()
		defer f.latest.leave()
		if f.failing(f.failLatest, repo) {
			http.Error(w, `{"message":"boom"}`, http.StatusInternalServerError)
			return
		}
		f.writeRelease(w, owner, repo, f.version)
	case p[3] == "tags" && len(p) == 5:
		f.writeRelease(w, owner, repo, p[4])
	case p[3] == "assets" && len(p) == 5:
		f.asset.enter()
		defer f.asset.leave()
		if f.failing(f.failAsset, repo) {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, assetContent(repo, p[4]))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeGitHub) writeRelease(w http.ResponseWriter, owner, repo, tag string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"tag_name": tag,
		"html_url": fmt.Sprintf("https://github.com/%s/%s/releases/tag/%s", owner, repo, tag),
		"assets": []map[string]any{{
			"name": assetName(repo, tag),
			"url":  fmt.Sprintf("%s/api/v3/repos/%s/%s/releases/assets/%s", f.srv.URL, owner, repo, tag),
		}},
	})
}

type binEntry struct {
	Path          string `json:"path"`
	RemoteName    string `json:"remote_name"`
	Version       string `json:"version"`
	Hash          string `json:"hash"`
	URL           string `json:"url"`
	Provider      string `json:"provider"`
	SelectedAsset string `json:"selected_asset"`
}

type env struct {
	t      *testing.T
	gh     *fakeGitHub
	dir    string
	config string
	repos  []string
}

// newEnv creates a config with n binaries installed at v1.0.0.
func newEnv(t *testing.T, n int, latest string) *env {
	e := &env{t: t, gh: newFakeGitHub(t, latest), dir: t.TempDir()}
	e.config = filepath.Join(e.dir, "config.json")
	bins := map[string]binEntry{}
	for i := range n {
		repo := fmt.Sprintf("tool-%02d", i)
		e.repos = append(e.repos, repo)
		path := filepath.Join(e.dir, repo)
		content := assetContent(repo, "v1.0.0")
		if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
		bins[path] = binEntry{
			Path:          path,
			RemoteName:    repo,
			Version:       "v1.0.0",
			Hash:          fmt.Sprintf("%x", sha256.Sum256([]byte(content))),
			URL:           "github.com/acme/" + repo,
			Provider:      "github",
			SelectedAsset: assetName(repo, "v1.0.0"),
		}
	}
	b, _ := json.Marshal(map[string]any{"default_path": e.dir, "bins": bins})
	if err := os.WriteFile(e.config, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *env) path(repo string) string { return filepath.Join(e.dir, repo) }

// run executes bin and returns its output and exit code.
func (e *env) run(args ...string) (string, int) {
	e.t.Helper()
	cmd := exec.Command(binPath, args...)
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + e.dir,
		"BIN_CONFIG=" + e.config,
		"GHES_BASE_URL=" + e.gh.srv.URL + "/api/v3/",
		"GHES_UPLOAD_URL=" + e.gh.srv.URL + "/api/uploads/",
		"GHES_AUTH_TOKEN=test",
	}
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	} else if err != nil {
		e.t.Fatal(err)
	}
	return string(out), 0
}

func (e *env) bins() map[string]binEntry {
	e.t.Helper()
	b, err := os.ReadFile(e.config)
	if err != nil {
		e.t.Fatal(err)
	}
	var cfg struct {
		Bins map[string]binEntry `json:"bins"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		e.t.Fatalf("config is not valid JSON: %v\n%s", err, b)
	}
	return cfg.Bins
}

// assertInstalled checks that each repo's file and config entry are at tag.
func (e *env) assertInstalled(tag string, repos ...string) {
	e.t.Helper()
	bins := e.bins()
	for _, repo := range repos {
		content, err := os.ReadFile(e.path(repo))
		if err != nil {
			e.t.Errorf("%s: %v", repo, err)
			continue
		}
		if string(content) != assetContent(repo, tag) {
			e.t.Errorf("%s: file is %q, want %s", repo, content, tag)
		}
		b, ok := bins[e.path(repo)]
		if !ok {
			e.t.Errorf("%s: missing from config", repo)
			continue
		}
		if b.Version != tag {
			e.t.Errorf("%s: config version %s, want %s", repo, b.Version, tag)
		}
		if want := fmt.Sprintf("%x", sha256.Sum256(content)); b.Hash != want {
			e.t.Errorf("%s: config hash does not match the file", repo)
		}
	}
}

func TestUpdateChecksInParallel(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPeak int
	}{
		{"default jobs", nil, 5},
		{"-j 1 checks one at a time", []string{"-j", "1"}, 1},
		{"-j 8", []string{"-j", "8"}, 8},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, 12, "v2.0.0")
			out, code := e.run(append([]string{"update", "--dry-run"}, tc.args...)...)
			if code != 3 {
				t.Fatalf("exit code %d, want 3 (updates found)\n%s", code, out)
			}
			if got := e.gh.latest.peak(); got != tc.wantPeak {
				t.Errorf("max parallel checks %d, want %d", got, tc.wantPeak)
			}
			// every update is listed, in path order
			var listed []string
			for _, l := range strings.Split(out, "\n") {
				if strings.Contains(l, " -> ") {
					listed = append(listed, strings.Fields(l)[1])
				}
			}
			want := []string{}
			for _, r := range e.repos {
				want = append(want, e.path(r))
			}
			if !slices.Equal(listed, want) {
				t.Errorf("listed updates:\n%s\nwant:\n%s\noutput:\n%s", strings.Join(listed, "\n"), strings.Join(want, "\n"), out)
			}
			e.assertInstalled("v1.0.0", e.repos...)
		})
	}
}

func TestUpdateInstallsEveryUpdate(t *testing.T) {
	e := newEnv(t, 12, "v2.0.0")
	out, code := e.run("update", "-y", "-j", "6")
	if code != 0 {
		t.Fatalf("exit code %d\n%s", code, out)
	}
	if got := e.gh.latest.peak(); got != 6 {
		t.Errorf("max parallel checks %d, want 6", got)
	}
	e.assertInstalled("v2.0.0", e.repos...)
}

func TestUpdateCheckFailures(t *testing.T) {
	t.Run("--continue-on-error updates the rest and reports every failure", func(t *testing.T) {
		e := newEnv(t, 8, "v2.0.0")
		failing := []string{"tool-01", "tool-04", "tool-06"}
		e.gh.setFailing(e.gh.failLatest, failing...)
		out, code := e.run("update", "-y", "-c")
		if code != 0 {
			t.Fatalf("exit code %d\n%s", code, out)
		}
		for _, r := range failing {
			if !strings.Contains(out, "Error while getting latest version of "+e.path(r)) {
				t.Errorf("failure of %s not reported\n%s", r, out)
			}
		}
		e.assertInstalled("v1.0.0", failing...)
		e.assertInstalled("v2.0.0", "tool-00", "tool-02", "tool-03", "tool-05", "tool-07")
	})

	t.Run("without --continue-on-error fails and installs nothing", func(t *testing.T) {
		e := newEnv(t, 8, "v2.0.0")
		e.gh.setFailing(e.gh.failLatest, "tool-03")
		out, code := e.run("update", "-y")
		if code == 0 {
			t.Fatalf("exit code 0, want failure\n%s", out)
		}
		if !strings.Contains(out, e.path("tool-03")) {
			t.Errorf("error does not name the failing binary\n%s", out)
		}
		e.assertInstalled("v1.0.0", e.repos...)
	})
}

func TestEnsureInstallsInParallel(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantPeak int
	}{
		{"default jobs", nil, 5},
		{"-j 1 installs one at a time", []string{"-j", "1"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, 12, "v2.0.0")
			for _, r := range e.repos {
				os.Remove(e.path(r))
			}
			out, code := e.run(append([]string{"ensure"}, tc.args...)...)
			if code != 0 {
				t.Fatalf("exit code %d\n%s", code, out)
			}
			if got := e.gh.asset.peak(); got != tc.wantPeak {
				t.Errorf("max parallel downloads %d, want %d", got, tc.wantPeak)
			}
			e.assertInstalled("v1.0.0", e.repos...)
			if n := len(e.bins()); n != 12 {
				t.Errorf("config has %d binaries, want 12", n)
			}
			// without a terminal there are no bars, only plain lines
			if strings.ContainsRune(out, '\x1b') {
				t.Errorf("output contains escape codes\n%s", out)
			}
		})
	}
}

func TestEnsureSkipsIntactBinaries(t *testing.T) {
	e := newEnv(t, 6, "v2.0.0")
	os.Remove(e.path("tool-02"))
	out, code := e.run("ensure")
	if code != 0 {
		t.Fatalf("exit code %d\n%s", code, out)
	}
	if strings.Count(out, "Starting download") != 1 {
		t.Errorf("want exactly one download\n%s", out)
	}
	e.assertInstalled("v1.0.0", e.repos...)
}

func TestEnsureFailure(t *testing.T) {
	e := newEnv(t, 4, "v2.0.0")
	for _, r := range e.repos {
		os.Remove(e.path(r))
	}
	e.gh.setFailing(e.gh.failAsset, "tool-02")
	out, code := e.run("ensure")
	if code == 0 {
		t.Fatalf("exit code 0, want failure\n%s", out)
	}
	if !strings.Contains(out, "tool-02") {
		t.Errorf("error does not name the failing binary\n%s", out)
	}
	if n := len(e.bins()); n != 4 {
		t.Errorf("config has %d binaries, want 4", n)
	}
}

func TestJobsMustBePositive(t *testing.T) {
	e := newEnv(t, 1, "v2.0.0")
	for _, cmd := range []string{"update", "ensure"} {
		out, code := e.run(cmd, "-j", "0")
		if code == 0 || !strings.Contains(out, "--jobs must be at least 1") {
			t.Errorf("%s -j 0: exit %d\n%s", cmd, code, out)
		}
	}
}
