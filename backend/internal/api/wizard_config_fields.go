// wizard_config_fields.go —— 向导配置步右侧功能面板（H10，2026-11-23 用户亲定）：
// 配置文件除全文展示/编辑外，右侧按组件给出与配置内容直接对应的结构化字段——
// 下一跳（目标组件＋地址:端口＋在本单/已有实例/未选三态）、监听、路径、关键参数。
// 字段值一律从钉定版本内容当场提取（与左侧全文同源，不另存一份）；面板改值经
// POST /api/deploy-plans/config-apply-field 在服务端按注册表模式回写内容，返回新
// 全文交前端编辑器，前端仍走既有草稿→校验通道落版——双向同步只有一条写链。
package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
)

// wizardFieldOut 预览条目携带的结构化字段（右侧面板数据源）。
type wizardFieldOut struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // nexthop|target|listen|path|param|info
	Label        string `json:"label"`
	Value        string `json:"value"`
	TargetKey    string `json:"target_key,omitempty"`
	TargetStatus string `json:"target_status,omitempty"` // in_plan|existing|missing（仅 nexthop/target 且有 TargetKey）
	Editable     bool   `json:"editable"`
	Linkable     bool   `json:"linkable,omitempty"`  // 一键关联：可从已部署组件勾选对端
	LinkMulti    bool   `json:"link_multi,omitempty"` // 关联支持多选
	LinkFlag     bool   `json:"link_flag,omitempty"`  // 旗标型关联：不落配置文件，部署渲染时生成启动旗标
}

// wizardFieldDef 字段注册项：Pattern 恰一个捕获组=字段值（首个命中处）；
// Static 非空即 info 静态字段（无模式、不可编辑）。
type wizardFieldDef struct {
	ID       string
	Kind     string
	Label    string
	TargetKey string
	Pattern  string
	Static   string
	Editable bool
	Multi    bool // 收集全部命中以「, 」连接（只读展示，如 topology 设备地址）
}

func flagDef(id, kind, label, flag, target string, editable bool) wizardFieldDef {
	return wizardFieldDef{ID: id, Kind: kind, Label: label, TargetKey: target, Editable: editable,
		Pattern: `(?m)^-` + flag + `=(.+)$`}
}

func reDef(id, kind, label, pattern, target string, editable bool) wizardFieldDef {
	return wizardFieldDef{ID: id, Kind: kind, Label: label, TargetKey: target, Editable: editable, Pattern: pattern}
}

func infoDef(id, label, text string) wizardFieldDef {
	return wizardFieldDef{ID: id, Kind: "info", Label: label, Static: text}
}

