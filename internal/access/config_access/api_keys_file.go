package configaccess

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

// ResolveAPIKeysFilePath resolves a configured key-store path relative to the
// directory containing the main config file. Absolute paths remain absolute.
func ResolveAPIKeysFilePath(configFilePath, configuredPath string) (string, error) {
	configuredPath = strings.TrimSpace(configuredPath)
	if configuredPath == "" {
		return "", fmt.Errorf("API keys file path is empty")
	}
	if filepath.IsAbs(configuredPath) {
		return filepath.Clean(configuredPath), nil
	}
	baseDir := "."
	if strings.TrimSpace(configFilePath) != "" {
		baseDir = filepath.Dir(configFilePath)
	}
	return filepath.Clean(filepath.Join(baseDir, configuredPath)), nil
}

// ConfiguredAPIKeysFilePath resolves the configured external key-store path.
// The boolean is false when no external file is configured.
func ConfiguredAPIKeysFilePath(cfg *sdkconfig.SDKConfig, configFilePath string) (string, bool, error) {
	if cfg == nil || strings.TrimSpace(cfg.APIKeysFile) == "" {
		return "", false, nil
	}
	path, err := ResolveAPIKeysFilePath(configFilePath, cfg.APIKeysFile)
	if err != nil {
		return "", true, err
	}
	return path, true, nil
}

// ReadAPIKeysFile reads a JSON array of client API keys. A missing file is an
// empty store so the management API can create it on its first write.
func ReadAPIKeysFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("expected a JSON array of strings")
	}
	var keys []string
	if err = json.Unmarshal(trimmed, &keys); err != nil {
		return nil, fmt.Errorf("expected a JSON array of strings: %w", err)
	}
	normalized := normalizeKeys(keys)
	if normalized == nil {
		return []string{}, nil
	}
	return normalized, nil
}

// WriteAPIKeysFile atomically replaces the external key store. The file is
// created with owner-only permissions because it contains client credentials.
func WriteAPIKeysFile(path string, keys []string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("API keys file path is empty")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("create API keys file directory %q: %w", dir, err)
	}

	normalized := normalizeKeys(keys)
	if normalized == nil {
		normalized = []string{}
	}
	data, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return fmt.Errorf("encode API keys: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".client-api-keys-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary API keys file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if err = tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set API keys file permissions: %w", err)
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temporary API keys file: %w", err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temporary API keys file: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("close temporary API keys file: %w", err)
	}
	if err = os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("replace API keys file %q: %w", path, err)
	}
	if dirHandle, openErr := os.Open(dir); openErr == nil {
		_ = dirHandle.Sync()
		_ = dirHandle.Close()
	}
	return nil
}

// LoadAPIKeys combines inline API keys with keys from the optional external
// file. Inline keys remain supported and are additive to file-backed keys.
func LoadAPIKeys(cfg *sdkconfig.SDKConfig, configFilePath string) ([]string, error) {
	if cfg == nil {
		return nil, nil
	}
	keys := normalizeKeys(cfg.APIKeys)
	path, configured, err := ConfiguredAPIKeysFilePath(cfg, configFilePath)
	if err != nil {
		return nil, err
	}
	if !configured {
		return keys, nil
	}
	fileKeys, err := ReadAPIKeysFile(path)
	if err != nil {
		return nil, fmt.Errorf("read client API keys file %q: %w", path, err)
	}
	return normalizeKeys(append(keys, fileKeys...)), nil
}
