package api

// nl_gen.go —— Mibcraft 自然语言生成入口：NL→AI意图JSON→现有configgen引擎→版本草稿。
// AI后端可配置：MIBUI_AI_BASE_URL / MIBUI_AI_MODEL / MIBUI_AI_KEY_FILE（key走文件/凭据库，不入日志）。

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
	"mibui-fusion/backend/internal/repo"
	"mibui-fusion/backend/internal/service/configgen"
)

type nlGenReq struct {
	Text             string  `json:"text"`
	DeviceIDs        []int64 `json:"device_ids"`
	TargetInstanceID *int64  `json:"target_instance_id"`
	VersionID        *int64  `json:"version_id"`
	Context          string  `json:"context"`
	ExternalTarget   *struct {
		FilePath string `json:"file_path"`
		Format   string `json:"format"`
	} `json:"external_target"`
}

func (s *Server) handleConfigGenNL(c *gin.Context) {
	u, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator)
	if !ok {
		return
	}
	var req nlGenReq
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "需要 text（自然语言监控需求）", nil)
		return
	}
	aiCfg := activeAICfg()
	base, modelName := aiCfg.BaseURL, aiCfg.Model
	if base == "" || modelName == "" || aiCfg.Key == "" {
		errBody(c, http.StatusUnprocessableEntity, "ai_not_configured", "AI模型未配置（配置生成页模型配置入口）", nil)
		return
	}
	prompt := "当前上下文（已选组件/引擎/设备/草稿）：" + req.Context + "。结合上下文理解用户意图。把监控需求转成JSON，只输出JSON，不要解释。字段：engine(snmp_yml|vmagent|telegraf|categraf之一，默认snmp_yml),metrics(字符串数组)。需求：" + req.Text
	var intentText string
	for attempt := 0; attempt < 3; attempt++ {
		t, err := callAI(aiCfg, prompt)
		if err == nil && strings.Contains(t, "{") {
			intentText = t
			break
		}
		intentText = t
	}
	start, end := strings.Index(intentText, "{"), strings.LastIndex(intentText, "}")
	if start < 0 || end <= start {
		errBody(c, http.StatusBadGateway, "ai_bad_intent", "AI未返回可解析意图JSON", nil)
		return
	}
	var intent struct {
		Engine  string   `json:"engine"`
		Metrics []string `json:"metrics"`
	}
	if err := json.Unmarshal([]byte(intentText[start:end+1]), &intent); err != nil {
		errBody(c, http.StatusBadGateway, "ai_bad_intent", err.Error(), nil)
		return
	}
	if intent.Engine == "" {
		intent.Engine = "snmp_yml"
	}
	if intent.Engine == "categraf" && req.ExternalTarget == nil {
		req.ExternalTarget = &struct {
			FilePath string `json:"file_path"`
			Format   string `json:"format"`
		}{FilePath: "/opt/mibui-testbed/etc/categraf/config/input.snmp/snmp.toml", Format: "toml"}
	}
	genReq := &configgen.Request{
		Engine: intent.Engine, DeviceIDs: req.DeviceIDs, TargetInstanceID: req.TargetInstanceID, VersionID: req.VersionID, ExternalTarget: req.ExternalTarget,
	}
	res, err := s.configgenService().Generate(genReq, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"intent": intent, "result": res}, "generated_at": nowMs(),
		"note": "Mibcraft自然语言生成：意图经AI解析后走现有配置引擎落版本草稿，下发走版本dispatch链"})
}
