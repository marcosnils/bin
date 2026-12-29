package cmd

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marcosnils/bin/pkg/config"
)

func makeArchive(t *testing.T, kind string, files []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if kind == "zip" {
		zw := zip.NewWriter(&buf)
		for _, n := range files {
			h := &zip.FileHeader{Name: n}
			h.SetMode(0o755)
			w, err := zw.CreateHeader(h)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.Write([]byte("new " + n)); err != nil {
				t.Fatal(err)
			}
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	tw := tar.NewWriter(&buf)
	for _, n := range files {
		data := []byte("new " + n)
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestUpdateArchivePath updates a binary installed from archivePath "beta" of
// the repo acme/alpha to a release whose archive has other contents.
func TestUpdateArchivePath(t *testing.T) {
	cases := []struct {
		name    string
		files   []string
		stdin   string
		want    string // archive file installed and saved, "" when update fails
		wantErr string
	}{
		{name: "path still there", files: []string{"alpha", "beta"}, want: "beta"},
		{name: "only one file left", files: []string{"bin/renamed"}, want: "bin/renamed"},
		{name: "prompts for the file", files: []string{"bin/alpha", "bin/other"}, stdin: "2\n", want: "bin/other"},
		{name: "offers the file with the same name by default", files: []string{"bin/alpha", "bin/beta"}, want: "bin/beta"},
		{name: "another file than the default can be picked", files: []string{"bin/alpha", "bin/beta"}, stdin: "1\n", want: "bin/alpha"},
		// bin/alpha matches the repo name, but it isn't the installed program
		{name: "never picks another program by itself", files: []string{"bin/alpha", "bin/other"}, wantErr: "[bin/alpha, bin/other]"},
		{name: "no default when the same name is ambiguous", files: []string{"a/beta", "b/beta"}, wantErr: "[a/beta, b/beta]"},
	}
	for _, kind := range []string{"tar", "zip"} {
		for _, tc := range cases {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				archive := makeArchive(t, kind, tc.files)
				var srv *httptest.Server
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if strings.HasSuffix(r.URL.Path, "/asset") {
						_, _ = w.Write(archive)
						return
					}
					fmt.Fprintf(w, `{"tag_name": "v2.0.0", "html_url": "https://github.com/acme/alpha/releases/tag/v2.0.0",
						"assets": [{"name": "alpha.%s", "url": "%s/asset"}]}`, kind, srv.URL)
				}))
				defer srv.Close()
				t.Setenv("GHES_BASE_URL", srv.URL+"/")
				t.Setenv("GHES_UPLOAD_URL", srv.URL+"/")
				t.Setenv("GHES_AUTH_TOKEN", "test")

				dir := t.TempDir()
				path := filepath.Join(dir, "mytool")
				if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
					t.Fatal(err)
				}
				cfg, err := json.Marshal(map[string]any{
					"default_path": dir,
					"bins": map[string]*config.Binary{path: {
						Path: path, RemoteName: "beta", Version: "v1.0.0", URL: "github.com/acme/alpha",
						Provider: "github", PackagePath: "beta",
					}},
				})
				if err != nil {
					t.Fatal(err)
				}
				cfgFile := filepath.Join(dir, "config.json")
				if err := os.WriteFile(cfgFile, cfg, 0o644); err != nil {
					t.Fatal(err)
				}
				t.Setenv("BIN_CONFIG", cfgFile)
				config.Get().Bins = nil // loading merges into the previous config
				if err := config.CheckAndLoad(); err != nil {
					t.Fatal(err)
				}

				stdinFile := filepath.Join(dir, "stdin")
				if err := os.WriteFile(stdinFile, []byte(tc.stdin), 0o644); err != nil {
					t.Fatal(err)
				}
				stdin, err := os.Open(stdinFile)
				if err != nil {
					t.Fatal(err)
				}
				origStdin := os.Stdin
				os.Stdin = stdin
				t.Cleanup(func() {
					os.Stdin = origStdin
					stdin.Close()
				})

				cmd := newUpdateCmd().cmd
				cmd.SetArgs([]string{"-y"})
				err = cmd.Execute()

				wantContent, wantPath, wantVersion := "new "+tc.want, tc.want, "v2.0.0"
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
						t.Errorf("got error %v, want one containing %q", err, tc.wantErr)
					}
					wantContent, wantPath, wantVersion = "old", "beta", "v1.0.0"
				} else if err != nil {
					t.Fatal(err)
				}

				content, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(content) != wantContent {
					t.Errorf("installed %q, want %q", content, wantContent)
				}
				b := config.Get().Bins[path]
				if b.PackagePath != wantPath || b.Version != wantVersion {
					t.Errorf("saved %s at %s, want %s at %s", b.PackagePath, b.Version, wantPath, wantVersion)
				}
			})
		}
	}
}
