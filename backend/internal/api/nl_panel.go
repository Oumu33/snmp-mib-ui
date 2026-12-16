package api

// nl_panel.go —— Grafana自然语言出图：读数据源真实指标名→AI选指标拼PromQL→面板建议。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"mibui-fusion/backend/internal/model"
)

func (s *Server) handlePanelNL(c *gin.Context) {
	if _, ok := s.requireRole(c, model.RoleAdmin, model.RoleOperator); !ok {
		return
	}
	var req struct {
		Text    string `json:"text"`
		Context string `json:"context"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.Text) == "" {
		errBody(c, http.StatusBadRequest, "bad_request", "需要 text", nil)
		return
	}
	aiCfg := activeAICfg()
	if aiCfg.BaseURL == "" || aiCfg.Model == "" || aiCfg.Key == "" {
		errBody(c, http.StatusUnprocessableEntity, "ai_not_configured", "AI模型未配置", nil)
		return
	}
	// 真实指标名样本（VM label values）
	metrics := ""
	if s.VerifyVMBaseURL != "" {
		client := &http.Client{Timeout: 15 * time.Second}
		if resp, err := client.Get(strings.TrimRight(s.VerifyVMBaseURL, "/") + "/api/v1/label/__name__/values"); err == nil {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			var vm struct {
				Data []string `json:"data"`
			}
			_ = json.Unmarshal(raw, &vm)
			if len(vm.Data) > 80 {
				vm.Data = vm.Data[:80]
			}
			metrics = strings.Join(vm.Data, ",")
		}
	}
	prompt := "只输出一个JSON对象，不要markdown代码块，不要解释。 你是Grafana出图助手。上下文：" + req.Context + "。数据源真实指标名（节选）：" + metrics +
		"。用户意图：" + req.Text + "。只输出JSON：{title,promql,unit,panel_type(timeseries|stat|table)}，接口流量必须用ifHCInOctets/ifHCOutOctets（rate*8,bps），即使节选未列出也用这两个真实SNMP指标名；CPU用cpu_usage_active。"
	var text string
	var start, end int
	for attempt := 0; attempt < 3; attempt++ {
		t, err := callAI(aiCfg, prompt)
		if err != nil {
			continue
		}
		text = t
		start, end = strings.Index(text, "{"), strings.LastIndex(text, "}")
		if start >= 0 && end > start {
			break
		}
	}
	if start < 0 || end <= start {
		errBody(c, http.StatusBadGateway, "ai_bad_intent", "AI未返回面板JSON: "+text[:min(200, len(text))], nil)
		return
	}
	var panel json.RawMessage = []byte(text[start : end+1])
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"panel": panel, "metrics_sampled": metrics != ""}, "generated_at": nowMs()})
}
