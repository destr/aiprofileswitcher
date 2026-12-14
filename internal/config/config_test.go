package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExpand(t *testing.T) {
	home, _ := os.UserHomeDir()
	tests := map[string]string{
		"~":         home,
		"~/x/y":     filepath.Join(home, "x/y"),
		"/abs/path": "/abs/path",
		"relative":  "relative",
	}
	for input, want := range tests {
		if got := Expand(input); got != want {
			t.Errorf("Expand(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSaveLoad(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("HOME", filepath.Join(root, "home"))

	cfg := Default()
	cfg.ProfilesDir = filepath.Join(root, "profiles")
	cfg.SettingsPath = filepath.Join(root, "settings.json")
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}

	loaded, exists, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("config should exist")
	}
	if loaded.ProfilesDir != cfg.ProfilesDir || loaded.SettingsPath != cfg.SettingsPath {
		t.Fatalf("roundtrip mismatch: %#v", loaded)
	}
	if loaded.Providers["opencode-go"].ModelPrefix != "opencode-go/" {
		t.Fatalf("provider defaults missing: %#v", loaded.Providers)
	}
}

func TestLoadMissing(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	cfg, exists, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("config should not exist")
	}
	if cfg.DefaultProvider != "opencode-go" {
		t.Fatalf("unexpected defaults: %#v", cfg)
	}
}

func TestNormalizeUpgradesOldProviders(t *testing.T) {
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("HOME", filepath.Join(root, "home"))

	if err := os.MkdirAll(ConfigDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	old := `{
  "version": 1,
  "profilesDir": "` + filepath.Join(root, "profiles") + `",
  "settingsPath": "` + filepath.Join(root, "settings.json") + `",
  "defaultProvider": "opencode-go",
  "providers": {
    "opencode-go": {
      "label": "OpenCode Go",
      "catalogUrl": "https://opencode.ai/inference/go/v1/models",
      "modelPrefix": "opencode-go/"
    }
  }
}`
	if err := os.WriteFile(ConfigPath(), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, exists, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if !exists {
		t.Fatal("config should exist")
	}
	oc, _ := cfg.Provider("opencode-go")
	if oc.Kind != "opencode" {
		t.Errorf("kind = %q, want opencode", oc.Kind)
	}
	if oc.BaseURL != "https://opencode.ai/inference/anthropic/" {
		t.Errorf("base URL = %q", oc.BaseURL)
	}
	for _, id := range []string{"deepseek", "ollama", "ollama-cloud"} {
		if _, ok := cfg.Provider(id); !ok {
			t.Errorf("provider %q was not added", id)
		}
	}
	ollama, _ := cfg.Provider("ollama")
	if !ollama.NoToken || ollama.DefaultToken != "ollama" {
		t.Errorf("ollama defaults missing: %#v", ollama)
	}
}

func TestProviderForBaseURL(t *testing.T) {
	cfg := Default()
	if id, ok := cfg.ProviderForBaseURL("https://api.deepseek.com/anthropic/"); !ok || id != "deepseek" {
		t.Fatalf("ProviderForBaseURL = %q, %v", id, ok)
	}
	if _, ok := cfg.ProviderForBaseURL("https://example.com"); ok {
		t.Fatal("unexpected provider match")
	}
}

func TestIsLocalBaseURL(t *testing.T) {
	local := []string{
		"http://localhost:11434",
		"http://LOCALHOST:11434/",
		"http://127.0.0.1:11434",
		"http://127.1.2.3:11434",
		"http://[::1]:11434",
		"http://ollama.localhost",
	}
	for _, raw := range local {
		if !IsLocalBaseURL(raw) {
			t.Errorf("IsLocalBaseURL(%q) = false, want true", raw)
		}
	}
	remote := []string{
		"https://ollama.com",
		"https://api.example.com",
		"http://192.168.1.10:11434",
		"",
		"not a url",
	}
	for _, raw := range remote {
		if IsLocalBaseURL(raw) {
			t.Errorf("IsLocalBaseURL(%q) = true, want false", raw)
		}
	}
}

func TestOllamaProviders(t *testing.T) {
	cfg := Default()
	local, ok := cfg.Provider("ollama")
	if !ok {
		t.Fatal("local ollama provider missing")
	}
	if !local.NoToken || local.DefaultToken != "ollama" || !IsLocalBaseURL(local.BaseURL) {
		t.Fatalf("unexpected local ollama config: %#v", local)
	}

	cloud, ok := cfg.Provider("ollama-cloud")
	if !ok {
		t.Fatal("ollama-cloud provider missing")
	}
	if cloud.NoToken || cloud.DefaultToken != "" || cloud.TokenEnv != "OLLAMA_API_KEY" {
		t.Fatalf("unexpected cloud ollama config: %#v", cloud)
	}
	if IsLocalBaseURL(cloud.BaseURL) {
		t.Fatalf("cloud base URL treated as local: %q", cloud.BaseURL)
	}
	if id, ok := cfg.ProviderForBaseURL("https://ollama.com/"); !ok || id != "ollama-cloud" {
		t.Fatalf("cloud base URL maps to %q, %v", id, ok)
	}
}

func TestModelProviderUsesPrefix(t *testing.T) {
	cfg := Default()
	base := "https://opencode.ai/inference/anthropic/"

	goModels := map[string]string{"ANTHROPIC_MODEL": "opencode-go/glm-5.3"}
	if id, ok := cfg.ModelProvider(base, goModels); !ok || id != "opencode-go" {
		t.Fatalf("opencode-go inference = %q, %v", id, ok)
	}

	consoleModels := map[string]string{"ANTHROPIC_MODEL": "opencode/glm-5.3"}
	if id, ok := cfg.ModelProvider(base, consoleModels); !ok || id != "opencode" {
		t.Fatalf("opencode console inference = %q, %v", id, ok)
	}

	unknown := map[string]string{"ANTHROPIC_MODEL": "glm-5.3"}
	if _, ok := cfg.ModelProvider(base, unknown); !ok {
		t.Fatal("expected a provider for a shared endpoint")
	}
}
