package watcher

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	configaccess "github.com/router-for-me/CLIProxyAPI/v8/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func waitForAPIKeysFileReload(t *testing.T, updates <-chan struct{}) {
	t.Helper()
	select {
	case <-updates:
	case <-time.After(4 * time.Second):
		t.Fatal("timed out waiting for client API keys file reload")
	}
}

func TestAPIKeysFileWatchReloadsOnAtomicReplacementAndRemoval(t *testing.T) {
	tmpDir := t.TempDir()
	authDir := filepath.Join(tmpDir, "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("port: 8600\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	keysPath := filepath.Join(tmpDir, "external", "client-api-keys.json")
	updates := make(chan struct{}, 16)
	w, err := NewWatcher(configPath, authDir, func(*config.Config) {
		updates <- struct{}{}
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Port:    8600,
		AuthDir: authDir,
		SDKConfig: config.SDKConfig{
			APIKeysFile: keysPath,
		},
	}
	w.SetConfig(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		if errStop := w.Stop(); errStop != nil {
			t.Errorf("Stop failed: %v", errStop)
		}
	}()
	if errStart := w.Start(ctx); errStart != nil {
		t.Fatal(errStart)
	}
	waitForAPIKeysFileReload(t, updates)

	if _, errStat := os.Stat(filepath.Dir(keysPath)); errStat != nil {
		t.Fatalf("expected key-store directory to be created: %v", errStat)
	}
	watchingKeyDir := false
	for _, watched := range w.watcher.WatchList() {
		if w.sameNormalizedAuthPath(watched, filepath.Dir(keysPath)) {
			watchingKeyDir = true
			break
		}
	}
	if !watchingKeyDir {
		t.Fatalf("expected key-store directory %s to be watched; watches: %v", filepath.Dir(keysPath), w.watcher.WatchList())
	}

	if errWrite := configaccess.WriteAPIKeysFile(keysPath, []string{"first-key"}); errWrite != nil {
		t.Fatal(errWrite)
	}
	waitForAPIKeysFileReload(t, updates)

	if errWrite := configaccess.WriteAPIKeysFile(keysPath, []string{"second-key"}); errWrite != nil {
		t.Fatal(errWrite)
	}
	waitForAPIKeysFileReload(t, updates)

	if errRemove := os.Remove(keysPath); errRemove != nil {
		t.Fatal(errRemove)
	}
	waitForAPIKeysFileReload(t, updates)
}

func TestAPIKeysFileWatchFollowsConfiguredPathChanges(t *testing.T) {
	tmpDir := t.TempDir()
	authDir := filepath.Join(tmpDir, "auth")
	if err := os.MkdirAll(authDir, 0o700); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(tmpDir, "config.yaml")
	if err := os.WriteFile(configPath, []byte("port: 8601\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	firstPath := filepath.Join(tmpDir, "first", "client-api-keys.json")
	secondPath := filepath.Join(tmpDir, "second", "client-api-keys.json")
	updates := make(chan struct{}, 16)
	w, err := NewWatcher(configPath, authDir, func(*config.Config) {
		updates <- struct{}{}
	})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		Port:    8601,
		AuthDir: authDir,
		SDKConfig: config.SDKConfig{
			APIKeysFile: firstPath,
		},
	}
	w.SetConfig(cfg)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer func() {
		if errStop := w.Stop(); errStop != nil {
			t.Errorf("Stop failed: %v", errStop)
		}
	}()
	if errStart := w.Start(ctx); errStart != nil {
		t.Fatal(errStart)
	}
	waitForAPIKeysFileReload(t, updates)

	nextCfg := cfg.CloneForRuntime()
	nextCfg.SDKConfig.APIKeysFile = secondPath
	w.SetConfig(nextCfg)

	watchingSecondDir := false
	watchingFirstDir := false
	for _, watched := range w.watcher.WatchList() {
		watchingSecondDir = watchingSecondDir || w.sameNormalizedAuthPath(watched, filepath.Dir(secondPath))
		watchingFirstDir = watchingFirstDir || w.sameNormalizedAuthPath(watched, filepath.Dir(firstPath))
	}
	if !watchingSecondDir {
		t.Fatalf("expected new key-store directory %s to be watched; watches: %v", filepath.Dir(secondPath), w.watcher.WatchList())
	}
	if watchingFirstDir {
		t.Fatalf("expected old key-store directory %s to be unwatched; watches: %v", filepath.Dir(firstPath), w.watcher.WatchList())
	}

	if errWrite := configaccess.WriteAPIKeysFile(secondPath, []string{"new-key"}); errWrite != nil {
		t.Fatal(errWrite)
	}
	waitForAPIKeysFileReload(t, updates)
}
