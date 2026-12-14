// Package config loads the server settings from the environment and stores
// credentials on disk.
//
// The CTS host and the platform package id default to the A-Chat installation;
// the environment overrides them.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Environment variables read by Load.
const (
	EnvHost              = "ACHAT_HOST"
	EnvETSHost           = "ACHAT_ETS_HOST"
	EnvPlatformPackageID = "ACHAT_PLATFORM_PACKAGE_ID"
	EnvLocale            = "ACHAT_LOCALE"
	EnvStateDir          = "ACHAT_STATE_DIR"
)

// Defaults for the A-Chat installation.
const (
	DefaultHost              = "cts1.achat24.ru"
	DefaultPlatformPackageID = "com.pyligrim.alphach"
)

const (
	defaultLocale = "ru"
	stateDirName  = "achat-mcp"
)

// Config is the server configuration.
type Config struct {
	// Host is the CTS host name, e.g. cts1.example.org.
	Host string
	// ETSHost is an explicit ETS host or URL; empty means ets.<domain of Host>.
	ETSHost string
	// PlatformPackageID is sent by the QR login.
	PlatformPackageID string
	Locale            string
	// StateDir holds the credentials file.
	StateDir string
}

// Load reads the configuration through getenv (os.Getenv in production).
func Load(getenv func(string) string) (Config, error) {
	get := func(k string) string { return strings.TrimSpace(getenv(k)) }

	cfg := Config{
		Host:              get(EnvHost),
		ETSHost:           get(EnvETSHost),
		PlatformPackageID: get(EnvPlatformPackageID),
		Locale:            get(EnvLocale),
		StateDir:          get(EnvStateDir),
	}

	if cfg.Host == "" {
		cfg.Host = DefaultHost
	}

	if cfg.PlatformPackageID == "" {
		cfg.PlatformPackageID = DefaultPlatformPackageID
	}

	if cfg.Locale == "" {
		cfg.Locale = defaultLocale
	}

	if cfg.StateDir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("config: state dir: %w", err)
		}

		cfg.StateDir = filepath.Join(base, stateDirName)
	}

	return cfg, nil
}

// BaseURL is the CTS base URL.
func (c Config) BaseURL() string {
	return "https://" + c.Host
}

// ETSBaseURL is the ETS (apigw) base URL.
func (c Config) ETSBaseURL() string {
	if c.ETSHost == "" {
		return "https://ets." + domain(c.Host)
	}

	if strings.HasPrefix(c.ETSHost, "https://") || strings.HasPrefix(c.ETSHost, "http://") {
		return strings.TrimRight(c.ETSHost, "/")
	}

	return "https://" + c.ETSHost
}

// domain drops the first label of a host with more than two labels.
func domain(host string) string {
	labels := strings.Split(host, ".")
	if len(labels) > 2 {
		return strings.Join(labels[1:], ".")
	}

	return host
}

// WebOrigin is the web client origin sent as Origin/Referer.
func (c Config) WebOrigin() string {
	return "https://" + domain(c.Host)
}
