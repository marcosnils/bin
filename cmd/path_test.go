package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/marcosnils/bin/pkg/config"
)

func TestConfigPath(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	binDir := t.TempDir()
	t.Setenv("BIN_TEST_DIR", binDir)
	t.Setenv("BIN_TEST_DIR_SLASH", binDir+string(filepath.Separator))
	t.Setenv("BIN_TEST_REL", "sub")

	cases := []struct {
		name, in, want string
	}{
		{"variable is kept", filepath.Join("$BIN_TEST_DIR", "mybin"), filepath.Join("$BIN_TEST_DIR", "mybin")},
		{"braced variable is kept", filepath.Join("${BIN_TEST_DIR}", "mybin"), filepath.Join("${BIN_TEST_DIR}", "mybin")},
		{"variable expanding to an unclean path", filepath.Join("$BIN_TEST_DIR_SLASH", "mybin"), filepath.Join(binDir, "mybin")},
		{"variable expanding to a relative path", filepath.Join("$BIN_TEST_REL", "mybin"), filepath.Join(cwd, "sub", "mybin")},
		{"relative path", "./mybin", filepath.Join(cwd, "mybin")},
		{"absolute path", filepath.Join(binDir, "mybin"), filepath.Join(binDir, "mybin")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := configPath(c.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Fatalf("configPath(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestRemoveBinaryWithEnvVarPath(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("BIN_TEST_DIR", binDir)
	t.Setenv("PATH", binDir)

	// The .exe suffix lets exec.LookPath find the file on Windows too.
	file := filepath.Join(binDir, "mybin.exe")
	if err := os.WriteFile(file, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	key := filepath.Join("$BIN_TEST_DIR", "mybin.exe")
	cfg, err := json.Marshal(map[string]any{
		"default_path": "$BIN_TEST_DIR",
		"bins":         map[string]*config.Binary{key: {Path: key}},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgFile := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(cfgFile, cfg, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BIN_CONFIG", cfgFile)
	if err := config.CheckAndLoad(); err != nil {
		t.Fatal(err)
	}

	cmd := newRemoveCmd().cmd
	cmd.SetArgs([]string{"mybin.exe"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("%s was not removed", file)
	}
	if _, ok := config.Get().Bins[key]; ok {
		t.Errorf("%s is still in the config", key)
	}
}
