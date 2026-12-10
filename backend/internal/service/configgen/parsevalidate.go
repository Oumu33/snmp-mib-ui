// parsevalidate.go —— 产物回读解析校验（指令项 1）：四引擎产物装配完成后按目标语法**回读解析**——
// snmp.yml 与 vmagent scrape 配置按 YAML 语法回读（gopkg.in/yaml.v3，种子同款依赖零新增下载），
// telegraf/categraf 采集配置按 TOML 语法回读（github.com/pelletier/go-toml/v2，原 indirect 依赖转直接，
// 模块缓存既有 v2.2.4，GOPROXY=off 零下载）。解析失败=版本禁落库（config_versions 只许存可解析产物；
// 生成前校验五项 P0 之外的最后闸门，在 CreateGeneratedVersion 之前硬性执行）。
// 语法之外同时断言各产物的顶层结构键——「语法合法但结构为空/缺段」的产物同样不许入库。
package configgen

import (
	"fmt"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
)

// ValidateArtifactParse 产物回读解析（engine→语法分派）。
// 通过=按目标语法可解析且顶层结构完整；失败返回 ValidationError{code=artifact_parse_failed}（422 出参）。
func ValidateArtifactParse(engine, content string) error {
	var err error
	switch engine {
	case model.GenEngineSnmpYml:
		err = parseSnmpYml(content)
	case model.GenEngineVMAgent:
		err = parseVMAgentScrape(content)
	case model.GenEngineTelegraf:
		err = parseTelegrafConf(content)
	case model.GenEngineCategraf:
		err = parseCategrafToml(content)
	case model.GenEngineVMAlert:
		err = parseVMAlertRules(content)
	case model.GenEnginePrometheusServer:
		err = parsePrometheusServerConfig(content)
	case model.GenEngineTemplateYAML:
		err = parseTemplateYAML(content)
	case model.GenEngineTemplateTOML:
		err = parseTemplateTOML(content)
	case model.GenEngineTemplateINI:
		err = parseTemplateINI(content)
	case model.GenEngineTemplateConf:
		err = parseTemplateNonEmpty(content)
	case model.GenEngineTemplateAlloy:
		err = parseTemplateAlloy(content)
	case model.GenEngineTemplateFlags:
		err = parseTemplateFlags(content)
	default:
		err = fmt.Errorf("未知引擎 %s（无回读解析规则）", engine)
	}
	if err != nil {
		return &ValidationError{Code: "artifact_parse_failed",
			Message: "产物回读解析失败：装配结果无法按目标语法回读——版本禁落库（config_versions 只许存可解析产物；修复生成链后再生成）",
			Details: []string{err.Error()}}
	}
	return nil
}

// parseSnmpYml snmp.yml 回读：YAML 顶层须有 auths（map）与 modules（map，非空）。
func parseSnmpYml(content string) error {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("YAML 解析失败: %w", err)
	}
	if len(doc) == 0 {
		return fmt.Errorf("YAML 解析结果为空文档")
	}
	for _, k := range []string{"auths", "modules"} {
		v, ok := doc[k]
		if !ok || v == nil {
			return fmt.Errorf("顶层缺少必需键 %s", k)
		}
		m, ok := v.(map[string]any)
		if !ok || len(m) == 0 {
			return fmt.Errorf("顶层键 %s 须为非空映射", k)
		}
	}
	return nil
}

// parseVMAgentScrape vmagent scrape 配置回读：YAML 顶层须有 global（map）与 scrape_configs（非空列表）。
func parseVMAgentScrape(content string) error {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("YAML 解析失败: %w", err)
	}
	if len(doc) == 0 {
		return fmt.Errorf("YAML 解析结果为空文档")
	}
	g, ok := doc["global"]
	if !ok {
		return fmt.Errorf("顶层缺少必需键 global")
	}
	if _, ok := g.(map[string]any); !ok {
		return fmt.Errorf("顶层键 global 须为映射")
	}
	sc, ok := doc["scrape_configs"]
	if !ok || sc == nil {
		return fmt.Errorf("顶层缺少必需键 scrape_configs")
	}
	list, ok := sc.([]any)
	if !ok || len(list) == 0 {
		return fmt.Errorf("scrape_configs 须为非空列表")
	}
	return nil
}

