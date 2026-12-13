package api

// nl_gen.go —— Mibcraft 自然语言生成入口：NL→AI意图JSON→现有configgen引擎→版本草稿。
// AI后端可配置：MIBUI_AI_BASE_URL / MIBUI_AI_MODEL / MIBUI_AI_KEY_FILE（key走文件/凭据库，不入日志）。

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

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
	base := os.Getenv("MIBUI_AI_BASE_URL")
	modelName := os.Getenv("MIBUI_AI_MODEL")
	keyFile := os.Getenv("MIBUI_AI_KEY_FILE")
	if base == "" || modelName == "" || keyFile == "" {
		errBody(c, http.StatusUnprocessableEntity, "ai_not_configured", "AI后端未配置（MIBUI_AI_BASE_URL/MODEL/KEY_FILE）", nil)
		return
	}
	keyBytes, err := os.ReadFile(keyFile)
	if err != nil {
		errBody(c, http.StatusUnprocessableEntity, "ai_key_missing", "AI key文件不可读", nil)
		return
	}
	prompt := "把监控需求转成JSON，只输出JSON，不要解释。字段：engine(snmp_yml|vmagent|telegraf|categraf之一，默认snmp_yml),metrics(字符串数组)。需求：" + req.Text
	payload, _ := json.Marshal(map[string]any{
		"model": modelName, "max_tokens": 500,
		"messages": []map[string]string{{"role": "user", "content": prompt}},
	})
	httpReq, _ := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/v1/messages", bytes.NewReader(payload))
	httpReq.Header.Set("x-api-key", strings.TrimSpace(string(keyBytes)))
	httpReq.Header.Set("anthropic-version", "2023-06-01")
	httpReq.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Do(httpReq)
	if err != nil {
		errBody(c, http.StatusBadGateway, "ai_unreachable", err.Error(), nil)
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		errBody(c, http.StatusBadGateway, "ai_error", "AI后端返回非200", nil)
		return
	}
	var aiResp struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	_ = json.Unmarshal(raw, &aiResp)
	var intentText string
	for _, blk := range aiResp.Content {
		if blk.Type == "text" {
			intentText += blk.Text
		}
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
	genReq := &configgen.Request{
		Engine: intent.Engine, DeviceIDs: req.DeviceIDs, TargetInstanceID: req.TargetInstanceID, VersionID: req.VersionID,
	}
	res, err := s.configgenService().Generate(genReq, repo.AuditActor{ID: &u.ID, Name: u.Username})
	if err != nil {
		writeGenError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"intent": intent, "result": res}, "generated_at": nowMs(),
		"note": "Mibcraft自然语言生成：意图经AI解析后走现有配置引擎落版本草稿，下发走版本dispatch链"})
}
