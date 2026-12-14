package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const sampleSettings = `{
  "env": {
    "KEEP_ME": "yes",
    "ANTHROPIC_MODEL": "old-main",
    "ANTHROPIC_DEFAULT_OPUS_MODEL": "old-opus",
    "ANTHROPIC_DEFAULT_SONNET_MODEL": "old-sonnet",
    "ANTHROPIC_DEFAULT_HAIKU_MODEL": "old-haiku",
    "CLAUDE_CODE_SUBAGENT_MODEL": "old-subagent"
  },
  "model": "opusplan",
  "custom": {"nested": true}
}
`

func writeSettings(t *testing.T, dir, content string) string {
	t.Helper()
	path := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(path, []byte(content), 0o640); err != nil {
		t.Fatal(err)
	}
	return path
}

func newValues() map[string]string {
	return map[string]string{
		"ANTHROPIC_MODEL":                "new-main",
		"ANTHROPIC_DEFAULT_OPUS_MODEL":   "new-opus",
		"ANTHROPIC_DEFAULT_SONNET_MODEL": "new-sonnet",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "new-haiku",
		"CLAUDE_CODE_SUBAGENT_MODEL":     "new-subagent",
	}
}

func TestApplyPreservesEverythingElse(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, sampleSettings)
	m := New(path)

	res, err := m.Apply(newValues())
	if err != nil {
		t.Fatal(err)
	}
	if res.Backup == "" {
		t.Fatal("expected a backup path")
	}
	if _, err := os.Stat(res.Backup); err != nil {
		t.Fatalf("backup missing: %v", err)
	}
	if len(res.Diff) != 5 {
		t.Fatalf("expected 5 changes, got %d", len(res.Diff))
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	env := doc["env"].(map[string]any)
	if env["KEEP_ME"] != "yes" {
		t.Errorf("KEEP_ME was changed: %v", env["KEEP_ME"])
	}
	if env["ANTHROPIC_MODEL"] != "new-main" {
		t.Errorf("ANTHROPIC_MODEL = %v", env["ANTHROPIC_MODEL"])
	}
	if doc["model"] != "opusplan" {
		t.Errorf("top-level model changed: %v", doc["model"])
	}
	if _, ok := doc["custom"]; !ok {
		t.Error("custom key was removed")
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o640 {
		t.Errorf("mode = %o, want 640", info.Mode().Perm())
	}
}

func TestApplyRefusesInvalidJSON(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, "{not json")
	if _, err := New(path).Apply(newValues()); err == nil {
		t.Fatal("expected an error")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "{not json" {
		t.Fatal("file must not be modified")
	}
}

func TestApplyRefusesNonObjectEnv(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"env": "oops"}`)
	if _, err := New(path).Apply(newValues()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestApplyCreatesEnv(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"theme": "dark"}`)
	if _, err := New(path).Apply(newValues()); err != nil {
		t.Fatal(err)
	}
	env, err := New(path).Env()
	if err != nil {
		t.Fatal(err)
	}
	if env["ANTHROPIC_MODEL"] != "new-main" {
		t.Fatalf("env not created: %#v", env)
	}
}

func TestUndo(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, sampleSettings)
	m := New(path)
	if _, err := m.Apply(newValues()); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Undo(); err != nil {
		t.Fatal(err)
	}
	env, err := m.Env()
	if err != nil {
		t.Fatal(err)
	}
	if env["ANTHROPIC_MODEL"] != "old-main" {
		t.Fatalf("undo failed: %v", env["ANTHROPIC_MODEL"])
	}
}

func TestCurrent(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, sampleSettings)
	current, err := New(path).Current()
	if err != nil {
		t.Fatal(err)
	}
	if current["ANTHROPIC_MODEL"] != "old-main" {
		t.Fatalf("unexpected current: %#v", current)
	}
}

func TestApplyWritesEndpointAndClearsAPIKey(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"env":{
		"ANTHROPIC_API_KEY":"stale",
		"ANTHROPIC_AUTH_TOKEN":"old-token",
		"ANTHROPIC_BASE_URL":"https://old.example.com"
	}}`)
	m := New(path)

	res, err := m.Apply(map[string]string{
		"ANTHROPIC_BASE_URL":   "https://new.example.com/anthropic/",
		"ANTHROPIC_AUTH_TOKEN": "new-token",
		"ANTHROPIC_API_KEY":    "",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Diff) != 3 {
		t.Fatalf("got %d changes, want 3: %+v", len(res.Diff), res.Diff)
	}
	for _, c := range res.Diff {
		if (c.Key == "ANTHROPIC_AUTH_TOKEN" || c.Key == "ANTHROPIC_API_KEY") && !c.Sensitive {
			t.Errorf("%s change must be marked sensitive", c.Key)
		}
	}

	env, err := New(path).Env()
	if err != nil {
		t.Fatal(err)
	}
	if env["ANTHROPIC_BASE_URL"] != "https://new.example.com/anthropic/" {
		t.Errorf("base URL = %q", env["ANTHROPIC_BASE_URL"])
	}
	if env["ANTHROPIC_AUTH_TOKEN"] != "new-token" {
		t.Errorf("auth token = %q", env["ANTHROPIC_AUTH_TOKEN"])
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Error("ANTHROPIC_API_KEY should be removed")
	}
}

func TestApplySkipsUnsetKeys(t *testing.T) {
	dir := t.TempDir()
	path := writeSettings(t, dir, `{"env":{"ANTHROPIC_MODEL":"keep"}}`)
	if _, err := New(path).Apply(map[string]string{"ANTHROPIC_BASE_URL": "https://x.example.com"}); err != nil {
		t.Fatal(err)
	}
	env, err := New(path).Env()
	if err != nil {
		t.Fatal(err)
	}
	if env["ANTHROPIC_MODEL"] != "keep" {
		t.Errorf("unmanaged key changed: %#v", env)
	}
}
