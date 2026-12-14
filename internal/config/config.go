package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	AppName = "aiprofileswitcher"
	Version = 1
)

// Provider describes an API that can list models and the Claude Code
// endpoint those models are served from.
type Provider struct {
	Label       string `json:"label,omitempty"`
	Kind        string `json:"kind,omitempty"` // opencode, openai, ollama
	CatalogURL  string `json:"catalogUrl"`
	ModelPrefix string `json:"modelPrefix"`
	BaseURL     string `json:"baseUrl,omitempty"`
	TokenEnv    string `json:"tokenEnv,omitempty"`
	// NoToken marks providers that do not require credentials, such as a local
	// Ollama server.
	NoToken bool `json:"noToken,omitempty"`
	// DefaultToken is written to ANTHROPIC_AUTH_TOKEN when a provider needs a
	// placeholder credential instead of a real secret.
	DefaultToken string `json:"defaultToken,omitempty"`
}

// RequiresToken reports whether the provider needs a real API token.
func (p Provider) RequiresToken() bool { return !p.NoToken }

// NormalizeBaseURL makes base URLs comparable by removing trailing slashes.
func NormalizeBaseURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "/")
}

// SameBaseURL reports whether two base URLs point to the same endpoint.
func SameBaseURL(a, b string) bool {
	return NormalizeBaseURL(a) == NormalizeBaseURL(b)
}

// IsLocalBaseURL reports whether an endpoint points at the local machine.
// Ollama needs no real API key in that case, only a placeholder.
func IsLocalBaseURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "::1" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Config is host-local application configuration. It never contains secrets.
type Config struct {
	Version         int                 `json:"version"`
	ProfilesDir     string              `json:"profilesDir"`
	SettingsPath    string              `json:"settingsPath"`
	DefaultProvider string              `json:"defaultProvider"`
	Providers       map[string]Provider `json:"providers"`
	ModelsCacheTTL  string              `json:"modelsCacheTtl,omitempty"`
}

// Default returns the configuration used on a fresh install.
func Default() *Config {
	home, _ := os.UserHomeDir()
	return &Config{
		Version:         Version,
		ProfilesDir:     filepath.Join(ConfigDir(), "profiles"),
		SettingsPath:    filepath.Join(home, ".claude", "settings.json"),
		DefaultProvider: "opencode-go",
		Providers: map[string]Provider{
			"opencode-go": {
				Label:       "OpenCode Go",
				Kind:        "opencode",
				CatalogURL:  "https://opencode.ai/inference/go/v1/models",
				ModelPrefix: "opencode-go/",
				BaseURL:     "https://opencode.ai/inference/anthropic/",
				TokenEnv:    "OPENCODE_API_KEY",
			},
			"opencode": {
				Label:       "OpenCode Console",
				Kind:        "opencode",
				CatalogURL:  "https://opencode.ai/inference/v1/models",
				ModelPrefix: "opencode/",
				BaseURL:     "https://opencode.ai/inference/anthropic/",
				TokenEnv:    "OPENCODE_API_KEY",
			},
			"deepseek": {
				Label:       "DeepSeek",
				Kind:        "openai",
				CatalogURL:  "https://api.deepseek.com/models",
				ModelPrefix: "",
				BaseURL:     "https://api.deepseek.com/anthropic",
				TokenEnv:    "DEEPSEEK_API_KEY",
			},
			"ollama": {
				Label:        "Ollama (local)",
				Kind:         "ollama",
				CatalogURL:   "http://localhost:11434/api/tags",
				ModelPrefix:  "",
				BaseURL:      "http://localhost:11434",
				TokenEnv:     "OLLAMA_API_KEY",
				NoToken:      true,
				DefaultToken: "ollama",
			},
			"ollama-cloud": {
				Label:      "Ollama Cloud",
				Kind:       "ollama",
				CatalogURL: "https://ollama.com/api/tags",
				BaseURL:    "https://ollama.com",
				TokenEnv:   "OLLAMA_API_KEY",
			},
		},
		ModelsCacheTTL: "1h",
	}
}

// Load reads the config. The second result reports whether the file existed.
func Load() (*Config, bool, error) {
	path := ConfigPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Default(), false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read config %s: %w", path, err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, true, fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.normalize()
	return &cfg, true, nil
}

// LoadOrCreate loads the config or creates it with defaults.
func LoadOrCreate() (*Config, error) {
	cfg, exists, err := Load()
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := cfg.Save(); err != nil {
			return nil, err
		}
	}
	return cfg, nil
}

