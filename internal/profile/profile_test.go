package profile

import (
	"os"
	"path/filepath"
	"testing"
)

func validProfile(name string) *Profile {
	p := New(name, "opencode-go")
	for _, key := range EnvKeys {
		p.Models[key] = "opencode-go/test-model"
	}
	return p
}

func TestSlugify(t *testing.T) {
	tests := map[string]string{
		"DeepSeek":         "deepseek",
		"  My Profile  ":   "my-profile",
		"Кириллица":        "кириллица",
		"a/b\\c":           "a-b-c",
		"":                 "profile",
		"---":              "profile",
		"Opus Plan (main)": "opus-plan-main",
	}
	for input, want := range tests {
		if got := Slugify(input); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSaveListFindDelete(t *testing.T) {
	dir := NewDir(t.TempDir())
	p := validProfile("DeepSeek")
	if err := dir.Save(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir.PathFor("DeepSeek")); err != nil {
		t.Fatal(err)
	}

	profiles, warnings, err := dir.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("unexpected warnings: %v", warnings)
	}
	if len(profiles) != 1 || profiles[0].Name != "DeepSeek" {
		t.Fatalf("unexpected profiles: %#v", profiles)
	}

	found, err := dir.Find("deepseek")
	if err != nil {
		t.Fatal(err)
	}
	if found.Name != "DeepSeek" {
		t.Fatalf("found %q", found.Name)
	}

	if err := dir.Delete("DeepSeek"); err != nil {
		t.Fatal(err)
	}
	profiles, _, err = dir.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 0 {
		t.Fatalf("profile was not deleted: %#v", profiles)
	}
}

func TestListSkipsBrokenFiles(t *testing.T) {
	dir := NewDir(t.TempDir())
	if err := dir.Save(validProfile("Good")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir.Path, "broken.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir.Path, "dropbox (conflicted copy).json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	profiles, warnings, err := dir.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 1 {
		t.Fatalf("expected 1 profile, got %d", len(profiles))
	}
	if len(warnings) != 1 {
		t.Fatalf("expected 1 warning, got %v", warnings)
	}
}

func TestValidate(t *testing.T) {
	p := New("x", "opencode-go")
	if err := p.Validate(); err == nil {
		t.Fatal("expected validation error for empty models")
	}
	p.Models["ANTHROPIC_MODEL"] = "m"
	if missing := p.MissingKeys(); len(missing) != len(EnvKeys)-1 {
		t.Fatalf("unexpected missing keys: %v", missing)
	}
}