// parseTelegrafConf telegraf.conf 回读：TOML 顶层须有 inputs 与 outputs；inputs.snmp 或
// inputs.gnmi 至少一者非空（ZV392 包件三：telegraf-gnmi 载体产物以 [[inputs.gnmi]] 为主段，
// 与 telegraf 载体 SNMP 段共用同一回读闸——禁只认 snmp 把合法 gnmi 产物判败落不了库）。
func parseTelegrafConf(content string) error {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("TOML 解析失败: %w", err)
	}
	inputs, ok := doc["inputs"].(map[string]any)
	if !ok {
		return fmt.Errorf("顶层缺少必需键 [inputs]")
	}
	snmpOK := false
	if snmp, ok := inputs["snmp"].([]any); ok && len(snmp) > 0 {
		snmpOK = true
	}
	gnmiOK := false
	if gnmi, ok := inputs["gnmi"].([]any); ok && len(gnmi) > 0 {
		gnmiOK = true
	}
	if !snmpOK && !gnmiOK {
		return fmt.Errorf("[[inputs.snmp]] / [[inputs.gnmi]] 至少一者须为非空列表（telegraf 载体产 SNMP 段、telegraf-gnmi 载体产 gNMI 段——同一回读闸）")
	}
	if _, ok := doc["outputs"].(map[string]any); !ok {
		return fmt.Errorf("顶层缺少必需键 [outputs]（pull/push 两型各有输出段）")
	}
	return nil
}

// parseCategrafToml categraf snmp.toml 回读：TOML 顶层须有 instances（非空列表；[[instances]] 数组表）。
func parseCategrafToml(content string) error {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("TOML 解析失败: %w", err)
	}
	inst, ok := doc["instances"].([]any)
	if !ok || len(inst) == 0 {
		return fmt.Errorf("[[instances]] 须为非空列表（插件配置主段）")
	}
	return nil
}

// parseVMAlertRules vmalert 规则文件回读（round12 14.1 增补引擎）：YAML 顶层须有 groups（非空列表），
// 每组有 name 与非空 rules，每条规则有 alert|record（互斥）与非空 expr——结构缺失=版本禁落库。
// 指标/标签绑定校验归 alertbinding.go（同层、共用校验报告；两者都过才许落版本）。
func parseVMAlertRules(content string) error {
	if _, err := parseVMAlertRuleDoc(content); err != nil {
		return err
	}
	return nil
}

// —— 向导模板版格式级回读（H9）：只验格式可解析与非空，不冒充五引擎的结构断言 ——

// parseTemplateYAML YAML 模板：须可解析且为非空文档。
func parseTemplateYAML(content string) error {
	var doc any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("YAML 解析失败: %w", err)
	}
	if doc == nil {
		return fmt.Errorf("YAML 解析结果为空文档")
	}
	return nil
}

// parseTemplateTOML TOML 模板（telegraf 系）：须可按 TOML 解析。
func parseTemplateTOML(content string) error {
	var doc map[string]any
	if err := toml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("TOML 解析失败: %w", err)
	}
	if len(doc) == 0 {
		return fmt.Errorf("TOML 解析结果为空文档")
	}
	return nil
}

// parseTemplateINI INI 模板（grafana.ini）：须非空且至少含一个 [节]。
func parseTemplateINI(content string) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("INI 内容为空")
	}
	for _, ln := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(ln), "[") {
			return nil
		}
	}
	return fmt.Errorf("INI 缺少 [节] 头")
}

// parseTemplateNonEmpty 通用文本模板（syslog-ng.conf 等专有语法）：仅验非空
// （专有语法解析归组件本体，平台不另造第二套解析器——如实登记口径）。
func parseTemplateNonEmpty(content string) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("内容为空")
	}
	return nil
}

