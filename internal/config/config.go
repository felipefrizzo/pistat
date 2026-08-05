// Package config loads pistat's settings from defaults, a file and the
// environment. Flags are applied by the command, which owns the final say.
package config

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// DefaultPath is where a packaged install keeps its configuration.
const DefaultPath = "/etc/pistat/config.toml"

// LocalPath is the last-resort config path for an unprivileged smoke run that
// cannot write to either /etc or the user's XDG config directory.
const LocalPath = "./pistat.toml"

// tokenBytes is the length of a generated access token before encoding. 256
// bits is far past brute force over a LAN and still fits on one line.
const tokenBytes = 32

// ResolvePath picks where to load and persist configuration.
//
// An explicit -config always wins. Otherwise prefer the system path when it
// already exists or can be created (systemd installs), then the XDG user
// config directory (ad-hoc unprivileged runs), then ./pistat.toml.
func ResolvePath(explicit string, explicitSet bool) string {
	if explicitSet {
		return explicit
	}

	if pathExists(DefaultPath) || canCreate(filepath.Dir(DefaultPath)) {
		return DefaultPath
	}

	if userPath, ok := userConfigPath(); ok {
		if pathExists(userPath) || canCreate(filepath.Dir(userPath)) {
			return userPath
		}
	}

	return LocalPath
}

func userConfigPath() (string, bool) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", false
		}
		base = filepath.Join(home, ".config")
	}

	return filepath.Join(base, "pistat", "config.toml"), true
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// canCreate reports whether path can eventually be created as a directory,
// without creating anything. Walks up to the nearest existing ancestor and
// probes whether that ancestor is writable.
func canCreate(path string) bool {
	current := path
	for {
		info, err := os.Stat(current)
		if err == nil {
			return info.IsDir() && dirWritable(current)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return false
		}

		parent := filepath.Dir(current)
		if parent == current {
			return false
		}
		current = parent
	}
}

func dirWritable(dir string) bool {
	probe, err := os.CreateTemp(dir, ".pistat-write-probe-*")
	if err != nil {
		return false
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return true
}

// Config is the whole of pistat's configuration.
type Config struct {
	// Listen is the address the HTTP server binds, as host:port.
	Listen string `toml:"listen"`

	// Token authenticates every request. It is generated on first run when
	// absent and must be treated as a secret.
	Token string `toml:"token"`

	// TLSCert and TLSKey enable HTTPS when both are set. Without them the
	// session cookie crosses the network in the clear, which is the reason
	// the cookie only carries the Secure attribute when these are present.
	TLSCert string `toml:"tls_cert"`
	TLSKey  string `toml:"tls_key"`

	// Collectors disables individual collectors by name. A collector absent
	// from the map runs.
	Collectors map[string]bool `toml:"collectors"`
}

func Default() Config {
	return Config{
		Listen:     ":9700",
		Collectors: map[string]bool{},
	}
}

// Load reads path over the defaults. A missing file is not an error: a first
// run on a fresh machine has no configuration yet.
func Load(path string) (Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}

	if err := toml.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse %s: %w", path, err)
	}

	if cfg.Collectors == nil {
		cfg.Collectors = map[string]bool{}
	}

	return cfg, nil
}

// ApplyEnv overrides the configuration from PISTAT_* variables. Only variables
// that are set have any effect.
func (c *Config) ApplyEnv(getenv func(string) string) {
	overrides := []struct {
		name  string
		field *string
	}{
		{"PISTAT_LISTEN", &c.Listen},
		{"PISTAT_TOKEN", &c.Token},
		{"PISTAT_TLS_CERT", &c.TLSCert},
		{"PISTAT_TLS_KEY", &c.TLSKey},
	}

	for _, override := range overrides {
		if value := getenv(override.name); value != "" {
			*override.field = value
		}
	}
}

// TLSEnabled reports whether both halves of a certificate pair are configured.
func (c *Config) TLSEnabled() bool {
	return c.TLSCert != "" && c.TLSKey != ""
}

// EnsureToken generates a token when none is configured, reporting whether it
// had to. The caller is responsible for persisting the result and for telling
// the operator what it is — a token nobody knows is a locked door.
func (c *Config) EnsureToken() (generated bool, err error) {
	if c.Token != "" {
		return false, nil
	}

	raw := make([]byte, tokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return false, fmt.Errorf("generate token: %w", err)
	}

	c.Token = base64.RawURLEncoding.EncodeToString(raw)
	return true, nil
}

// Save writes the configuration to path with owner-only permissions.
//
// The file is written to a temporary sibling and renamed, so a crash midway
// cannot leave a truncated configuration — and so the secret never exists at
// a readable mode, even briefly.
func (c *Config) Save(path string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}

	temp, err := os.CreateTemp(dir, ".config-*.toml")
	if err != nil {
		return fmt.Errorf("create temporary file in %s: %w", dir, err)
	}
	defer os.Remove(temp.Name())

	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return fmt.Errorf("restrict permissions on %s: %w", temp.Name(), err)
	}

	if err := toml.NewEncoder(temp).Encode(c); err != nil {
		temp.Close()
		return fmt.Errorf("encode configuration: %w", err)
	}

	if err := temp.Close(); err != nil {
		return fmt.Errorf("close %s: %w", temp.Name(), err)
	}

	if err := os.Rename(temp.Name(), path); err != nil {
		return fmt.Errorf("install %s: %w", path, err)
	}

	return nil
}