// wizardFieldDefs 25 组件的关键字段登记（模式对 H9 模板与 configgen 正式产物
// 的共同形态书写；内容里没有的字段自动不出——提取驱动、缺席不造假）。
var wizardFieldDefs = map[string][]wizardFieldDef{
	"victoria-metrics": {
		flagDef("listen", "listen", "监听地址", "httpListenAddr", "", true),
		flagDef("data_path", "path", "数据目录", "storageDataPath", "", true),
		flagDef("retention", "param", "保留周期", "retentionPeriod", "", true),
	},
	"victoria-logs": {
		flagDef("listen", "listen", "监听地址", "httpListenAddr", "", true),
		flagDef("data_path", "path", "数据目录", "storageDataPath", "", true),
		flagDef("retention", "param", "保留周期", "retentionPeriod", "", true),
	},
	"vmstorage": {
		flagDef("listen", "listen", "监听地址（查询/管理）", "httpListenAddr", "", true),
		flagDef("data_path", "path", "数据目录", "storageDataPath", "", true),
		flagDef("retention", "param", "保留周期", "retentionPeriod", "", true),
	},
	"vminsert": {
		flagDef("storage_nodes", "nexthop", "下一跳 vmstorage 节点", "storageNode", "vmstorage", true),
		flagDef("listen", "listen", "监听地址", "httpListenAddr", "", true),
		flagDef("rf", "param", "副本因子", "replicationFactor", "", true),
	},
	"vmselect": {
		flagDef("storage_nodes", "nexthop", "下一跳 vmstorage 节点", "storageNode", "vmstorage", true),
		flagDef("listen", "listen", "监听地址", "httpListenAddr", "", true),
		flagDef("cache_path", "path", "缓存目录", "cacheDataPath", "", true),
	},
	"vmbackup": {
		flagDef("data_path", "path", "源数据目录", "storageDataPath", "", true),
		flagDef("dst", "path", "备份目标", "dst", "", true),
	},
	"vmrestore": {
		flagDef("src", "path", "备份来源", "src", "", true),
		flagDef("data_path", "path", "恢复数据目录", "storageDataPath", "", true),
	},
	"vmctl": {
		flagDef("src_addr", "nexthop", "源 VM 地址", "vm-native-src-addr", "victoria-metrics", true),
		flagDef("dst_addr", "nexthop", "目标 VM 地址", "vm-native-dst-addr", "victoria-metrics", true),
	},
	"vmagent": {
		reDef("remote_write", "nexthop", "下一跳（remote_write）", `(?m)^\s*-?\s*url:\s*(https?://\S+)`, "victoria-metrics", true),
		reDef("scrape_interval", "param", "抓取间隔", `(?m)^\s*scrape_interval:\s*(\S+)`, "", true),
		{ID: "targets", Kind: "target", Label: "抓取目标", Pattern: `(?m)^\s*-\s*targets:\s*\[([^\]]*)\]`, Multi: true},
	},
	"vmalert": {
		flagDef("datasource_url", "nexthop", "数据源（查询）", "datasource.url", "victoria-metrics", true),
		reDef("eval_interval", "param", "评估间隔", `(?m)^\s*interval:\s*(\S+)`, "", true),
		reDef("for", "param", "告警持续时长", `(?m)^\s*for:\s*(\S+)`, "", true),
	},
	"telegraf": {
		reDef("output_url", "nexthop", "下一跳（输出）", `(?m)^\s*url\s*=\s*"(https?://[^"]+)"`, "victoria-metrics", true),
		reDef("agents", "target", "SNMP 采集目标", `(?m)^\s*agents\s*=\s*\["([^"]+)"\]`, "", true),
		reDef("interval", "param", "采集间隔", `(?m)^\s*interval\s*=\s*"([^"]+)"`, "", true),
	},
	"telegraf-gnmi": {
		// 输出形态=prometheus_client 暴露口（2026-11-25 第 2 件修复定版：由 vmagent 抓取 :9274，
		// 对齐注册探针）——无 url 型下一跳，字段面改登记监听口（原 output_url 锚点已不存在，
		// TestWizardFieldsExtractAndApplyAllTemplates 在 HEAD 上即因此红，本行随手修正）。
		reDef("listen", "listen", "指标暴露监听", `(?m)^\s*listen\s*=\s*":(\d+)"`, "", true),
		reDef("addresses", "target", "gNMI 采集目标", `(?m)^\s*addresses\s*=\s*\["([^"]+)"\]`, "", true),
		reDef("interval", "param", "采集间隔", `(?m)^\s*interval\s*=\s*"([^"]+)"`, "", true),
	},
	"alloy": {
		reDef("remote_write", "nexthop", "下一跳（remote_write）", `(?m)^\s*url\s*=\s*"(https?://[^"]+)"`, "victoria-metrics", true),
	},
	"promtail": {
		reDef("push_url", "nexthop", "下一跳（Loki 推送）", `(?m)^\s*-\s*url:\s*(https?://\S+)`, "loki", true),
		reDef("listen", "listen", "监听端口", `(?m)^\s*http_listen_port:\s*(\d+)`, "", true),
		reDef("positions", "path", "位置文件", `(?m)^\s*filename:\s*(\S+)`, "", true),
		reDef("log_path", "param", "采集日志路径", `(?m)__path__:\s*(\S+)`, "", true),
	},
	"vmauth": {
		reDef("url_prefix", "nexthop", "下一跳（vmselect）", `(?m)^\s*url_prefix:\s*"?(https?://[^"\s]+)"?`, "vmselect", true),
	},
	"alertmanager": {
		reDef("resolve_timeout", "param", "消解超时", `(?m)^\s*resolve_timeout:\s*(\S+)`, "", true),
		reDef("group_wait", "param", "分组等待", `(?m)^\s*group_wait:\s*(\S+)`, "", true),
		reDef("group_interval", "param", "分组间隔", `(?m)^\s*group_interval:\s*(\S+)`, "", true),
		reDef("repeat_interval", "param", "重复通知间隔", `(?m)^\s*repeat_interval:\s*(\S+)`, "", true),
	},
	"loki": {
		reDef("listen", "listen", "监听端口", `(?m)^\s*http_listen_port:\s*(\d+)`, "", true),
		reDef("retention", "param", "保留周期", `(?m)^\s*retention_period:\s*(\S+)`, "", true),
		reDef("path_prefix", "path", "数据根目录", `(?m)^\s*path_prefix:\s*(\S+)`, "", true),
		reDef("chunks", "path", "块目录", `(?m)^\s*chunks_directory:\s*(\S+)`, "", true),
	},
	"pyroscope": {
		reDef("listen", "listen", "监听端口", `(?m)^\s*http_listen_port:\s*(\d+)`, "", true),
		reDef("storage", "path", "存储目录", `(?m)^\s*storage_prefix:\s*(\S+)`, "", true),
	},
	"grafana": {
		reDef("http_port", "listen", "HTTP 端口", `(?m)^http_port\s*=\s*(\d+)`, "", true),
		reDef("data", "path", "数据目录", `(?m)^data\s*=\s*(.+)$`, "", true),
		reDef("logs", "path", "日志目录", `(?m)^logs\s*=\s*(.+)$`, "", true),
		// 数据源关联（件⑩）：值不在 grafana.ini 里（走 provisioning 文件），
		// 模式按 provisioning YAML 的 url 行书写——ini 里命不中即缺席出面，
		// 面板只出关联勾选（与 vmagent remote_write 缺席出面同一口径）。
		reDef("ds_metrics_url", "nexthop", "数据源·指标（Prometheus）", `(?m)^\s*url:\s*(https?://\S+)`, "victoria-metrics", false),
		reDef("ds_logs_url", "nexthop", "数据源·日志（Loki）", `(?m)^\s*url:\s*(https?://\S+)`, "loki", false),
	},
	"snmp-exporter": {
		infoDef("mode", "工作模式", "被 vmagent 拉取采集，无主动下一跳（监听端口由部署模板定）"),
		reDef("community", "param", "默认 community · 模板值", `(?m)^\s*community:\s*(\S+)`, "", true),
	},
	"blackbox-exporter": {
		infoDef("mode", "工作模式", "被探测任务拉取，无主动下一跳（监听端口由部署模板定）"),
		reDef("timeout", "param", "探测超时 · 首模块", `(?m)^\s*timeout:\s*(\S+)`, "", true),
	},
	"ipmi-exporter": {
		infoDef("mode", "工作模式", "被 vmagent 拉取采集，无主动下一跳（监听端口由部署模板定）"),
		reDef("timeout", "param", "采集超时", `(?m)^\s*timeout:\s*(\S+)`, "", true),
	},
	"redfish-exporter": {
		infoDef("mode", "工作模式", "被 vmagent 拉取采集，无主动下一跳（监听端口由部署模板定）"),
		reDef("target_port", "param", "Redfish 目标端口", `(?m)^\s*port:\s*(\d+)`, "", true),
	},
	"syslog-ng": {
		infoDef("listen", "监听", "514（udp/tcp）、6514（syslog over TLS）"),
		reDef("archive", "path", "日志归档路径", `(?m)file\("([^"]+)"`, "", true),
	},
	"topology": {
		{ID: "devices", Kind: "target", Label: "采集目标设备", Pattern: `(?m)^\s*address:\s*(\S+)`, Multi: true},
	},
	"categraf": {},
}

