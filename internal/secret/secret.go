package secret

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"

	"aiprofileswitcher/internal/config"
)

const Service = "aiprofileswitcher"

// Source says where a token was found.
type Source string

const (
	SourceEnv     Source = "env"
	SourceKeyring Source = "keyring"
	SourceFile    Source = "file"
	SourceNone    Source = "none"
)

func (s Source) String() string { return string(s) }

// Store resolves and persists provider tokens. Keyring is preferred; a
// 0600 file is used when no keyring service is available.
type Store struct {
	fallbackPath string
}

func New() *Store {
	return &Store{fallbackPath: config.CredentialsPath()}
}

// Get returns the token and the source it came from. Extra envNames are
// checked before the generic provider-specific variable.
func (s *Store) Get(providerID string, envNames ...string) (string, Source, error) {
	if v := tokenFromEnv(providerID, envNames...); v != "" {
		return v, SourceEnv, nil
	}

	if v, err := keyring.Get(Service, providerID); err == nil && v != "" {
		return v, SourceKeyring, nil
	} else if err != nil && !errors.Is(err, keyring.ErrNotFound) {
		// Keyring is unavailable (headless box, no Secret Service).
		// Fall through to the file.
	}

	v, err := s.readFileToken(providerID)
	if err != nil {
		return "", SourceNone, err
	}
	if v != "" {
		return v, SourceFile, nil
	}
	return "", SourceNone, nil
}

// Set stores a token. It tries the keyring first and falls back to a 0600 file.
func (s *Store) Set(providerID, token string) (Source, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return SourceNone, errors.New("token is empty")
	}

	if err := keyring.Set(Service, providerID, token); err == nil {
		return SourceKeyring, nil
	}

	if err := s.writeFileToken(providerID, token); err != nil {
		return SourceNone, fmt.Errorf("keyring unavailable and file fallback failed: %w", err)
	}
	return SourceFile, nil
}

// Delete removes a token from both the keyring and the fallback file.
func (s *Store) Delete(providerID string) error {
	_ = keyring.Delete(Service, providerID)

	m, err := s.readFile()
	if err != nil {
		return err
	}
	if _, ok := m[providerID]; ok {
		delete(m, providerID)
		if err := s.writeFile(m); err != nil {
			return err
		}
	}
	return nil
}

// Mask hides most of a token for display.
func Mask(token string) string {
	if token == "" {
		return ""
	}
	if len(token) <= 8 {
		return "••••"
	}
	return token[:4] + "…" + token[len(token)-4:]
}

func tokenFromEnv(providerID string, envNames ...string) string {
	names := make([]string, 0, len(envNames)+2)
	names = append(names, "AIPROFILESWITCHER_TOKEN_"+envSuffix(providerID))
	for _, name := range envNames {
		if name = strings.TrimSpace(name); name != "" {
			names = append(names, name)
		}
	}
	// Legacy default used before multiple providers were supported.
	if strings.HasPrefix(providerID, "opencode") {
		names = append(names, "OPENCODE_API_KEY")
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

func envSuffix(id string) string {
	id = strings.ToUpper(id)
	var b strings.Builder
	for _, r := range id {
		switch {
		case r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func (s *Store) readFile() (map[string]string, error) {
	data, err := os.ReadFile(s.fallbackPath)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var m map[string]string
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse credentials %s: %w", s.fallbackPath, err)
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

func (s *Store) readFileToken(providerID string) (string, error) {
	m, err := s.readFile()
	if err != nil {
		return "", err
	}
	return m[providerID], nil
}

func (s *Store) writeFileToken(providerID, token string) error {
	m, err := s.readFile()
	if err != nil {
		// Do not lose an unreadable file: overwrite only if it does not exist.
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		m = map[string]string{}
	}
	m[providerID] = token
	return s.writeFile(m)
}

func (s *Store) writeFile(m map[string]string) error {
	if err := os.MkdirAll(filepath.Dir(s.fallbackPath), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeAtomic(s.fallbackPath, data, 0o600)
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".credentials-*.tmp")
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
