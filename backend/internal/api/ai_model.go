package api

// ai_model.go —— Mibcraft AI模型配置：base_url/model/key，key落600文件不回显明文。

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

type aiModelCfg struct {
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	Key     string `json:"key,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	Name     string `json:"name,omitempty"`
}

func aiCfgPath() string {
	if p := os.Getenv("MIBUI_AI_CONFIG_FILE"); p != "" {
		return p
	}
	return "/root/.mibui-ai.json"
}

func loadAICfg() aiModelCfg {
	var cfg aiModelCfg
	if raw, err := os.ReadFile(aiCfgPath()); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = os.Getenv("MIBUI_AI_BASE_URL")
	}
	if cfg.Model == "" {
		cfg.Model = os.Getenv("MIBUI_AI_MODEL")
	}
	if cfg.Key == "" {
		if kf := os.Getenv("MIBUI_AI_KEY_FILE"); kf != "" {
			if b, err := os.ReadFile(kf); err == nil {
				cfg.Key = strings.TrimSpace(string(b))
			}
		}
	}
	return cfg
}

func (s *Server) handleGetAIModel(c *gin.Context) {
	cfg := loadAICfg()
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"base_url": cfg.BaseURL, "model": cfg.Model, "key_set": cfg.Key != "", "protocol": cfg.Protocol,
	}, "generated_at": nowMs()})
}

func (s *Server) handlePutAIModel(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin); !ok {
		return
	}
	var req aiModelCfg
	if err := c.ShouldBindJSON(&req); err != nil || req.BaseURL == "" || req.Model == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "需要 base_url 与 model", nil)
		return
	}
	if req.Key == "" {
		req.Key = loadAICfg().Key
	}
	raw, _ := json.Marshal(req)
	if err := os.WriteFile(aiCfgPath(), raw, 0o600); err != nil {
		errBody(c, http.StatusInternalServerError, "save_failed", err.Error(), nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{
		"base_url": req.BaseURL, "model": req.Model, "key_set": req.Key != "", "protocol": req.Protocol,
	}, "generated_at": nowMs()})
}