var wizardFieldPatternCache = map[string]*regexp.Regexp{}

func wizardFieldPattern(def wizardFieldDef) *regexp.Regexp {
	if re, ok := wizardFieldPatternCache[def.ID+def.Pattern]; ok {
		return re
	}
	re, err := regexp.Compile(def.Pattern)
	if err != nil {
		return nil
	}
	wizardFieldPatternCache[def.ID+def.Pattern] = re
	return re
}

// extractWizardFields 从配置内容提取结构化字段（缺席即不出，不造假）。
// inPlan/instKeys 用于 nexthop/target 的目标三态判定。
func extractWizardFields(key, content string, inPlan, instKeys map[string]bool) []wizardFieldOut {
	defs := wizardFieldDefs[key]
	out := []wizardFieldOut{}
	for _, def := range defs {
		f := wizardFieldOut{ID: def.ID, Kind: def.Kind, Label: def.Label, TargetKey: def.TargetKey, Editable: def.Editable}
		if spec, ok := linkSpecFor(key, def.ID); ok {
			f.Linkable = true
			f.LinkMulti = spec.Multi
			f.LinkFlag = spec.Compose == "flag"
		}
		if def.Static != "" {
			f.Value = def.Static
			out = append(out, f)
			continue
		}
		re := wizardFieldPattern(def)
		if re == nil {
			continue
		}
		if def.Multi {
			ms := re.FindAllStringSubmatch(content, -1)
			if len(ms) == 0 {
				continue
			}
			vals := make([]string, 0, len(ms))
			for _, m := range ms {
				vals = append(vals, strings.TrimSpace(m[1]))
			}
			f.Value = strings.Join(vals, ", ")
			f.Editable = false
		} else {
			m := re.FindStringSubmatch(content)
			if m == nil {
				// 可关联字段缺席也出面（一键关联要能从零写入，如 vmagent 模板无
				// remote_write 段）：值为空，面板只出关联勾选、不出文本输入。
				if f.Linkable {
					out = append(out, f)
				}
				continue
			}
			f.Value = strings.TrimSpace(m[1])
		}
		if def.TargetKey != "" && (def.Kind == "nexthop" || def.Kind == "target") {
			switch {
			case inPlan[def.TargetKey]:
				f.TargetStatus = "in_plan"
			case instKeys[def.TargetKey]:
				f.TargetStatus = "existing"
			default:
				f.TargetStatus = "missing"
			}
		}
		out = append(out, f)
	}
	return out
}

