package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"aiprofileswitcher/internal/claude"
	"aiprofileswitcher/internal/config"
	"aiprofileswitcher/internal/profile"
	"aiprofileswitcher/internal/provider"
	"aiprofileswitcher/internal/secret"
)

// Service ties config, profiles, secrets and settings together.
type Service struct {
	Cfg         *config.Config
	Profiles    *profile.Dir
	Settings    *claude.Manager
	Secrets     *secret.Store
	ProviderID  string
	Provider    provider.Provider
	ProviderCfg config.Provider
	Token       string
	TokenSource secret.Source
}

// New builds a service for the configured default provider.
func New(cfg *config.Config) (*Service, error) {
	s := &Service{
		Cfg:        cfg,
		Profiles:   profile.NewDir(cfg.ProfilesDir),
		Settings:   claude.New(cfg.SettingsPath),
		Secrets:    secret.New(),
		ProviderID: cfg.DefaultProvider,
	}
	if err := s.ReloadProvider(); err != nil {
		return nil, err
	}
	return s, nil
}

// Reconfigure rebuilds path-dependent components after the config changed.
func (s *Service) Reconfigure() error {
	s.Profiles = profile.NewDir(s.Cfg.ProfilesDir)
	s.Settings = claude.New(s.Cfg.SettingsPath)
	return s.ReloadProvider()
}

// SetProvider switches the default provider used by the TUI and CLI.
func (s *Service) SetProvider(id string) error {
	if _, ok := s.Cfg.Provider(id); !ok {
		return fmt.Errorf("provider %q is not configured", id)
	}
	s.ProviderID = id
	return s.ReloadProvider()
}

// ProviderIDs returns configured provider ids.
func (s *Service) ProviderIDs() []string {
	return s.Cfg.ProviderIDs()
}

// ProviderLabel returns a human-readable provider label.
func (s *Service) ProviderLabel(id string) string {
	if p, ok := s.Cfg.Provider(id); ok && p.Label != "" {
		return p.Label
	}
	return id
}

// ProviderNeedsToken reports whether a provider requires credentials.
func (s *Service) ProviderNeedsToken(id string) bool {
	pcfg, ok := s.Cfg.Provider(id)
	if !ok {
		return true
	}
	required, _ := s.providerAuth(pcfg, pcfg.BaseURL)
	return required
}

// providerAuth resolves token rules for an endpoint. Ollama needs a real key
// only for remote servers; a local server needs just the "ollama" placeholder.
func (s *Service) providerAuth(pcfg config.Provider, baseURL string) (required bool, placeholder string) {
	if strings.EqualFold(pcfg.Kind, "ollama") {
		if config.IsLocalBaseURL(baseURL) {
			return false, "ollama"
		}
		return true, ""
	}
	return pcfg.RequiresToken(), pcfg.DefaultToken
}

// ProviderBaseURL returns the configured default endpoint for a provider.
func (s *Service) ProviderBaseURL(id string) string {
	if p, ok := s.Cfg.Provider(id); ok {
		return p.BaseURL
	}
	return ""
}

// TokenFor returns the token stored for a provider.
func (s *Service) TokenFor(providerID string) (string, secret.Source, error) {
	pcfg, ok := s.Cfg.Provider(providerID)
	if !ok {
		return "", secret.SourceNone, fmt.Errorf("provider %q is not configured", providerID)
	}
	return s.Secrets.Get(providerID, pcfg.TokenEnv)
}

func (s *Service) newClient(providerID, token string) (provider.Provider, error) {
	pcfg, ok := s.Cfg.Provider(providerID)
	if !ok {
		return nil, fmt.Errorf("provider %q is not configured", providerID)
	}
	switch strings.ToLower(pcfg.Kind) {
	case "openai":
		return provider.NewOpenAI(providerID, pcfg.CatalogURL, pcfg.ModelPrefix, token), nil
	case "ollama":
		return provider.NewOllama(providerID, pcfg.CatalogURL, pcfg.ModelPrefix, token), nil
	default:
		return provider.NewOpenCode(providerID, pcfg.CatalogURL, pcfg.ModelPrefix, token), nil
	}
}