// parseTemplateAlloy Alloy（River 语法）模板：非空且花括号配平。
func parseTemplateAlloy(content string) error {
	if strings.TrimSpace(content) == "" {
		return fmt.Errorf("内容为空")
	}
	depth := 0
	for _, r := range content {
		switch r {
		case '{':
			depth++
		case '}':
			depth--
			if depth < 0 {
				return fmt.Errorf("River 花括号不配平")
			}
		}
	}
	if depth != 0 {
		return fmt.Errorf("River 花括号不配平")
	}
	return nil
}

// prometheusServerTopKeys Prometheus 本体配置顶层字段全集（Prometheus 3.x
// configuration file 顶层键；vmagent 的 prometheus.yml 走 promscrape 口径不在此列）。
var prometheusServerTopKeys = map[string]bool{
	"global": true, "alerting": true, "rule_files": true,
	"scrape_configs": true, "scrape_config_files": true,
	"remote_write": true, "remote_read": true,
	"storage": true, "query": true, "runtime": true, "tracing": true,
}

// parsePrometheusServerConfig prometheus-server.yml 回读：YAML 须可解析为 map、
// 顶层键全部属本体字段全集、已知段的结构形态合法（global/storage/query=map、
// rule_files/remote_write/remote_read=列表、scrape_configs=带 job_name 的 map 列表、
// alerting=map）。结构性错误带 line N: 前缀（configedit lineNoOf 据此定位行号）。
func parsePrometheusServerConfig(content string) error {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		return fmt.Errorf("YAML 解析失败: %w", err)
	}
	if len(doc) == 0 {
		return fmt.Errorf("Prometheus 本体配置为空（无任何顶层段）")
	}
	keyLine := func(key string) int {
		for i, ln := range strings.Split(content, "\n") {
			t := strings.TrimRight(ln, " \t\r")
			if strings.HasPrefix(t, key+":") {
				return i + 1
			}
		}
		return 0
	}
	for key, val := range doc {
		if !prometheusServerTopKeys[key] {
			return fmt.Errorf("line %d: 顶层字段 %q 不是 Prometheus 本体配置字段（本体顶层仅许 global/alerting/rule_files/scrape_configs/scrape_config_files/remote_write/remote_read/storage/query/runtime/tracing；抓取配置请走 vmagent 的 prometheus.yml）", keyLine(key), key)
		}
		switch key {
		case "global", "storage", "query", "runtime", "alerting", "tracing":
			if _, ok := val.(map[string]any); !ok {
				return fmt.Errorf("line %d: 顶层段 %s 须为 map 形态", keyLine(key), key)
			}
		case "rule_files", "remote_write", "remote_read", "scrape_config_files":
			if _, ok := val.([]any); !ok {
				return fmt.Errorf("line %d: 顶层段 %s 须为列表形态", keyLine(key), key)
			}
		case "scrape_configs":
			items, ok := val.([]any)
			if !ok {
				return fmt.Errorf("line %d: 顶层段 scrape_configs 须为列表形态", keyLine(key))
			}
			for _, it := range items {
				m, ok := it.(map[string]any)
				if !ok {
					return fmt.Errorf("line %d: scrape_configs 条目须为 map 形态", keyLine(key))
				}
				if _, ok := m["job_name"]; !ok {
					return fmt.Errorf("line %d: scrape_configs 条目缺 job_name", keyLine(key))
				}
			}
		}
	}
	return nil
}

// parseTemplateFlags 参数清单模板：一行一个 -flag[=value]，# 开头为注释行。
func parseTemplateFlags(content string) error {
	n := 0
	for i, ln := range strings.Split(content, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if !strings.HasPrefix(t, "-") {
			return fmt.Errorf("第 %d 行不是旗标行（须以 - 开头）: %s", i+1, t)
		}
		n++
	}
	if n == 0 {
		return fmt.Errorf("参数清单无任何旗标行")
	}
	return nil
}