// applyWizardField 按注册表模式把字段值回写进内容（只替换首个命中的捕获组）。
func applyWizardField(key, content, fieldID, value string) (string, bool) {
	for _, def := range wizardFieldDefs[key] {
		if def.ID != fieldID || !def.Editable || def.Static != "" || def.Multi {
			continue
		}
		re := wizardFieldPattern(def)
		if re == nil {
			return "", false
		}
		loc := re.FindStringSubmatchIndex(content)
		if loc == nil || len(loc) < 4 {
			return "", false
		}
		return content[:loc[2]] + value + content[loc[3]:], true
	}
	return "", false
}

type configApplyFieldRequest struct {
	ComponentKey string `json:"component_key"`
	Content      string `json:"content"`
	FieldID      string `json:"field_id"`
	Value        string `json:"value"`
}

// handleDeployPlanConfigApplyField 右侧面板改值回写：服务端按注册表模式替换，
// 返回新全文；前端把新全文放进编辑器后仍走草稿→校验通道落版（写链唯一）。
func (s *Server) handleDeployPlanConfigApplyField(c *gin.Context) {
	var req configApplyFieldRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		errBody(c, http.StatusBadRequest, "bad_request", "请求体不合法", nil)
		return
	}
	value := strings.TrimSpace(req.Value)
	if value == "" || len(value) > 512 || strings.ContainsAny(value, "\r\n") {
		errBody(c, http.StatusBadRequest, "bad_request", "字段值不合法（须非空、单行、≤512 字符）", nil)
		return
	}
	if _, ok := wizardFieldDefs[req.ComponentKey]; !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "该组件无字段登记", nil)
		return
	}
	next, ok := applyWizardField(req.ComponentKey, req.Content, req.FieldID, value)
	if !ok {
		errBody(c, http.StatusBadRequest, "bad_request", "字段在当前内容中不可回写（模式未命中或字段只读）", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"content": next})
}
