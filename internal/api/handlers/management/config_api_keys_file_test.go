package management

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	configaccess "github.com/router-for-me/CLIProxyAPI/v8/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

func newAPIKeysTestContext(method, path, body string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	ctx.Request = httptest.NewRequest(method, path, strings.NewReader(body))
	return ctx, recorder
}

func waitForAPIKeysReload(t *testing.T, reloads <-chan *config.Config) {
	t.Helper()
	select {
	case <-reloads:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for API-key runtime reload")
	}
}

func TestAPIKeysManagementUsesExternalFileWithoutWritingConfig(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	configBytes := []byte("api-keys: [inline-key]\napi-keys-file: client-api-keys.json\n")
	if err := os.WriteFile(configPath, configBytes, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	configBytes, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}

	h := &Handler{cfg: cfg, configFilePath: configPath}
	reloads := make(chan *config.Config, 4)
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) {
		reloads <- next
	})

	// A missing file is an empty editable store; the first PUT creates it.
	ctx, recorder := newAPIKeysTestContext(http.MethodGet, "/v0/management/api-keys", "")
	h.GetAPIKeys(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var got struct {
		APIKeys []string `json:"api-keys"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.APIKeys, []string{}) {
		t.Fatalf("initial managed keys = %#v, want empty", got.APIKeys)
	}

	ctx, recorder = newAPIKeysTestContext(http.MethodPut, "/v0/management/api-keys", `["managed-one", "managed-two"]`)
	h.PutAPIKeys(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	waitForAPIKeysReload(t, reloads)

	keyFile := filepath.Join(dir, "client-api-keys.json")
	keys, err := configaccess.ReadAPIKeysFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"managed-one", "managed-two"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("PUT keys = %#v, want %#v", keys, want)
	}

	ctx, recorder = newAPIKeysTestContext(http.MethodPatch, "/v0/management/api-keys", `{"old":"managed-one","new":"renamed"}`)
	h.PatchAPIKeys(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("PATCH status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	waitForAPIKeysReload(t, reloads)

	ctx, recorder = newAPIKeysTestContext(http.MethodDelete, "/v0/management/api-keys?value=renamed", "")
	h.DeleteAPIKeys(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("DELETE status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	waitForAPIKeysReload(t, reloads)

	keys, err = configaccess.ReadAPIKeysFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"managed-two"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("final managed keys = %#v, want %#v", keys, want)
	}

	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterConfig, configBytes) {
		t.Fatalf("config.yaml changed during file-backed key CRUD:\nbefore: %s\nafter:  %s", configBytes, afterConfig)
	}
	if !reflect.DeepEqual(h.cfg.APIKeys, []string{"inline-key"}) {
		t.Fatalf("inline keys changed: %#v", h.cfg.APIKeys)
	}

	allKeys, err := configaccess.LoadAPIKeys(&h.cfg.SDKConfig, configPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"inline-key", "managed-two"}; !reflect.DeepEqual(allKeys, want) {
		t.Fatalf("runtime keys = %#v, want %#v", allKeys, want)
	}
}


func TestConfigV8APIKeysConfigPathUsesExternalStore(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	configBytes := []byte("api-keys: [inline-key]\napi-keys-file: client-api-keys.json\n")
	if err := os.WriteFile(configPath, configBytes, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	configBytes, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{cfg: cfg, configFilePath: configPath}
	reloads := make(chan *config.Config, 1)
	h.SetConfigReloadHook(func(_ context.Context, next *config.Config) {
		reloads <- next
	})

	router := gin.New()
	router.GET("/v8/management/config/*path", h.ConfigV8)
	router.PUT("/v8/management/config/*path", h.ConfigV8)

	get := httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/v8/management/config/access/api-keys", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("GET status=%d body=%s", get.Code, get.Body.String())
	}
	var got []string
	if err := json.Unmarshal(get.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{}) {
		t.Fatalf("initial external keys = %#v, want empty (inline keys must remain separate)", got)
	}
	etag := get.Header().Get("ETag")
	if etag == "" {
		t.Fatal("GET did not return the v8 config ETag")
	}

	putRequest := httptest.NewRequest(http.MethodPut, "/v8/management/config/access/api-keys", strings.NewReader(`["managed-one", "managed-two"]`))
	putRequest.Header.Set("If-Match", etag)
	put := httptest.NewRecorder()
	router.ServeHTTP(put, putRequest)
	if put.Code != http.StatusOK {
		t.Fatalf("PUT status=%d body=%s", put.Code, put.Body.String())
	}
	waitForAPIKeysReload(t, reloads)

	keyFile := filepath.Join(dir, "client-api-keys.json")
	fileKeys, err := configaccess.ReadAPIKeysFile(keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"managed-one", "managed-two"}; !reflect.DeepEqual(fileKeys, want) {
		t.Fatalf("external keys = %#v, want %#v", fileKeys, want)
	}

	get = httptest.NewRecorder()
	router.ServeHTTP(get, httptest.NewRequest(http.MethodGet, "/v8/management/config/access/api-keys", nil))
	if get.Code != http.StatusOK {
		t.Fatalf("second GET status=%d body=%s", get.Code, get.Body.String())
	}
	got = nil
	if err := json.Unmarshal(get.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, fileKeys) {
		t.Fatalf("v8 API returned %#v, want external store %#v", got, fileKeys)
	}

	afterConfig, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(afterConfig, configBytes) {
		t.Fatalf("config.yaml changed during v8 external-key CRUD:\nbefore: %s\nafter:  %s", configBytes, afterConfig)
	}
	if !reflect.DeepEqual(h.cfg.APIKeys, []string{"inline-key"}) {
		t.Fatalf("inline keys changed: %#v", h.cfg.APIKeys)
	}
	allKeys, err := configaccess.LoadAPIKeys(&h.cfg.SDKConfig, configPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"inline-key", "managed-one", "managed-two"}; !reflect.DeepEqual(allKeys, want) {
		t.Fatalf("runtime keys = %#v, want %#v", allKeys, want)
	}
}

func TestConfigV8RejectsInlineAPIKeyWritesWhenExternalStoreConfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	raw := []byte("api-keys: [inline-key]\napi-keys-file: client-api-keys.json\n")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{cfg: cfg, configFilePath: configPath}
	router := gin.New()
	router.PATCH("/v8/management/config/*path", h.ConfigV8)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPatch, "/v8/management/config/access/api-keys", strings.NewReader(`["changed-inline-key"]`))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("PATCH status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), http.StatusConflict)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, raw) {
		t.Fatalf("config changed after rejected inline-key update:\nbefore: %s\nafter: %s", raw, after)
	}
}


func TestPutConfigYAMLRejectsInlineAPIKeyWritesWhenExternalStoreConfigured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	raw := []byte("api-keys: [inline-key]\napi-keys-file: client-api-keys.json\n")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	h := &Handler{cfg: cfg, configFilePath: configPath}

	ctx, recorder := newAPIKeysTestContext(http.MethodPut, "/v0/management/config", "api-keys: [changed-inline-key]\napi-keys-file: client-api-keys.json\n")
	h.PutConfigYAML(ctx)
	if recorder.Code != http.StatusConflict {
		t.Fatalf("PUT config status=%d body=%s, want %d", recorder.Code, recorder.Body.String(), http.StatusConflict)
	}
	after, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, raw) {
		t.Fatalf("config changed after rejected inline-key update:\nbefore: %s\nafter: %s", raw, after)
	}
}
