package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
	"aiprofileswitcher/internal/service"
)

func testModel(t *testing.T) *model {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", filepath.Join(root, "home"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("OPENCODE_API_KEY", "test-token")

	settings := `{"env":{"ANTHROPIC_BASE_URL":"https://opencode.ai/inference/anthropic/","ANTHROPIC_MODEL":"opencode-go/glm-5.3","ANTHROPIC_DEFAULT_OPUS_MODEL":"opencode-go/glm-5.3","ANTHROPIC_DEFAULT_SONNET_MODEL":"opencode-go/glm-5.3","ANTHROPIC_DEFAULT_HAIKU_MODEL":"opencode-go/glm-5.3-flash","CLAUDE_CODE_SUBAGENT_MODEL":"opencode-go/glm-5.3-flash"},"model":"opusplan"}`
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
	cfg.Save()

	svc, err := service.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	svc.Provider = provider.NewOpenCode("opencode-go", "http://invalid", "opencode-go/", "test-token")
	m := newModel(svc)
	m.width = 100
	m.height = 30
	m.models = []provider.Model{
		{ID: "glm-5.3", Name: "GLM-5.3", Type: "chat", Tools: true, Context: 1000000},
		{ID: "deepseek-v4.1-flash", Name: "DeepSeek V4.1 Flash", Type: "chat", Tools: true, Context: 1000000},
	}
	return m
}

func TestViewScreens(t *testing.T) {
	m := testModel(t)
	if got := m.View(); got == "" {
		t.Fatal("main view is empty")
	}

	p := profile.New("Test", "opencode-go")
	for _, key := range profile.EnvKeys {
		p.Models[key] = "opencode-go/glm-5.3"
	}
	m.profiles = []*profile.Profile{p}
	m.active = p

	for _, screen := range []screen{
		screenMain,
		screenEditor,
		screenPicker,
		screenSettings,
		screenToken,
		screenConfirmApply,
		screenConfirmDelete,
	} {
		m.screen = screen
		switch screen {
		case screenEditor:
			m.openEditor(p, p.Name)
			m.screen = screenEditor
		case screenPicker:
			m.openEditor(p, p.Name)
			m.openPicker("ANTHROPIC_MODEL")
		case screenSettings:
			m.profilesInput.SetValue(m.svc.Cfg.ProfilesDir)
			m.settingsInput.SetValue(m.svc.Cfg.SettingsPath)
		case screenConfirmApply:
			m.pendingProfile = p
			m.diff, _ = m.profileDiff(p)
		case screenConfirmDelete:
			m.pendingDelete = p
		}
		if got := m.View(); got == "" {
			t.Fatalf("view for screen %d is empty", screen)
		}
	}
}

func TestEditorShowsProviderAndBaseURL(t *testing.T) {
	m := testModel(t)

	p := testProfile(t, "Local")
	p.Provider = "ollama"
	for _, key := range profile.EnvKeys {
		p.Models[key] = "qwen3:8b"
	}

	m.openEditor(p, p.Name)
	view := m.View()
	if !strings.Contains(view, "Ollama") {
		t.Fatalf("editor does not show the provider label:\n%s", view)
	}
	if !strings.Contains(view, "http://localhost:11434") {
		t.Fatalf("editor does not show the provider base URL:\n%s", view)
	}

	m.editCursor = 1
	m.cycleProvider(1)
	if m.edit.Provider == "ollama" {
		t.Fatal("provider did not change")
	}
	want := m.svc.ProviderBaseURL(m.edit.Provider)
	if got := m.baseURLInput.Value(); got != want {
		t.Fatalf("base URL input = %q, want %q", got, want)
	}
}

func TestSaveEditorKeepsOnlyNonDefaultBaseURL(t *testing.T) {
	m := testModel(t)
	p := testProfile(t, "Custom")
	p.Provider = "ollama"

	m.openEditor(p, p.Name)
	m.saveEditor()
	if m.edit != nil {
		t.Fatalf("editor did not close: %v", m.edit)
	}
	saved, err := m.svc.Profiles.Find(p.Name)
	if err != nil {
		t.Fatal(err)
	}
	if saved.BaseURL != "" {
		t.Fatalf("default base URL stored in the profile: %q", saved.BaseURL)
	}

	m.openEditor(saved, saved.Name)
	m.baseURLInput.SetValue("http://192.168.1.10:11434/")
	m.saveEditor()
	saved, err = m.svc.Profiles.Find(p.Name)
	if err != nil {
		t.Fatal(err)
	}
	if saved.BaseURL != "http://192.168.1.10:11434/" {
		t.Fatalf("base URL override not saved: %q", saved.BaseURL)
	}
}

