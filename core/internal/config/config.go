// Package config loads config.json: the gateway password and the providers.
// It is a temporary source of secrets until Keychain and the database (ADR 4).
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

const minTokenLen = 16

var codeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

type Provider struct {
	Code    string `json:"code"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key,omitempty"`
}

type Config struct {
	GatewayToken string     `json:"gateway_token"`
	Providers    []Provider `json:"providers"`
}

func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "darwin" {
		return filepath.Join(dir, "LLM Hub", "config.json"), nil
	}
	return filepath.Join(dir, "llmhub", "config.json"), nil
}

// Load reads and validates the file. Warnings are problems that do not stop the gateway.
func Load(path string) (*Config, []string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("config.json not found: %s", path)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	cfg, err := Parse(data)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}

	var warnings []string
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
			warnings = append(warnings, fmt.Sprintf(
				"%s is readable by other users (mode %o): run chmod 600 %q",
				path, info.Mode().Perm(), path))
		}
	}
	for _, p := range cfg.Providers {
		if isPlainHTTPToRemote(p.BaseURL) {
			warnings = append(warnings, fmt.Sprintf(
				"provider %s: base_url is not https, the API key will travel over the network in plain text", p.Code))
		}
	}
	return cfg, warnings, nil
}

// Parse decodes and validates the config and normalizes base URLs.
// Error messages never contain the gateway token or API keys.
func Parse(data []byte) (*Config, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields() // a typo in our own file should fail loudly, not be ignored
	var cfg Config
	if err := dec.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid config.json: %w", err)
	}

	if cfg.GatewayToken == "" {
		return nil, errors.New("gateway_token: gateway password is not set")
	}
	if len(cfg.GatewayToken) < minTokenLen {
		return nil, fmt.Errorf("gateway_token: gateway password is shorter than %d characters", minTokenLen)
	}
	if len(cfg.Providers) == 0 {
		return nil, errors.New("providers: at least one provider is required")
	}

	seen := make(map[string]bool, len(cfg.Providers))
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if p.Code == "" {
			return nil, fmt.Errorf("providers[%d].code: provider code is not set", i)
		}
		if !codeRe.MatchString(p.Code) {
			return nil, fmt.Errorf("providers[%d].code %q: only lowercase latin letters, digits and hyphens are allowed", i, p.Code)
		}
		if seen[p.Code] {
			return nil, fmt.Errorf("providers: code %q is used twice", p.Code)
		}
		seen[p.Code] = true

		u, err := url.Parse(p.BaseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return nil, fmt.Errorf("providers[%d].base_url of %s: want a URL like https://host/path", i, p.Code)
		}
		// Adapters append "/chat/completions"; a trailing slash would give "//".
		p.BaseURL = strings.TrimRight(p.BaseURL, "/")
	}
	return &cfg, nil
}

func isPlainHTTPToRemote(baseURL string) bool {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if host == "localhost" {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
