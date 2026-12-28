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

// ReadAPIKeysFile reads a JSON array of client API keys. Whitespace-only
// entries are ignored and duplicates are removed.
func ReadAPIKeysFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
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
	return normalizeKeys(keys), nil
}

// LoadAPIKeys combines inline API keys with keys from the optional external
// file. Inline keys remain supported and are additive to file-backed keys.
func LoadAPIKeys(cfg *sdkconfig.SDKConfig, configFilePath string) ([]string, error) {
	if cfg == nil {
		return nil, nil
	}
	keys := normalizeKeys(cfg.APIKeys)
	configuredPath := strings.TrimSpace(cfg.APIKeysFile)
	if configuredPath == "" {
		return keys, nil
	}
	path, err := ResolveAPIKeysFilePath(configFilePath, configuredPath)
	if err != nil {
		return nil, err
	}
	fileKeys, err := ReadAPIKeysFile(path)
	if err != nil {
		return nil, fmt.Errorf("read client API keys file %q: %w", path, err)
	}
	return normalizeKeys(append(keys, fileKeys...)), nil
}