func TestCursorSwitchesCatalogProvider(t *testing.T) {
	m := testModel(t)
	m.svc.Cfg.Providers["lab"] = config.Provider{
		Label:      "Lab",
		Kind:       "ollama",
		CatalogURL: "http://127.0.0.1:1/api/tags",
		BaseURL:    "http://127.0.0.1:1",
		NoToken:    true,
	}
	lab := testProfile(t, "Lab Profile")
	lab.Provider = "lab"
	for _, key := range profile.EnvKeys {
		lab.Models[key] = "local-model"
	}
	m.profiles = []*profile.Profile{lab}
	m.cursor = 0

	cmd := m.syncCatalogProvider()
	if m.modelsFor != "lab" {
		t.Fatalf("modelsFor = %q, want lab", m.modelsFor)
	}
	if cmd == nil {
		t.Fatal("expected a catalog load command")
	}
	if got := m.prefixFor(m.modelsFor); got != "" {
		t.Fatalf("prefix for lab = %q, want empty", got)
	}
}

func TestNewModelSelectsActiveProfile(t *testing.T) {
	m := testModel(t)

	other := testProfile(t, "AAA Other")
	other.Models["ANTHROPIC_MODEL"] = "opencode-go/glm-5.3"
	other.Models["ANTHROPIC_DEFAULT_OPUS_MODEL"] = "opencode-go/other"
	other.Models["ANTHROPIC_DEFAULT_SONNET_MODEL"] = "opencode-go/other"
	other.Models["ANTHROPIC_DEFAULT_HAIKU_MODEL"] = "opencode-go/other"
	other.Models["CLAUDE_CODE_SUBAGENT_MODEL"] = "opencode-go/other"

	exact := testProfile(t, "ZZZ Exact")
	exact.Models["ANTHROPIC_MODEL"] = "opencode-go/glm-5.3"
	exact.Models["ANTHROPIC_DEFAULT_OPUS_MODEL"] = "opencode-go/glm-5.3"
	exact.Models["ANTHROPIC_DEFAULT_SONNET_MODEL"] = "opencode-go/glm-5.3"
	exact.Models["ANTHROPIC_DEFAULT_HAIKU_MODEL"] = "opencode-go/glm-5.3-flash"
	exact.Models["CLAUDE_CODE_SUBAGENT_MODEL"] = "opencode-go/glm-5.3-flash"

	if err := m.svc.Profiles.Save(other); err != nil {
		t.Fatal(err)
	}
	if err := m.svc.Profiles.Save(exact); err != nil {
		t.Fatal(err)
	}

	got := newModel(m.svc)
	if got.active == nil || got.active.Name != exact.Name {
		t.Fatalf("active profile = %+v, want %q", got.active, exact.Name)
	}
	if got.cursor != 1 {
		t.Fatalf("cursor = %d, want 1 (active profile)", got.cursor)
	}
	if match := got.matchFor(got.profiles[0]); match.Matched != 2 || match.Exact {
		t.Fatalf("other profile match = %+v, want 2/6 and not exact", match)
	}
	if view := got.View(); !strings.Contains(view, "Профиль: "+exact.Name) {
		t.Fatalf("status line does not name the active profile:\n%s", view)
	}
}

func testProfile(t *testing.T, name string) *profile.Profile {
	t.Helper()
	p := profile.New(name, "opencode-go")
	for _, key := range profile.EnvKeys {
		p.Models[key] = "opencode-go/glm-5.3"
	}
	return p
}

func TestPickerScrollsToCursor(t *testing.T) {
	m := testModel(t)
	m.models = nil
	for i := 0; i < 40; i++ {
		id := fmt.Sprintf("model-%02d", i)
		m.models = append(m.models, provider.Model{ID: id, Name: "Model " + id, Type: "chat", Tools: true})
	}

	p := profile.New("Test", "opencode-go")
	for _, key := range profile.EnvKeys {
		p.Models[key] = "opencode-go/model-00"
	}
	m.profiles = []*profile.Profile{p}
	m.active = p
	m.openEditor(p, p.Name)
	m.openPicker("ANTHROPIC_MODEL")

	if visible := m.pickerVisibleItems(); visible >= len(m.pickerFiltered) {
		t.Fatalf("expected fewer visible items than %d, got %d", len(m.pickerFiltered), visible)
	}
	if m.pickerOffset != 0 {
		t.Fatalf("initial offset = %d, want 0", m.pickerOffset)
	}

	m.movePickerCursor(len(m.pickerFiltered) - 1)
	if m.pickerOffset == 0 {
		t.Fatal("offset did not advance after moving cursor to the end")
	}
	view := m.View()
	if !strings.Contains(view, "model-39") {
		t.Fatalf("last model is not rendered:\n%s", view)
	}
	if strings.Contains(view, "model-00") {
		t.Fatalf("first model should be scrolled out of view:\n%s", view)
	}

	m.movePickerCursor(-len(m.pickerFiltered))
	if m.pickerOffset != 0 {
		t.Fatalf("offset = %d after moving to the top, want 0", m.pickerOffset)
	}
	if view := m.View(); !strings.Contains(view, "model-00") {
		t.Fatalf("first model is not rendered after scrolling back:\n%s", view)
	}
}
