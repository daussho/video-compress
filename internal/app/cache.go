package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type cacheEntry struct {
	Size       int64  `json:"size"`
	MtimeNS    int64  `json:"mtime_ns"`
	SettingsID string `json:"settings_id"`
	OutputSize int64  `json:"output_size"`
	Reason     string `json:"reason"`
}

type skipCache struct {
	Version int                   `json:"version"`
	Files   map[string]cacheEntry `json:"files"`
}

func cacheKey(root, source string) (string, error) {
	real, err := filepath.EvalSymlinks(source)
	if err != nil {
		return "", err
	}
	relative, err := filepath.Rel(root, real)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(relative))
	return hex.EncodeToString(sum[:]), nil
}

func readCache(root string) (skipCache, error) {
	data := skipCache{Version: 1, Files: map[string]cacheEntry{}}
	path := filepath.Join(root, ".vcompress-skips.json")
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return data, nil
	}
	if err != nil {
		return data, err
	}
	if !info.Mode().IsRegular() {
		return data, fmt.Errorf("refusing non-regular skip cache")
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(content, &data); err != nil {
		return data, err
	}
	if data.Version != 1 || data.Files == nil {
		return data, fmt.Errorf("unsupported skip cache")
	}
	return data, nil
}

func (a *App) settings() string {
	key := fmt.Sprintf("v2:%s:%s:%dk:%dp:30fps:fast:min20:%s:%s",
		a.Config.Tier.Name, a.Encoder, a.Config.Tier.Kbps, a.Config.Tier.Height, a.Device, os.Getenv("LIBVA_DRIVER_NAME"))
	if a.Config.Fast {
		key += ":speed-priority"
	}
	if a.Config.SegmentDuration > 0 {
		key += ":multi-gpu:" + a.Config.SegmentDuration.String()
	}
	return key
}

func (a *App) cached(path string, info os.FileInfo) bool {
	cache, err := readCache(a.Root)
	if err != nil {
		// Warnings are attached to scan results to avoid concurrent writes.
		return false
	}
	key, err := cacheKey(a.Root, path)
	if err != nil {
		return false
	}
	entry, ok := cache.Files[key]
	return ok && entry.Size == info.Size() && entry.MtimeNS == info.ModTime().UnixNano() &&
		entry.SettingsID == a.settings()
}

// The directory lock and atomic replacement match the legacy Python writer.
func (a *App) saveSkip(ctx context.Context, c Candidate, outputSize int64) error {
	lock, err := lockDirectory(ctx, a.Root)
	if err != nil {
		return err
	}
	defer unlockDirectory(lock)
	info, err := os.Lstat(c.Path)
	if err != nil || !unchanged(c.Info, info) {
		return errors.New("input changed before saving skip record")
	}
	data, err := readCache(a.Root)
	if err != nil {
		return err
	}
	key, err := cacheKey(a.Root, c.Path)
	if err != nil {
		return err
	}
	data.Files[key] = cacheEntry{info.Size(), info.ModTime().UnixNano(), a.settings(), outputSize, "insufficient_savings"}
	temporary, err := os.CreateTemp(a.Root, ".vcompress-skips-")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	defer temporary.Close()
	enc := json.NewEncoder(temporary)
	enc.SetIndent("", "  ")
	if err := enc.Encode(data); err != nil {
		return err
	}
	if err := temporary.Sync(); err != nil {
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), filepath.Join(a.Root, ".vcompress-skips.json"))
}

func unchanged(before, after os.FileInfo) bool {
	return before != nil && after != nil && after.Mode().IsRegular() && os.SameFile(before, after) &&
		before.Size() == after.Size() && before.ModTime().Equal(after.ModTime()) &&
		changeTime(before) == changeTime(after)
}
