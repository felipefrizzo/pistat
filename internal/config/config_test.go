package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/felipefrizzo/pistat/internal/config"
)

func TestResolvePathHonoursAnExplicitFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "custom.toml")

	if got := config.ResolvePath(path, true); got != path {
		t.Errorf("ResolvePath = %q, want the explicit path %q", got, path)
	}
}

func TestResolvePathFallsBackWhenSystemPathIsUnwritable(t *testing.T) {
	// This test only proves anything useful when /etc/pistat does not already
	// exist and is not writable — which is the unprivileged case the Pi hit.
	if config.ResolvePath(config.DefaultPath, false) == config.DefaultPath {
		if _, err := os.Stat(config.DefaultPath); err == nil {
			t.Skip("system config already present")
		}
		if canWriteEtcPistat() {
			t.Skip("running with permission to create /etc/pistat")
		}
		t.Fatalf("ResolvePath returned %s despite it being unwritable", config.DefaultPath)
	}

	got := config.ResolvePath(config.DefaultPath, false)
	if got == config.DefaultPath {
		t.Fatal("expected a fallback away from the system path")
	}

	// Prefer the XDG location when the home directory is usable.
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("home: %v", err)
	}
	want := filepath.Join(home, ".config", "pistat", "config.toml")
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		want = filepath.Join(xdg, "pistat", "config.toml")
	}

	if got != want && got != config.LocalPath {
		t.Errorf("ResolvePath = %q, want %q or %q", got, want, config.LocalPath)
	}
}

func TestResolvePathPrefersAnExistingUserConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)

	path := filepath.Join(root, "pistat", "config.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("listen = \":1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Only assert the XDG preference when the system path is not already
	// claiming priority.
	if _, err := os.Stat(config.DefaultPath); err == nil {
		t.Skip("system config already present")
	}
	if canWriteEtcPistat() {
		t.Skip("running with permission to create /etc/pistat")
	}

	if got := config.ResolvePath(config.DefaultPath, false); got != path {
		t.Errorf("ResolvePath = %q, want existing user config %q", got, path)
	}
}

func canWriteEtcPistat() bool {
	probe, err := os.CreateTemp("/etc", ".pistat-write-probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return true
}
