package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"aiprofileswitcher/internal/profile"
)

// Manager patches a Claude Code settings.json file.
type Manager struct {
	Path string
}

func New(path string) *Manager { return &Manager{Path: path} }

func isSensitiveKey(key string) bool {
	return key == profile.AuthTokenKey || key == profile.APIKey
}

// Change is one environment variable difference.
type Change struct {
	Key       string
	Old       string
	New       string
	Sensitive bool
}

// Result describes an applied update.
type Result struct {
	Backup string
	Diff   []Change
}

// Env returns the current env object as strings.
func (m *Manager) Env() (map[string]string, error) {
	raw, err := os.ReadFile(m.Path)
	if err != nil {
		return nil, fmt.Errorf("read settings %s: %w", m.Path, err)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("settings %s is not valid JSON", m.Path)
	}

	out := map[string]string{}
	env := gjson.GetBytes(raw, "env")
	if !env.Exists() {
		return out, nil
	}
	if !env.IsObject() {
		return nil, fmt.Errorf("settings %s: env is not a JSON object", m.Path)
	}
	env.ForEach(func(key, value gjson.Result) bool {
		out[key.String()] = value.String()
		return true
	})
	return out, nil
}

// Current returns the managed values, including the base URL.
func (m *Manager) Current() (map[string]string, error) {
	env, err := m.Env()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(profile.EnvKeys)+1)
	for _, key := range profile.EnvKeys {
		out[key] = env[key]
	}
	out[profile.BaseURLKey] = env[profile.BaseURLKey]
	return out, nil
}

// Apply updates only the managed env keys, preserving everything else.
func (m *Manager) Apply(values map[string]string) (Result, error) {
	unlock, err := lockFile(m.Path + ".lock")
	if err != nil {
		return Result{}, fmt.Errorf("lock settings: %w", err)
	}
	defer unlock()

	raw, err := os.ReadFile(m.Path)
	if err != nil {
		return Result{}, fmt.Errorf("read settings %s: %w", m.Path, err)
	}
	if !json.Valid(raw) {
		return Result{}, fmt.Errorf("settings %s is not valid JSON; refusing to write", m.Path)
	}

	env := gjson.GetBytes(raw, "env")
	if env.Exists() && !env.IsObject() {
		return Result{}, fmt.Errorf("settings %s: env is not a JSON object; refusing to write", m.Path)
	}

	oldEnv := map[string]string{}
	env.ForEach(func(key, value gjson.Result) bool {
		oldEnv[key.String()] = value.String()
		return true
	})

	var diff []Change
	patched := raw
	for _, key := range profile.SettingsKeys {
		value, ok := values[key]
		if !ok {
			continue
		}
		old, hadOld := oldEnv[key]
		if value == "" {
			if !hadOld {
				continue
			}
			diff = append(diff, Change{Key: key, Old: old, Sensitive: isSensitiveKey(key)})
			patched, err = sjson.DeleteBytes(patched, "env."+key)
			if err != nil {
				return Result{}, fmt.Errorf("delete env.%s: %w", key, err)
			}
			continue
		}
		if old != value {
			diff = append(diff, Change{Key: key, Old: old, New: value, Sensitive: isSensitiveKey(key)})
		}
		patched, err = sjson.SetBytes(patched, "env."+key, value)
		if err != nil {
			return Result{}, fmt.Errorf("set env.%s: %w", key, err)
		}
	}

	if !json.Valid(patched) {
		return Result{}, errors.New("internal error: patched settings is not valid JSON")
	}
	if len(patched) > 0 && patched[len(patched)-1] != '\n' {
		patched = append(patched, '\n')
	}

	backup, err := m.backup(raw)
	if err != nil {
		return Result{}, fmt.Errorf("backup settings: %w", err)
	}

	info, err := os.Stat(m.Path)
	mode := os.FileMode(0o600)
	if err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeAtomic(m.Path, patched, mode); err != nil {
		return Result{}, fmt.Errorf("write settings: %w", err)
	}

	return Result{Backup: backup, Diff: diff}, nil
}

// Backup creates a manual backup of the current settings file.
func (m *Manager) Backup() (string, error) {
	raw, err := os.ReadFile(m.Path)
	if err != nil {
		return "", err
	}
	if !json.Valid(raw) {
		return "", fmt.Errorf("settings %s is not valid JSON", m.Path)
	}
	return m.backup(raw)
}

// Undo restores the newest backup.
func (m *Manager) Undo() (string, error) {
	unlock, err := lockFile(m.Path + ".lock")
	if err != nil {
		return "", err
	}
	defer unlock()

	backups, err := m.backups()
	if err != nil {
		return "", err
	}
	if len(backups) == 0 {
		return "", errors.New("no settings backups found")
	}

	latest := backups[len(backups)-1]
	raw, err := os.ReadFile(latest)
	if err != nil {
		return "", err
	}
	if !json.Valid(raw) {
		return "", fmt.Errorf("backup %s is not valid JSON", latest)
	}

	mode := os.FileMode(0o600)
	if info, err := os.Stat(m.Path); err == nil {
		mode = info.Mode().Perm()
	}
	if err := writeAtomic(m.Path, raw, mode); err != nil {
		return "", err
	}
	return latest, nil
}

// BackupDir is where settings backups are stored.
func (m *Manager) BackupDir() string {
	return filepath.Join(filepath.Dir(m.Path), "backups")
}

func (m *Manager) backup(raw []byte) (string, error) {
	dir := m.BackupDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := fmt.Sprintf("settings.%d.json", time.Now().UnixNano())
	path := filepath.Join(dir, name)
	if err := writeAtomic(path, raw, 0o600); err != nil {
		return "", err
	}
	_ = m.pruneBackups(20)
	return path, nil
}

func (m *Manager) backups() ([]string, error) {
	entries, err := os.ReadDir(m.BackupDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.HasPrefix(name, "settings.") || !strings.HasSuffix(name, ".json") {
			continue
		}
		paths = append(paths, filepath.Join(m.BackupDir(), name))
	}
	// Names are settings.<unixnano>.json, so lexical order is chronological.
	sort.Strings(paths)
	return paths, nil
}

func (m *Manager) pruneBackups(keep int) error {
	backups, err := m.backups()
	if err != nil {
		return err
	}
	for len(backups) > keep {
		if err := os.Remove(backups[0]); err != nil {
			return err
		}
		backups = backups[1:]
	}
	return nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".settings-*.tmp")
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