// ReloadProvider re-reads the provider config and token.
func (s *Service) ReloadProvider() error {
	pcfg, ok := s.Cfg.Provider(s.ProviderID)
	if !ok {
		return fmt.Errorf("provider %q is not configured", s.ProviderID)
	}
	token, source, err := s.TokenFor(s.ProviderID)
	if err != nil {
		return err
	}
	client, err := s.newClient(s.ProviderID, token)
	if err != nil {
		return err
	}
	s.ProviderCfg = pcfg
	s.Token = token
	s.TokenSource = source
	s.Provider = client
	return nil
}

// SetTokenFor stores a token for a specific provider.
func (s *Service) SetTokenFor(providerID, token string) (secret.Source, error) {
	if _, ok := s.Cfg.Provider(providerID); !ok {
		return secret.SourceNone, fmt.Errorf("provider %q is not configured", providerID)
	}
	source, err := s.Secrets.Set(providerID, token)
	if err != nil {
		return secret.SourceNone, err
	}
	if providerID == s.ProviderID {
		if err := s.ReloadProvider(); err != nil {
			return source, err
		}
	}
	return source, nil
}

// ClearTokenFor removes a token for a specific provider.
func (s *Service) ClearTokenFor(providerID string) error {
	if err := s.Secrets.Delete(providerID); err != nil {
		return err
	}
	if providerID == s.ProviderID {
		return s.ReloadProvider()
	}
	return nil
}

// SetToken stores a token for the current provider and rebuilds the client.
func (s *Service) SetToken(token string) (secret.Source, error) {
	return s.SetTokenFor(s.ProviderID, token)
}

// ClearToken removes the current provider token and rebuilds the client.
func (s *Service) ClearToken() error {
	return s.ClearTokenFor(s.ProviderID)
}

// ModelsFor returns the catalog for a provider, using the cache when possible.
func (s *Service) ModelsFor(ctx context.Context, providerID string, refresh bool) ([]provider.Model, bool, error) {
	pcfg, ok := s.Cfg.Provider(providerID)
	if !ok {
		return nil, false, fmt.Errorf("provider %q is not configured", providerID)
	}
	token, _, err := s.TokenFor(providerID)
	if err != nil {
		return nil, false, err
	}
	required, _ := s.providerAuth(pcfg, pcfg.BaseURL)
	if required && token == "" {
		return nil, false, provider.ErrNoToken
	}
	client, err := s.newClient(providerID, token)
	if err != nil {
		return nil, false, err
	}
	ttl, err := time.ParseDuration(s.Cfg.ModelsCacheTTL)
	if err != nil {
		ttl = time.Hour
	}
	return provider.GetModels(ctx, client, ttl, refresh)
}

// Models returns the current provider catalog, using a cache when possible.
func (s *Service) Models(ctx context.Context, refresh bool) ([]provider.Model, bool, error) {
	return s.ModelsFor(ctx, s.ProviderID, refresh)
}

// ListProfiles returns profiles and non-fatal warnings.
func (s *Service) ListProfiles() ([]*profile.Profile, []string, error) {
	return s.Profiles.List()
}

// FindProfile finds a profile by name or slug.
func (s *Service) FindProfile(name string) (*profile.Profile, error) {
	return s.Profiles.Find(name)
}

// Apply applies a profile by name.
func (s *Service) Apply(name string) (*profile.Profile, claude.Result, error) {
	p, err := s.Profiles.Find(name)
	if err != nil {
		return nil, claude.Result{}, err
	}
	res, err := s.ApplyProfile(p)
	if err != nil {
		return nil, claude.Result{}, err
	}
	return p, res, nil
}

