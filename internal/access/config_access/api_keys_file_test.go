package configaccess

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	sdkaccess "github.com/router-for-me/CLIProxyAPI/v8/sdk/access"
	sdkconfig "github.com/router-for-me/CLIProxyAPI/v8/sdk/config"
)

func TestResolveAPIKeysFilePath(t *testing.T) {
	got, err := ResolveAPIKeysFilePath(filepath.Join("configs", "config.yaml"), "keys/client.json")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("configs", "keys", "client.json"); got != want {
		t.Fatalf("resolved path = %q, want %q", got, want)
	}

	absolute := filepath.Join(t.TempDir(), "client.json")
	got, err = ResolveAPIKeysFilePath("configs/config.yaml", absolute)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Clean(absolute) {
		t.Fatalf("absolute path = %q, want %q", got, filepath.Clean(absolute))
	}
}

func TestLoadAPIKeysCombinesInlineAndFileKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "client-keys.json")
	if err := os.WriteFile(path, []byte(`[" file-key ", "", "inline-key", "file-key"]`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &sdkconfig.SDKConfig{
		APIKeys:     []string{"inline-key", " inline-only "},
		APIKeysFile: "client-keys.json",
	}
	got, err := LoadAPIKeys(cfg, filepath.Join(dir, "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"inline-key", "inline-only", "file-key"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("loaded keys = %#v, want %#v", got, want)
	}
}

func TestReadAPIKeysFileRejectsNonStringArrays(t *testing.T) {
	for _, raw := range []string{"", "null", "{}", `["valid", 42]`, "not-json"} {
		t.Run(raw, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "keys.json")
			if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadAPIKeysFile(path); err == nil {
				t.Fatalf("ReadAPIKeysFile(%q) unexpectedly succeeded", raw)
			}
		})
	}
}

func TestRegisterAuthenticatesInlineAndFileKeys(t *testing.T) {
	t.Cleanup(func() {
		sdkaccess.UnregisterProvider(sdkaccess.AccessProviderTypeConfigAPIKey)
	})
	dir := t.TempDir()
	path := filepath.Join(dir, "client-keys.json")
	if err := os.WriteFile(path, []byte(`["file-key"]`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := &sdkconfig.SDKConfig{
		APIKeys:     []string{"inline-key"},
		APIKeysFile: "client-keys.json",
	}
	if _, err := Register(cfg, filepath.Join(dir, "config.yaml")); err != nil {
		t.Fatal(err)
	}

	var configProvider sdkaccess.Provider
	for _, provider := range sdkaccess.RegisteredProviders() {
		if provider.Identifier() == sdkaccess.DefaultAccessProviderName {
			configProvider = provider
			break
		}
	}
	if configProvider == nil {
		t.Fatal("config API-key provider was not registered")
	}
	manager := sdkaccess.NewManager()
	manager.SetProviders([]sdkaccess.Provider{configProvider})
	for _, key := range []string{"inline-key", "file-key"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		result, authErr := manager.Authenticate(context.Background(), req)
		if authErr != nil {
			t.Fatalf("authenticate %q: %v", key, authErr)
		}
		if result == nil || result.Principal != key {
			t.Fatalf("authentication result for %q = %#v", key, result)
		}
	}
}


func TestReadAPIKeysFileMissingReturnsEmptyStore(t *testing.T) {
	keys, err := ReadAPIKeysFile(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(keys, []string{}) {
		t.Fatalf("missing file keys = %#v, want empty slice", keys)
	}
}

func TestWriteAPIKeysFileCreatesPrivateNormalizedStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "client-api-keys.json")
	if err := WriteAPIKeysFile(path, []string{" first ", "", "second", "first"}); err != nil {
		t.Fatal(err)
	}
	keys, err := ReadAPIKeysFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"first", "second"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf("written keys = %#v, want %#v", keys, want)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("file permissions = %04o, want 0600", info.Mode().Perm())
	}
}

func TestWriteAPIKeysFileEmptyStoreIsJSONArray(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client-api-keys.json")
	if err := WriteAPIKeysFile(path, nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[]\n" {
		t.Fatalf("empty store content = %q, want []", data)
	}
}
