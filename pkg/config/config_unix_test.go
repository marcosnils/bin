//go:build !windows

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGetDefaultPathCreatesMissingLocalBin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	localBin := filepath.Join(home, ".local", "bin")
	t.Setenv("PATH", localBin)

	got, err := getDefaultPath()
	if err != nil {
		t.Fatalf("getDefaultPath() error = %v", err)
	}
	if got != localBin {
		t.Fatalf("getDefaultPath() = %q, want %q", got, localBin)
	}
	if fi, err := os.Stat(localBin); err != nil || !fi.IsDir() {
		t.Fatalf("expected %s to be created, stat err = %v", localBin, err)
	}
}

func TestGetDefaultPathDoesNotCreateOtherDirs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	other := filepath.Join(home, "somewhere", "bin")
	t.Setenv("PATH", other)

	if _, err := getDefaultPath(); err == nil {
		t.Fatal("expected an error for a missing non-.local/bin dir")
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("%s should not have been created", other)
	}
}

func TestGetDefaultPathPrefersExistingWritableDirOverCreatingLocalBin(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	localBin := filepath.Join(home, ".local", "bin")
	other := filepath.Join(home, "go", "bin")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", localBin+":"+other)

	got, err := getDefaultPath()
	if err != nil {
		t.Fatalf("getDefaultPath() error = %v", err)
	}
	if got != other {
		t.Fatalf("getDefaultPath() = %q, want %q", got, other)
	}
	if _, err := os.Stat(localBin); !os.IsNotExist(err) {
		t.Fatalf("%s should not have been created, stat err = %v", localBin, err)
	}
}
