package api

// ai_profiles.go —— 多套AI模型配置可切换（anyrouter/DeepSeek/OpenAI兼容等）。

import (
	"encoding/json"
	"net/http"
	"os"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

type aiProfiles struct {
	Active   int          `json:"active"`
	Profiles []aiModelCfg `json:"profiles"`
}

func loadAIProfiles() aiProfiles {
	var p aiProfiles
	if raw, err := os.ReadFile(aiCfgPath()); err == nil {
		if json.Unmarshal(raw, &p) == nil && len(p.Profiles) > 0 {
			return p
		}
		// 旧单套格式迁移
		var single aiModelCfg
		if json.Unmarshal(raw, &single) == nil && single.BaseURL != "" {
			return aiProfiles{Active: 0, Profiles: []aiModelCfg{single}}
		}
	}
	cfg := loadAICfg()
	if cfg.BaseURL != "" {
		return aiProfiles{Active: 0, Profiles: []aiModelCfg{cfg}}
	}
	return aiProfiles{Active: 0, Profiles: []aiModelCfg{}}
}

func activeAICfg() aiModelCfg {
	p := loadAIProfiles()
	if len(p.Profiles) == 0 {
		return loadAICfg()
	}
	if p.Active < 0 || p.Active >= len(p.Profiles) {
		p.Active = 0
	}
	return p.Profiles[p.Active]
}

func (s *Server) handleGetAIProfiles(c *gin.Context) {
	p := loadAIProfiles()
	out := make([]gin.H, 0, len(p.Profiles))
	for _, pr := range p.Profiles {
		out = append(out, gin.H{"name": pr.Name, "base_url": pr.BaseURL, "model": pr.Model, "protocol": pr.Protocol, "key_set": pr.Key != ""})
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"active": p.Active, "profiles": out}, "generated_at": nowMs()})
}

func (s *Server) handlePutAIProfiles(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin); !ok {
		return
	}
	var req aiProfiles
	if err := c.ShouldBindJSON(&req); err != nil || len(req.Profiles) == 0 {
		errBody(c, http.StatusBadRequest, "bad_request", "需要 profiles", nil)
		return
	}
	old := loadAIProfiles()
	for i := range req.Profiles {
		if req.Profiles[i].Key == "" && i < len(old.Profiles) {
			req.Profiles[i].Key = old.Profiles[i].Key
		}
	}
	raw, _ := json.Marshal(req)
	if err := os.WriteFile(aiCfgPath(), raw, 0o600); err != nil {
		errBody(c, http.StatusInternalServerError, "save_failed", err.Error(), nil)
		return
	}
	s.handleGetAIProfiles(c)
}
