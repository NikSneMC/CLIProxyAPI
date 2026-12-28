package management

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"

	"github.com/MoeForge/moego/json"
	"github.com/gin-gonic/gin"
	configaccess "github.com/router-for-me/CLIProxyAPI/v8/internal/access/config_access"
	"github.com/router-for-me/CLIProxyAPI/v8/internal/config"
)

// apiKeysFilePathLocked returns the configured external key-store path.
// Callers must hold h.mu.
func (h *Handler) apiKeysFilePathLocked() (string, bool, error) {
	if h == nil || h.cfg == nil {
		return "", false, nil
	}
	return configaccess.ConfiguredAPIKeysFilePath(&h.cfg.SDKConfig, h.configFilePath)
}

// getAPIKeys returns the editable external store when configured. Inline keys
// remain static configuration and are deliberately not exposed as file entries.
func (h *Handler) getAPIKeys(c *gin.Context) {
	h.mu.Lock()
	defer h.mu.Unlock()

	path, configured, err := h.apiKeysFilePathLocked()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": err.Error()})
		return
	}
	if configured {
		keys, errRead := configaccess.ReadAPIKeysFile(path)
		if errRead != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": errRead.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"api-keys": keys})
		return
	}
	if h.cfg == nil {
		c.JSON(http.StatusOK, gin.H{"api-keys": []string{}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"api-keys": h.cfg.APIKeys})
}

// writeAPIKeysFileLocked persists a file-backed list and schedules the normal
// runtime reload hook without writing config.yaml. Callers must hold h.mu.
func (h *Handler) writeAPIKeysFileLocked(c *gin.Context, path string, keys []string) {
	if err := configaccess.WriteAPIKeysFile(path, keys); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "write_failed", "message": err.Error()})
		return
	}
	snapshot := h.reloadSnapshotConfigLocked()
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
	if c != nil && c.Request != nil {
		h.reloadConfigAfterManagementSaveAsync(c.Request.Context(), snapshot)
	} else {
		h.reloadConfigAfterManagementSaveAsync(nil, snapshot)
	}
}

func (h *Handler) putAPIKeysFile(c *gin.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	path, configured, err := h.apiKeysFilePathLocked()
	if !configured && err == nil {
		return false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "write_failed", "message": err.Error()})
		return true
	}

	data, err := c.GetRawData()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read body"})
		return true
	}
	var keys []string
	if err = json.Unmarshal(data, &keys); err != nil {
		var body struct {
			Items []string `json:"items"`
		}
		if errBody := json.Unmarshal(data, &body); errBody != nil || len(body.Items) == 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return true
		}
		keys = body.Items
	}
	h.writeAPIKeysFileLocked(c, path, keys)
	return true
}

func (h *Handler) patchAPIKeysFile(c *gin.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	path, configured, err := h.apiKeysFilePathLocked()
	if !configured && err == nil {
		return false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": err.Error()})
		return true
	}

	var body struct {
		Old   *string `json:"old"`
		New   *string `json:"new"`
		Index *int    `json:"index"`
		Value *string `json:"value"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
		return true
	}
	keys, err := configaccess.ReadAPIKeysFile(path)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": err.Error()})
		return true
	}
	if body.Index != nil && body.Value != nil && *body.Index >= 0 && *body.Index < len(keys) {
		keys[*body.Index] = *body.Value
		h.writeAPIKeysFileLocked(c, path, keys)
		return true
	}
	if body.Old != nil && body.New != nil {
		for i := range keys {
			if keys[i] == *body.Old {
				keys[i] = *body.New
				h.writeAPIKeysFileLocked(c, path, keys)
				return true
			}
		}
		keys = append(keys, *body.New)
		h.writeAPIKeysFileLocked(c, path, keys)
		return true
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "missing fields"})
	return true
}

func (h *Handler) deleteAPIKeysFile(c *gin.Context) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	path, configured, err := h.apiKeysFilePathLocked()
	if !configured && err == nil {
		return false
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": err.Error()})
		return true
	}
	keys, err := configaccess.ReadAPIKeysFile(path)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": err.Error()})
		return true
	}

	if indexText := c.Query("index"); indexText != "" {
		var index int
		if _, scanErr := fmt.Sscanf(indexText, "%d", &index); scanErr == nil && index >= 0 && index < len(keys) {
			keys = append(keys[:index], keys[index+1:]...)
			h.writeAPIKeysFileLocked(c, path, keys)
			return true
		}
	}
	if value := strings.TrimSpace(c.Query("value")); value != "" {
		filtered := make([]string, 0, len(keys))
		for _, key := range keys {
			if strings.TrimSpace(key) != value {
				filtered = append(filtered, key)
			}
		}
		h.writeAPIKeysFileLocked(c, path, filtered)
		return true
	}
	c.JSON(http.StatusBadRequest, gin.H{"error": "missing index or value"})
	return true
}


// serveV8APIKeysConfigPathLocked preserves the v8 config-field contract while
// routing access.api-keys to the external store when api-keys-file is configured.
// ConfigV8 holds h.mu and has already checked the config ETag.
func (h *Handler) serveV8APIKeysConfigPathLocked(c *gin.Context, parts []string, diskHash, serverID string) bool {
	if len(parts) != 2 || parts[0] != "access" || parts[1] != "api-keys" || c == nil || c.Request == nil {
		return false
	}
	method := c.Request.Method
	if method != http.MethodGet && method != http.MethodPut {
		return false
	}

	path, configured, err := h.apiKeysFilePathLocked()
	if !configured && err == nil {
		return false
	}
	if err != nil {
		code := "read_failed"
		if method == http.MethodPut {
			code = "write_failed"
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": code, "message": err.Error()})
		return true
	}

	c.Header("Cache-Control", "no-store")
	c.Header("ETag", configV8ETag(diskHash))
	if method == http.MethodGet {
		keys, errRead := configaccess.ReadAPIKeysFile(path)
		if errRead != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "read_failed", "message": errRead.Error()})
			return true
		}
		useConfigServerID(c, serverID)
		c.JSON(http.StatusOK, keys)
		return true
	}

	data, errRead := c.GetRawData()
	if errRead != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read body"})
		return true
	}
	var keys []string
	if errUnmarshal := json.Unmarshal(data, &keys); errUnmarshal != nil {
		var body struct {
			Items []string `json:"items"`
		}
		if errBody := json.Unmarshal(data, &body); errBody != nil || body.Items == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "invalid body"})
			return true
		}
		keys = body.Items
	}
	h.writeAPIKeysFileLocked(c, path, keys)
	return true
}

// rejectInlineAPIKeysConfigWriteLocked prevents generic config editors from
// silently changing the static list while the management API owns the external
// list. Callers must hold h.mu.
func (h *Handler) rejectInlineAPIKeysConfigWriteLocked(c *gin.Context, next *config.Config) bool {
	if h == nil || h.cfg == nil || next == nil || strings.TrimSpace(h.cfg.APIKeysFile) == "" {
		return false
	}
	if reflect.DeepEqual(h.cfg.APIKeys, next.APIKeys) {
		return false
	}
	c.JSON(http.StatusConflict, gin.H{
		"error":   "managed_externally",
		"field":   "access.api-keys",
		"message": "client API keys are managed through the configured api-keys-file",
	})
	return true
}