func (c *Config) normalize() {
	def := Default()
	if c.Version == 0 {
		c.Version = Version
	}
	if c.ProfilesDir == "" {
		c.ProfilesDir = def.ProfilesDir
	}
	if c.SettingsPath == "" {
		c.SettingsPath = def.SettingsPath
	}
	if c.DefaultProvider == "" {
		c.DefaultProvider = def.DefaultProvider
	}
	if c.ModelsCacheTTL == "" {
		c.ModelsCacheTTL = def.ModelsCacheTTL
	}
	if c.Providers == nil {
		c.Providers = def.Providers
	} else {
		for id, d := range def.Providers {
			p, ok := c.Providers[id]
			if !ok {
				c.Providers[id] = d
				continue
			}
			if p.Label == "" {
				p.Label = d.Label
			}
			if p.Kind == "" {
				p.Kind = d.Kind
			}
			if p.BaseURL == "" {
				p.BaseURL = d.BaseURL
			}
			if p.TokenEnv == "" {
				p.TokenEnv = d.TokenEnv
			}
			if id == "ollama" {
				p.NoToken = true
				if p.DefaultToken == "" {
					p.DefaultToken = d.DefaultToken
				}
			}
			c.Providers[id] = p
		}
	}
	c.DefaultProvider = strings.TrimSpace(c.DefaultProvider)
	if c.DefaultProvider == "" {
		c.DefaultProvider = def.DefaultProvider
	}
	if _, ok := c.Providers[c.DefaultProvider]; !ok {
		c.DefaultProvider = def.DefaultProvider
	}
	c.ProfilesDir = mustAbs(Expand(c.ProfilesDir))
	c.SettingsPath = mustAbs(Expand(c.SettingsPath))
}

// Resolve expands ~ and makes a path absolute.
func Resolve(path string) string {
	return mustAbs(Expand(strings.TrimSpace(path)))
}

func mustAbs(path string) string {
	if path == "" {
		return path
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return abs
}

// Save writes the config atomically.
func (c *Config) Save() error {
	if err := os.MkdirAll(ConfigDir(), 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomic(ConfigPath(), data, 0o644)
}

// Provider returns the provider config by id.
func (c *Config) Provider(id string) (Provider, bool) {
	p, ok := c.Providers[id]
	return p, ok
}

// ProviderIDs returns configured provider ids in alphabetical order.
func (c *Config) ProviderIDs() []string {
	ids := make([]string, 0, len(c.Providers))
	for id := range c.Providers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// ProviderForBaseURL returns the provider whose base URL matches.
func (c *Config) ProviderForBaseURL(baseURL string) (string, bool) {
	for _, id := range c.ProviderIDs() {
		p := c.Providers[id]
		if p.BaseURL != "" && SameBaseURL(p.BaseURL, baseURL) {
			return id, true
		}
	}
	return "", false
}

// ModelProvider returns the provider whose base URL matches and whose model
// prefix fits the given values. Several providers may share one endpoint
// (for example OpenCode Go and OpenCode Console), so the prefix decides.
func (c *Config) ModelProvider(baseURL string, models map[string]string) (string, bool) {
	best := ""
	bestScore := -1
	for _, id := range c.ProviderIDs() {
		p := c.Providers[id]
		if p.BaseURL == "" || !SameBaseURL(p.BaseURL, baseURL) {
			continue
		}
		score := 0
		if p.ModelPrefix != "" {
			for _, value := range models {
				if strings.HasPrefix(strings.TrimSpace(value), p.ModelPrefix) {
					score++
				}
			}
		}
		if score > bestScore {
			best = id
			bestScore = score
		} else if score == 0 && bestScore == 0 && id == c.DefaultProvider {
			// No model carries a known prefix; prefer the configured default.
			best = id
		}
	}
	return best, best != ""
}

func ConfigDir() string {
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, AppName)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", AppName)
}

func CacheDir() string {
	if d := os.Getenv("XDG_CACHE_HOME"); d != "" {
		return filepath.Join(d, AppName)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", AppName)
}

func StateDir() string {
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, AppName)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", AppName)
}

func ConfigPath() string      { return filepath.Join(ConfigDir(), "config.json") }
func CredentialsPath() string { return filepath.Join(ConfigDir(), "credentials.json") }

// Expand resolves a leading ~ in a path.
func Expand(path string) string {
	if path == "~" {
		home, _ := os.UserHomeDir()
		return home
	}
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, path[2:])
	}
	return path
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
