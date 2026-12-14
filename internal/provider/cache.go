package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"aiprofileswitcher/internal/config"
)

// CacheEntry is the on-disk model catalog cache.
type CacheEntry struct {
	FetchedAt time.Time `json:"fetchedAt"`
	Models    []Model   `json:"models"`
}

func cachePath(providerID string) string {
	return filepath.Join(config.CacheDir(), "models", providerID+".json")
}

// LoadCache reads the cached catalog for a provider.
func LoadCache(providerID string) (*CacheEntry, error) {
	data, err := os.ReadFile(cachePath(providerID))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var entry CacheEntry
	if err := json.Unmarshal(data, &entry); err != nil {
		return nil, fmt.Errorf("parse model cache: %w", err)
	}
	return &entry, nil
}

// SaveCache writes the catalog cache atomically.
func SaveCache(providerID string, models []Model) error {
	entry := CacheEntry{FetchedAt: time.Now().UTC(), Models: models}
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	path := cachePath(providerID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return writeCacheAtomic(path, data)
}

// GetModels returns models from the cache when it is fresh enough, otherwise
// from the API. The boolean result reports whether the cache was used.
func GetModels(ctx context.Context, p Provider, ttl time.Duration, refresh bool) ([]Model, bool, error) {
	if !refresh {
		entry, err := LoadCache(p.ID())
		if err == nil && entry != nil {
			age := time.Since(entry.FetchedAt)
			if ttl <= 0 || age <= ttl {
				return entry.Models, true, nil
			}
		}
	}

	models, err := p.ListModels(ctx)
	if err != nil {
		// If the network is down, a stale cache is better than nothing.
		if entry, cacheErr := LoadCache(p.ID()); cacheErr == nil && entry != nil {
			return entry.Models, true, err
		}
		return nil, false, err
	}
	_ = SaveCache(p.ID(), models)
	return models, false, nil
}

func writeCacheAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".models-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if err := tmp.Chmod(0o600); err != nil {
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
