package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Config is read from ~/.config/spot/config.json, which is written with
// these defaults on first use.
type Config struct {
	Project     string `json:"project"`
	Zone        string `json:"zone"`
	Name        string `json:"name"`
	Machine     string `json:"machine"`
	DiskType    string `json:"disk_type"`
	BootGB      int64  `json:"boot_gb"`
	DataGB      int64  `json:"data_gb"`
	IdleMinutes int    `json:"idle_minutes"`
	MaxHours    int    `json:"max_hours"`
	// Repos are checkouts spot dash lists besides the ones spot has seen
	// (~/ allowed).
	Repos []string `json:"repos,omitzero"`
}

var defaultConfig = Config{
	Zone:        "europe-west4-a",
	Name:        "spot",
	Machine:     "n4-standard-16",
	DiskType:    "hyperdisk-balanced",
	BootGB:      50,
	DataGB:      200,
	IdleMinutes: 20,
	MaxHours:    24,
}

func configDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".config", "spot")
	return dir, os.MkdirAll(dir, 0o700)
}

func loadConfig(dir string) (Config, error) {
	path := filepath.Join(dir, "config.json")
	cfg := defaultConfig
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = json.MarshalIndent(cfg, "", "  ")
		if err != nil {
			return cfg, err
		}
		if err := os.WriteFile(path, append(data, '\n'), 0o600); err != nil {
			return cfg, err
		}
		return cfg, cfg.validate(path)
	}
	if err != nil {
		return cfg, err
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, cfg.validate(path)
}

var validZone = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9]+-[a-z]$`)

func (c Config) validate(path string) error {
	switch {
	case c.Project == "":
		return fmt.Errorf("set project in %s to your Google Cloud project id", path)
	case !validZone.MatchString(c.Zone):
		return fmt.Errorf("zone %q in %s is not a zone like europe-west4-a", c.Zone, path)
	case c.IdleMinutes <= 0 || c.MaxHours <= 0:
		return fmt.Errorf("idle_minutes and max_hours in %s must be positive", path)
	}
	return nil
}
