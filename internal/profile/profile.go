package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

const (
	BaseURLKey   = "ANTHROPIC_BASE_URL"
	AuthTokenKey = "ANTHROPIC_AUTH_TOKEN"
	APIKey       = "ANTHROPIC_API_KEY"
)

// EnvKeys are the five Claude Code model environment variables managed by the app.
var EnvKeys = []string{
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"CLAUDE_CODE_SUBAGENT_MODEL",
}

// SettingsKeys are all settings.json env keys the app may write, in a stable
// order for diffs.
var SettingsKeys = []string{
	BaseURLKey,
	AuthTokenKey,
	APIKey,
	"ANTHROPIC_MODEL",
	"ANTHROPIC_DEFAULT_OPUS_MODEL",
	"ANTHROPIC_DEFAULT_SONNET_MODEL",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL",
	"CLAUDE_CODE_SUBAGENT_MODEL",
}

var EnvLabels = map[string]string{
	"ANTHROPIC_MODEL":                "Main model",
	"ANTHROPIC_DEFAULT_OPUS_MODEL":   "Opus fallback",
	"ANTHROPIC_DEFAULT_SONNET_MODEL": "Sonnet fallback",
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":  "Haiku fallback",
	"CLAUDE_CODE_SUBAGENT_MODEL":     "Subagent model",
}

// Profile is a portable named set of model values. It must never contain
// secrets or machine-specific paths.
type Profile struct {
	Version  int               `json:"version"`
	Name     string            `json:"name"`
	Provider string            `json:"provider"`
	BaseURL  string            `json:"baseUrl,omitempty"`
	Models   map[string]string `json:"models"`
}

func New(name, providerID string) *Profile {
	return &Profile{
		Version:  1,
		Name:     name,
		Provider: providerID,
		Models:   make(map[string]string, len(EnvKeys)),
	}
}

// Validate checks the parts required to apply a profile.
func (p *Profile) Validate() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("profile name is empty")
	}
	if strings.TrimSpace(p.Provider) == "" {
		return errors.New("profile provider is empty")
	}
	if base := strings.TrimSpace(p.BaseURL); base != "" {
		u, err := url.Parse(base)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("profile base URL %q is not a valid http(s) URL", base)
		}
	}
	for _, key := range EnvKeys {
		if strings.TrimSpace(p.Models[key]) == "" {
			return fmt.Errorf("%s is not set", key)
		}
	}
	return nil
}

// MissingKeys returns the managed keys that have no value.
func (p *Profile) MissingKeys() []string {
	var missing []string
	for _, key := range EnvKeys {
		if strings.TrimSpace(p.Models[key]) == "" {
			missing = append(missing, key)
		}
	}
	return missing
}

// Clone returns a deep copy.
func (p *Profile) Clone() *Profile {
	cp := *p
	cp.Models = make(map[string]string, len(p.Models))
	for k, v := range p.Models {
		cp.Models[k] = v
	}
	return &cp
}

// Dir manages profile files in one directory.
type Dir struct {
	Path string
}

func NewDir(path string) *Dir { return &Dir{Path: path} }

// List reads all profile files. Invalid files are skipped and reported as
// warnings so one broken sync file does not hide the rest.
func (d *Dir) List() ([]*Profile, []string, error) {
	entries, err := os.ReadDir(d.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("read profiles dir %s: %w", d.Path, err)
	}

	var profiles []*Profile
	var warnings []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".json") {
			continue
		}
		// Sync clients often create conflict copies; ignore them explicitly.
		lower := strings.ToLower(name)
		if strings.Contains(lower, "conflicted copy") || strings.Contains(lower, "~") {
			continue
		}

		path := filepath.Join(d.Path, name)
		data, err := os.ReadFile(path)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		var p Profile
		if err := json.Unmarshal(data, &p); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: invalid JSON", name))
			continue
		}
		if err := p.Validate(); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v", name, err))
			continue
		}
		profiles = append(profiles, &p)
	}

	sort.SliceStable(profiles, func(i, j int) bool {
		return strings.ToLower(profiles[i].Name) < strings.ToLower(profiles[j].Name)
	})
	return profiles, warnings, nil
}

// Find returns a profile by display name or file slug.
func (d *Dir) Find(name string) (*Profile, error) {
	profiles, _, err := d.List()
	if err != nil {
		return nil, err
	}
	for _, p := range profiles {
		if strings.EqualFold(p.Name, name) || strings.EqualFold(Slugify(p.Name), name) {
			return p, nil
		}
	}
	return nil, fmt.Errorf("profile %q not found", name)
}

// Save writes a profile atomically.
func (d *Dir) Save(p *Profile) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(d.Path, 0o755); err != nil {
		return fmt.Errorf("create profiles dir: %w", err)
	}

	if p.Version == 0 {
		p.Version = 1
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	path := d.PathFor(p.Name)
	tmp, err := os.CreateTemp(d.Path, ".profile-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o644); err != nil {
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

// Delete removes a profile by display name or slug.
func (d *Dir) Delete(name string) error {
	p, err := d.Find(name)
	if err != nil {
		return err
	}
	path := d.PathFor(p.Name)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// PathFor returns the JSON file path for a profile name.
func (d *Dir) PathFor(name string) string {
	return filepath.Join(d.Path, Slugify(name)+".json")
}

// Slugify makes a safe, stable file name from a display name.
func Slugify(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		default:
			if !lastDash && b.Len() > 0 {
				b.WriteByte('-')
				lastDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "profile"
	}
	return slug
}
