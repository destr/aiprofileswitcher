package service

import (
	"os"
	"path/filepath"
	"testing"

	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
)

func testService(t *testing.T) *Service {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("OPENCODE_API_KEY", "test-token")

	settings := `{"env":{` +
		`"ANTHROPIC_BASE_URL":"https://opencode.ai/inference/anthropic/",` +
		`"ANTHROPIC_MODEL":"opencode-go/a",` +
		`"ANTHROPIC_DEFAULT_OPUS_MODEL":"opencode-go/b",` +
		`"ANTHROPIC_DEFAULT_SONNET_MODEL":"opencode-go/c",` +
		`"ANTHROPIC_DEFAULT_HAIKU_MODEL":"opencode-go/d",` +
		`"CLAUDE_CODE_SUBAGENT_MODEL":"opencode-go/e"}}`
	settingsPath := filepath.Join(root, "home", ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settingsPath, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.ProfilesDir = filepath.Join(root, "profiles")
	cfg.SettingsPath = settingsPath
	svc, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func testProfile(name, mainModel string) *profile.Profile {
	p := profile.New(name, "opencode-go")
	p.Models["ANTHROPIC_MODEL"] = mainModel
	p.Models["ANTHROPIC_DEFAULT_OPUS_MODEL"] = "opencode-go/b"
	p.Models["ANTHROPIC_DEFAULT_SONNET_MODEL"] = "opencode-go/c"
	p.Models["ANTHROPIC_DEFAULT_HAIKU_MODEL"] = "opencode-go/d"
	p.Models["CLAUDE_CODE_SUBAGENT_MODEL"] = "opencode-go/e"
	return p
}

func TestMatchProfiles(t *testing.T) {
	svc := testService(t)

	exact := testProfile("exact", "opencode-go/a")
	partial := testProfile("partial", "opencode-go/other")
	incomplete := testProfile("incomplete", "opencode-go/a")
	incomplete.Models["CLAUDE_CODE_SUBAGENT_MODEL"] = ""

	matches, err := svc.MatchProfiles([]*profile.Profile{partial, incomplete, exact})
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 3 {
		t.Fatalf("got %d matches, want 3", len(matches))
	}

	if matches[0].Exact || matches[0].Matched != 5 {
		t.Fatalf("partial match = %+v, want 5/6 and not exact", matches[0])
	}
	if matches[1].Exact || matches[1].Matched != 5 {
		t.Fatalf("incomplete match = %+v, want 5/6 and not exact", matches[1])
	}
	if !matches[2].Exact || matches[2].Matched != 6 {
		t.Fatalf("exact match = %+v, want 6/6 and exact", matches[2])
	}

	active, ok := svc.ActiveProfile([]*profile.Profile{partial, incomplete, exact})
	if !ok {
		t.Fatal("ActiveProfile did not find the exact profile")
	}
	if active.Name != exact.Name {
		t.Fatalf("active profile = %q, want %q", active.Name, exact.Name)
	}
}

func TestActiveProfileIgnoresEmptyValues(t *testing.T) {
	svc := testService(t)

	empty := profile.New("empty", "opencode-go")
	active, ok := svc.ActiveProfile([]*profile.Profile{empty})
	if ok || active != nil {
		t.Fatalf("empty profile reported as active: %+v", active)
	}
}

func TestPlanProfileUsesOverrideAndProviderToken(t *testing.T) {
	svc := testService(t)
	t.Setenv("DEEPSEEK_API_KEY", "deepseek-secret")

	p := testProfile("deepseek", "deepseek-v4-pro")
	p.Provider = "deepseek"
	p.BaseURL = "https://proxy.example.com/anthropic/"

	values, err := svc.PlanProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := values[profile.BaseURLKey]; got != p.BaseURL {
		t.Errorf("base URL = %q, want %q", got, p.BaseURL)
	}
	if got := values[profile.AuthTokenKey]; got != "deepseek-secret" {
		t.Errorf("auth token = %q", got)
	}
	if got, ok := values[profile.APIKey]; !ok || got != "" {
		t.Errorf("ANTHROPIC_API_KEY = %q (present=%v), want it cleared", got, ok)
	}
}

func TestPlanProfileOllamaDefaultToken(t *testing.T) {
	svc := testService(t)
	t.Setenv("OLLAMA_API_KEY", "")

	p := testProfile("local", "qwen3:8b")
	p.Provider = "ollama"

	values, err := svc.PlanProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := values[profile.BaseURLKey]; got != "http://localhost:11434" {
		t.Errorf("base URL = %q", got)
	}
	if got := values[profile.AuthTokenKey]; got != "ollama" {
		t.Errorf("auth token = %q, want the Ollama placeholder", got)
	}
}

func TestOllamaTokenPolicyFollowsBaseURL(t *testing.T) {
	svc := testService(t)
	svc.Cfg.Providers["ollama-test"] = config.Provider{
		Label:      "Ollama Test",
		Kind:       "ollama",
		CatalogURL: "http://127.0.0.1:1/api/tags",
		BaseURL:    "http://127.0.0.1:11434",
		TokenEnv:   "APS_TEST_OLLAMA_UNUSED",
		NoToken:    true,
	}
	t.Setenv("APS_TEST_OLLAMA_UNUSED", "")

	local := testProfile("local", "qwen3:8b")
	local.Provider = "ollama-test"
	values, err := svc.PlanProfile(local)
	if err != nil {
		t.Fatal(err)
	}
	if got := values[profile.AuthTokenKey]; got != "ollama" {
		t.Fatalf("local token = %q, want placeholder", got)
	}
	if svc.ProviderNeedsToken("ollama-test") {
		t.Fatal("local Ollama must not require a token")
	}

	// The same provider pointed at the cloud endpoint must use a real key.
	cloud := local.Clone()
	cloud.BaseURL = "https://ollama.com"
	if _, err := svc.PlanProfile(cloud); err == nil {
		t.Fatal("expected a missing-token error for a remote endpoint")
	}

	t.Setenv("APS_TEST_OLLAMA_UNUSED", "cloud-key")
	values, err = svc.PlanProfile(cloud)
	if err != nil {
		t.Fatal(err)
	}
	if got := values[profile.AuthTokenKey]; got != "cloud-key" {
		t.Fatalf("remote token = %q, want the real key", got)
	}

	// A local endpoint still uses the placeholder even when a key exists.
	values, err = svc.PlanProfile(local)
	if err != nil {
		t.Fatal(err)
	}
	if got := values[profile.AuthTokenKey]; got != "ollama" {
		t.Fatalf("local token = %q, want placeholder", got)
	}

	pcfg := svc.Cfg.Providers["ollama-test"]
	pcfg.BaseURL = "https://ollama.com"
	svc.Cfg.Providers["ollama-test"] = pcfg
	if !svc.ProviderNeedsToken("ollama-test") {
		t.Fatal("remote Ollama must require a token")
	}
}

func TestPlanProfileRequiresToken(t *testing.T) {
	svc := testService(t)
	svc.Cfg.Providers["needs-token"] = config.Provider{
		Kind:       "openai",
		CatalogURL: "https://example.com/models",
		BaseURL:    "https://example.com/anthropic",
		TokenEnv:   "APS_TEST_UNUSED_TOKEN",
	}
	p := testProfile("ds", "some-model")
	p.Provider = "needs-token"
	if _, err := svc.PlanProfile(p); err == nil {
		t.Fatal("expected a missing-token error")
	}
}

func TestMatchProfilesIncludesBaseURL(t *testing.T) {
	svc := testService(t)

	sameProvider := testProfile("same", "opencode-go/a")
	otherProvider := testProfile("other", "opencode-go/a")
	otherProvider.Provider = "deepseek"

	matches, err := svc.MatchProfiles([]*profile.Profile{sameProvider, otherProvider})
	if err != nil {
		t.Fatal(err)
	}
	if !matches[0].Exact || matches[0].Matched != 6 {
		t.Fatalf("same-provider match = %+v, want exact", matches[0])
	}
	if matches[1].Exact || matches[1].Matched != 5 {
		t.Fatalf("other-provider match = %+v, want 5/6", matches[1])
	}
}

func TestApplyProfileWritesBaseURLAndToken(t *testing.T) {
	svc := testService(t)
	p := testProfile("apply", "opencode-go/a")

	res, err := svc.ApplyProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	// The model values already match; only the provider token is new.
	if len(res.Diff) != 1 || res.Diff[0].Key != profile.AuthTokenKey {
		t.Fatalf("unexpected first diff: %+v", res.Diff)
	}

	p.BaseURL = "https://custom.example.com/anthropic"
	res, err = svc.ApplyProfile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Diff) == 0 {
		t.Fatal("expected base URL and token changes")
	}
	env, err := svc.Settings.Env()
	if err != nil {
		t.Fatal(err)
	}
	if env[profile.BaseURLKey] != p.BaseURL {
		t.Errorf("base URL = %q", env[profile.BaseURLKey])
	}
	if env[profile.AuthTokenKey] != "test-token" {
		t.Errorf("auth token = %q", env[profile.AuthTokenKey])
	}
}