// PlanProfile resolves the full set of env values a profile will write,
// including its base URL and provider token.
func (s *Service) PlanProfile(p *profile.Profile) (map[string]string, error) {
	if p == nil {
		return nil, errors.New("profile is nil")
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	pcfg, ok := s.Cfg.Provider(p.Provider)
	if !ok {
		return nil, fmt.Errorf("provider %q is not configured", p.Provider)
	}
	baseURL := strings.TrimSpace(p.BaseURL)
	if baseURL == "" {
		baseURL = strings.TrimSpace(pcfg.BaseURL)
	}
	if baseURL == "" {
		return nil, fmt.Errorf("provider %q has no base URL", p.Provider)
	}

	values := make(map[string]string, len(profile.EnvKeys)+3)
	for _, key := range profile.EnvKeys {
		values[key] = p.Models[key]
	}
	values[profile.BaseURLKey] = baseURL
	// A stale x-api-key must not override the provider auth token.
	values[profile.APIKey] = ""

	required, placeholder := s.providerAuth(pcfg, baseURL)
	if placeholder != "" {
		values[profile.AuthTokenKey] = placeholder
		return values, nil
	}
	token, _, err := s.TokenFor(p.Provider)
	if err != nil {
		return nil, err
	}
	if required && token == "" {
		return nil, fmt.Errorf("no token for provider %q (run: aps token set --provider %s)", p.Provider, p.Provider)
	}
	if token != "" {
		values[profile.AuthTokenKey] = token
	} else if !required {
		// A local provider needs no credential; drop a stale one.
		values[profile.AuthTokenKey] = ""
	}
	return values, nil
}

// DiffProfile returns the settings changes a profile would make.
func (s *Service) DiffProfile(p *profile.Profile) ([]claude.Change, error) {
	values, err := s.PlanProfile(p)
	if err != nil {
		return nil, err
	}
	env, err := s.Settings.Env()
	if err != nil {
		return nil, err
	}
	var diff []claude.Change
	for _, key := range profile.SettingsKeys {
		value, ok := values[key]
		if !ok {
			continue
		}
		old := env[key]
		if old != value {
			diff = append(diff, claude.Change{
				Key:       key,
				Old:       old,
				New:       value,
				Sensitive: key == profile.AuthTokenKey || key == profile.APIKey,
			})
		}
	}
	return diff, nil
}

// ApplyProfile applies an already loaded profile.
func (s *Service) ApplyProfile(p *profile.Profile) (claude.Result, error) {
	values, err := s.PlanProfile(p)
	if err != nil {
		return claude.Result{}, err
	}
	return s.Settings.Apply(values)
}

// Current returns the five managed values from settings.
func (s *Service) Current() (map[string]string, error) {
	return s.Settings.Current()
}

// ProfileMatch reports how many of the managed keys in a profile match the
// current settings.json values.
type ProfileMatch struct {
	Profile *profile.Profile
	Matched int
	Total   int
	Exact   bool
}

// MatchProfiles compares every profile with the current settings. A key counts
// as a match only when both values are set and equal, so incomplete profiles
// are never reported as active.
func (s *Service) MatchProfiles(profiles []*profile.Profile) ([]ProfileMatch, error) {
	current, err := s.Current()
	if err != nil {
		return nil, err
	}
	matches := make([]ProfileMatch, 0, len(profiles))
	for _, p := range profiles {
		matched := 0
		total := len(profile.EnvKeys)
		for _, key := range profile.EnvKeys {
			value := strings.TrimSpace(p.Models[key])
			if value != "" && current[key] == value {
				matched++
			}
		}
		baseURL := strings.TrimSpace(p.BaseURL)
		if baseURL == "" {
			if pcfg, ok := s.Cfg.Provider(p.Provider); ok {
				baseURL = strings.TrimSpace(pcfg.BaseURL)
			}
		}
		if baseURL != "" {
			total++
			if config.SameBaseURL(current[profile.BaseURLKey], baseURL) {
				matched++
			}
		}
		matches = append(matches, ProfileMatch{
			Profile: p,
			Matched: matched,
			Total:   total,
			Exact:   matched == total,
		})
	}
	return matches, nil
}

// ActiveProfile reports which profile exactly matches the current settings.
func (s *Service) ActiveProfile(profiles []*profile.Profile) (*profile.Profile, bool) {
	matches, err := s.MatchProfiles(profiles)
	if err != nil {
		return nil, false
	}
	for _, match := range matches {
		if match.Exact {
			return match.Profile, true
		}
	}
	return nil, false
}

// SaveProfile writes a profile and removes the old file if it was renamed.
func (s *Service) SaveProfile(p *profile.Profile, originalName string) error {
	if err := s.Profiles.Save(p); err != nil {
		return err
	}
	if originalName != "" && !sameName(originalName, p.Name) {
		_ = s.Profiles.Delete(originalName)
	}
	return nil
}

func sameName(a, b string) bool {
	return profile.Slugify(a) == profile.Slugify(b)
}
