package deploy

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"mibui-fusion/backend/internal/model"
)

// F-C1：prometheus 模板兜底内容与向导模板同文——自抓 localhost:9090、全局 15s。
func TestInstallDefaultConfigPrometheus(t *testing.T) {
	fileName, content, ok := installDefaultConfig("prometheus")
	if !ok {
		t.Fatalf("prometheus 应有模板兜底")
	}
	if fileName != "prometheus-server.yml" {
		t.Fatalf("兜底文件名应为 prometheus-server.yml，实得 %s", fileName)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("兜底内容须为合法 YAML: %v", err)
	}
	if !strings.Contains(content, `job_name: "prometheus"`) || !strings.Contains(content, "localhost:9090") {
		t.Fatalf("兜底内容须含自抓 job（prometheus/localhost:9090）")
	}
	if !strings.Contains(content, "scrape_interval: 15s") {
		t.Fatalf("兜底内容须含全局 15s 抓取间隔")
	}
	if _, _, ok := installDefaultConfig("victoria-metrics"); ok {
		t.Fatalf("无模板组件不应有兜底（不替未知组件编造配置）")
	}
	if ref, ok := fallbackConfigRef("prometheus"); !ok || ref.FilePath != "prometheus-server.yml" || ref.ConfigVersionID != 0 {
		t.Fatalf("兜底合成引用应为版本 0 + 登记文件名，实得 %+v ok=%v", ref, ok)
	}
}

// F-C1：docker 挂载源——携版本引用时按版本目标登记名；无版本引用时 prometheus
// 按模板兜底路径（落盘步已先行）；无模板组件仍无挂载。
func TestDockerConfigRemoteFallback(t *testing.T) {
	e := NewEngine(engineTestDB(t), nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	plan := &model.OrderTargetPlan{Configs: map[string]model.ConfigPayloadRef{}}
	got := e.dockerConfigRemote(plan, "prometheus")
	if got != "/opt/mibui-testbed/etc/prometheus/prometheus-server.yml" {
		t.Fatalf("prometheus 无版本引用时挂载源应为兜底路径，实得 %q", got)
	}
	if got := e.dockerConfigRemote(plan, "victoria-metrics"); got != "" {
		t.Fatalf("无模板组件挂载源应为空，实得 %q", got)
	}
}

// F-C1：stepDeployConfig 无版本引用时——文件不在即渲染模板落盘（0644+哈希对账，
// 回执带 template_fallback）；文件已在即不覆盖、只认配置在场。
func TestStepDeployConfigTemplateFallback(t *testing.T) {
	ctx := context.Background()
	e := NewEngine(engineTestDB(t), nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	plan := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, Configs: map[string]model.ConfigPayloadRef{}}
	o := &model.DeployOrder{ID: 9001}
	s := &model.OrderStep{ComponentKey: "prometheus"}

	// ① 文件不在 → 落盘模板
	ch := &dispatchFakeChannel{files: map[string]string{}}
	receipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, 0)
	if err != nil {
		t.Fatalf("文件不在时兜底落盘应成功: %v", err)
	}
	var det map[string]any
	if err := json.Unmarshal(receipt, &det); err != nil {
		t.Fatalf("回执须为 JSON: %v", err)
	}
	if det["template_fallback"] != true || det["remote_path"] != "/opt/mibui-testbed/etc/prometheus/prometheus-server.yml" {
		t.Fatalf("兜底回执须带 template_fallback 与兜底路径，实得 %v", det)
	}
	landed, ok := ch.files["/opt/mibui-testbed/etc/prometheus/prometheus-server.yml"]
	if !ok || !strings.Contains(landed, `job_name: "prometheus"`) {
		t.Fatalf("模板内容应已落盘，实得在场=%v", ok)
	}

	// ② 文件已在（遗留内容）→ 不覆盖
	legacy := "global:\n  scrape_interval: 30s\n"
	ch2 := &dispatchFakeChannel{files: map[string]string{
		"/opt/mibui-testbed/etc/prometheus/prometheus-server.yml": legacy,
	}}
	receipt2, err := e.stepDeployConfig(ctx, ch2, o, plan, s, 0)
	if err != nil {
		t.Fatalf("文件已在时应成功认在场: %v", err)
	}
	var det2 map[string]any
	_ = json.Unmarshal(receipt2, &det2)
	if det2["template_fallback"] != true {
		t.Fatalf("已在场回执亦应标 template_fallback，实得 %v", det2)
	}
	if ch2.files["/opt/mibui-testbed/etc/prometheus/prometheus-server.yml"] != legacy {
		t.Fatalf("已在场文件不许被模板覆盖")
	}

	// ③ 无模板组件 → 沿用旧口径跳过
	s3 := &model.OrderStep{ComponentKey: "victoria-metrics"}
	receipt3, err := e.stepDeployConfig(ctx, ch, o, plan, s3, 0)
	if err != nil {
		t.Fatalf("无模板组件跳过不应报错: %v", err)
	}
	var det3 map[string]any
	_ = json.Unmarshal(receipt3, &det3)
	if det3["template_fallback"] == true {
		t.Fatalf("无模板组件不许标 template_fallback，实得 %v", det3)
	}
}

// staleGnmiFallbackRender new123 世代 gnmi 兜底渲染的逐字原文——取自 Rocky
// 实机文件 /opt/mibui-testbed/etc/telegraf-gnmi/telegraf-gnmi.conf
// （md5 1cd9481c3ea6d68d4d8fc8c258efe0bd，542 字节；单 688/695 实证样本）。
const staleGnmiFallbackRender = "# telegraf-gnmi.conf —— mibui-fusion 平台模板默认版（部署向导生成）\n" +
	"# 无写入关联首装兜底：仅 outputs.prometheus_client（:9274/metrics，供探活与 vmagent 抓取），无 inputs.gnmi 段。\n" +
	"# 设备 gNMI 订阅须经「配置生成」页正式生成（inputs.gnmi 按设备 gNMI 订阅档案逐台生成）；本模板只保进程起得来、不进崩溃循环。\n" +
	"[agent]\n  interval = \"60s\"\n  flush_interval = \"10s\"\n  omit_hostname = true\n\n" +
	"[[outputs.prometheus_client]]\n  listen = \":9274\"\n  path = \"/metrics\"\n"

// F-V3 复判（单 688）：旧版兜底渲染（带平台模板标记、缺 inputs 段）已在
// 主机时，stepDeployConfig 必须刷新为现行模板——旧口径「文件已在不覆盖」
// 致 new123 的坏兜底在 new124 修复后仍逐字不变、容器照旧 no inputs。
// 无标记的操作者自备文件仍永不覆盖（TestStepDeployConfigTemplateFallback ②）。
func TestStepDeployConfigRefreshesStaleTemplateRender(t *testing.T) {
	// 样本须与 真机 实机文件逐字一致（md5 钉死防重构漂移）。
	sum := md5.Sum([]byte(staleGnmiFallbackRender))
	if hex.EncodeToString(sum[:]) != "1cd9481c3ea6d68d4d8fc8c258efe0bd" {
		t.Fatalf("旧兜底样本须与 真机 实机文件 md5 一致，实得 %s", hex.EncodeToString(sum[:]))
	}
	ctx := context.Background()
	e := NewEngine(engineTestDB(t), nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	plan := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, Configs: map[string]model.ConfigPayloadRef{}}
	o := &model.DeployOrder{ID: 9002}
	s := &model.OrderStep{ComponentKey: "telegraf-gnmi"}
	remote := "/opt/mibui-testbed/etc/telegraf-gnmi/telegraf-gnmi.conf"

	// 旧版兜底渲染原文（new123 世代：只有 outputs、无 inputs，带平台标记）
	stale := staleGnmiFallbackRender
	ch := &dispatchFakeChannel{files: map[string]string{remote: stale}}
	receipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, 0)
	if err != nil {
		t.Fatalf("旧模板刷新应成功: %v", err)
	}
	var det map[string]any
	if err := json.Unmarshal(receipt, &det); err != nil {
		t.Fatalf("回执须为 JSON: %v", err)
	}
	if det["template_refreshed"] != true {
		t.Fatalf("旧模板渲染应被刷新（template_refreshed=true），实得 %v", det)
	}
	landed := ch.files[remote]
	if !strings.Contains(landed, "[[inputs.internal]]") {
		t.Fatalf("刷新后内容须含现行模板的 [[inputs.internal]]，实得:\n%s", landed)
	}

	// 已是现行模板 → 不重写（哈希一致认在场，template_refreshed 不出现）
	_, current, _ := installDefaultConfig("telegraf-gnmi")
	ch2 := &dispatchFakeChannel{files: map[string]string{remote: current}}
	receipt2, err := e.stepDeployConfig(ctx, ch2, o, plan, s, 0)
	if err != nil {
		t.Fatalf("现行模板在场应成功: %v", err)
	}
	var det2 map[string]any
	_ = json.Unmarshal(receipt2, &det2)
	if det2["template_refreshed"] == true {
		t.Fatalf("现行模板在场不许标 refreshed，实得 %v", det2)
	}
	if ch2.files[remote] != current {
		t.Fatalf("现行模板在场不许改动内容")
	}
}

// F-V3 二次打回（单 695）：在管判据须以激活版本为准——目标行仅含
// draft/generated 版、无激活版本时不治理主机现况，刷新照常；一旦有
// 激活版本在管同路径文件，刷新即被拦。样本取 真机 实机行：实例 24
// （telegraf-gnmi@3）目标行 80（file_path telegraf-gnmi.conf）。
func TestStepDeployConfigRefreshManagedGuard(t *testing.T) {
	ctx := context.Background()
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	plan := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, Configs: map[string]model.ConfigPayloadRef{}}
	o := &model.DeployOrder{ID: 9003}
	s := &model.OrderStep{ComponentKey: "telegraf-gnmi"}
	remote := "/opt/mibui-testbed/etc/telegraf-gnmi/telegraf-gnmi.conf"
	now := time.Now().UnixMilli()
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,status,created_at,updated_at)
		VALUES(3,'rhel-host','192.0.2.120','up',?,?)`, now, now); err != nil {
		t.Fatalf("主机行: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO components(id,key,name,origin,category,tier,created_at)
		VALUES(1,'telegraf-gnmi','telegraf-gnmi','seed','collector','standard',?)`, now); err != nil {
		t.Fatalf("组件行: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO component_instances(id,component_id,host_id,name,status,created_at,updated_at)
		VALUES(24,1,3,'telegraf-gnmi','undeployed',?,?)`, now, now); err != nil {
		t.Fatalf("实例行: %v", err)
	}
	// 目标行 80：仅登记文件名、无激活版本（Rocky 实机形态）
	if _, err := db.Exec(`INSERT INTO config_targets(id,instance_id,carrier,file_path,format,active_version_id,created_at,updated_at)
		VALUES(80,24,'component_instance','telegraf-gnmi.conf','conf',NULL,?,?)`, now, now); err != nil {
		t.Fatalf("目标行: %v", err)
	}
	// ① 无激活版本（仅草稿版）→ 刷新照常
	if _, err := db.Exec(`INSERT INTO config_versions(id,target_id,version_no,origin,content,content_hash,status,created_at)
		VALUES(204,80,2,'generated','draft','x','draft',?)`, now); err != nil {
		t.Fatalf("草稿版: %v", err)
	}
	ch := &dispatchFakeChannel{files: map[string]string{remote: staleGnmiFallbackRender}}
	receipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, 3)
	if err != nil {
		t.Fatalf("无激活版本时刷新应成功: %v", err)
	}
	var det map[string]any
	_ = json.Unmarshal(receipt, &det)
	if det["template_refreshed"] != true {
		t.Fatalf("无激活版本的目标行不许拦刷新，实得 %v", det)
	}
	// ② 激活版本在管 → 刷新被拦、文件原样
	if _, err := db.Exec(`UPDATE config_targets SET active_version_id=204 WHERE id=80`); err != nil {
		t.Fatalf("激活版本: %v", err)
	}
	ch2 := &dispatchFakeChannel{files: map[string]string{remote: staleGnmiFallbackRender}}
	receipt2, err := e.stepDeployConfig(ctx, ch2, o, plan, s, 3)
	if err != nil {
		t.Fatalf("在管时应成功认在场: %v", err)
	}
	var det2 map[string]any
	_ = json.Unmarshal(receipt2, &det2)
	if det2["template_refreshed"] == true {
		t.Fatalf("激活版本在管时不许刷新，实得 %v", det2)
	}
	if ch2.files[remote] != staleGnmiFallbackRender {
		t.Fatalf("在管时文件不许改动")
	}
}

// F-V2：vmauth 兜底是主机相关模板——默认后端=目标主机单节点 VM（:8428），
// 未认证用户仅可查询；无主机 IP 时不渲染（不许落 127.0.0.1 假默认）。
func TestInstallDefaultConfigVMAuth(t *testing.T) {
	fileName, content, ok := installDefaultConfigForHost("vmauth", "192.0.2.120")
	if !ok {
		t.Fatalf("vmauth 有主机 IP 时应有模板兜底")
	}
	if fileName != "vmauth.yml" {
		t.Fatalf("兜底文件名应为 vmauth.yml，实得 %s", fileName)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("兜底内容须为合法 YAML: %v", err)
	}
	if !strings.Contains(content, "http://192.0.2.120:8428/") {
		t.Fatalf("兜底内容须含目标主机单节点 VM 后端，实得:\n%s", content)
	}
	if strings.Contains(content, "127.0.0.1") {
		t.Fatalf("兜底内容不许含 127.0.0.1 假默认")
	}
	if !strings.Contains(content, "unauthorized_user") {
		t.Fatalf("兜底内容须用 unauthorized_user（未认证仅可查询）")
	}
	if _, _, ok := installDefaultConfigForHost("vmauth", ""); ok {
		t.Fatalf("无主机 IP 时 vmauth 不许有兜底")
	}
	if _, _, ok := installDefaultConfig("vmauth"); ok {
		t.Fatalf("静态模板不许覆盖 vmauth（主机相关，须走 ForHost）")
	}
	if ref, ok := fallbackConfigRef("vmauth"); !ok || ref.FilePath != "vmauth.yml" || ref.ConfigVersionID != 0 {
		t.Fatalf("vmauth 兜底合成引用应为版本 0 + vmauth.yml，实得 %+v ok=%v", ref, ok)
	}
}

// F-V2：stepDeployConfig 对 vmauth——主机管理 IP 进兜底内容，落盘路径即挂载源；
// 无主机时不渲染、不落盘（沿用旧口径跳过，不许带假默认旗标起容器）。
func TestStepDeployConfigVMAuthFallback(t *testing.T) {
	ctx := context.Background()
	db := engineTestDB(t)
	e := NewEngine(db, nil, nil, nil, EngineConfig{DeployRoot: "/opt/mibui-testbed"})
	now := int64(1796660000000)
	if _, err := db.Exec(`INSERT INTO hosts(id,name,mgmt_ip,ssh_port,ssh_user,status,created_at,updated_at) VALUES(3,'rhel-host','192.0.2.120',22,'mibdeploy','reachable',` + strconv.FormatInt(now, 10) + `,` + strconv.FormatInt(now, 10) + `)`); err != nil {
		t.Fatalf("插主机: %v", err)
	}
	plan := &model.OrderTargetPlan{OrderType: model.OrderTypeInstall, HostIDs: []int64{3}, Configs: map[string]model.ConfigPayloadRef{}}
	o := &model.DeployOrder{ID: 9002}
	s := &model.OrderStep{ComponentKey: "vmauth"}
	ch := &dispatchFakeChannel{files: map[string]string{}}
	receipt, err := e.stepDeployConfig(ctx, ch, o, plan, s, 3)
	if err != nil {
		t.Fatalf("vmauth 兜底落盘应成功: %v", err)
	}
	var det map[string]any
	if err := json.Unmarshal(receipt, &det); err != nil {
		t.Fatalf("回执须为 JSON: %v", err)
	}
	if det["template_fallback"] != true || det["remote_path"] != "/opt/mibui-testbed/etc/vmauth/vmauth.yml" {
		t.Fatalf("vmauth 兜底回执须带 template_fallback 与兜底路径，实得 %v", det)
	}
	landed, ok := ch.files["/opt/mibui-testbed/etc/vmauth/vmauth.yml"]
	if !ok || !strings.Contains(landed, "http://192.0.2.120:8428/") {
		t.Fatalf("vmauth 模板内容应已落盘且含主机后端，实得在场=%v", ok)
	}
	// docker 挂载源与 systemd 旗标同指兜底路径（F-V2 的 -auth.config 由此带上）。
	if got := e.dockerConfigRemote(plan, "vmauth"); got != "/opt/mibui-testbed/etc/vmauth/vmauth.yml" {
		t.Fatalf("vmauth 挂载源应为兜底路径，实得 %q", got)
	}
}

// F-V3：telegraf-gnmi/telegraf 最小可跑兜底——仅 outputs.prometheus_client，
// inputs 只有内建的 inputs.internal（无 inputs 段 telegraf 拒绝启动，复判）；
// 探活口与向导模板 pull 段同口（gnmi :9274、telegraf :9273）。
func TestInstallDefaultConfigTelegrafGnmi(t *testing.T) {
	fileName, content, ok := installDefaultConfig("telegraf-gnmi")
	if !ok || fileName != "telegraf-gnmi.conf" {
		t.Fatalf("telegraf-gnmi 应有兜底 telegraf-gnmi.conf，实得 %s ok=%v", fileName, ok)
	}
	if !strings.Contains(content, "[[outputs.prometheus_client]]") || !strings.Contains(content, `listen = ":9274"`) {
		t.Fatalf("gnmi 兜底须含 prometheus_client :9274，实得:\n%s", content)
	}
	if !strings.Contains(content, "[[inputs.internal]]") {
		t.Fatalf("gnmi 兜底须含 inputs.internal（无 inputs telegraf 拒绝启动），实得:\n%s", content)
	}
	if strings.Contains(content, "[[inputs.gnmi]]") || strings.Contains(content, "[[inputs.snmp]]") {
		t.Fatalf("gnmi 兜底不许含 inputs.gnmi/inputs.snmp（订阅须经配置生成正式生成）")
	}
	fileName2, content2, ok2 := installDefaultConfig("telegraf")
	if !ok2 || fileName2 != "telegraf.conf" {
		t.Fatalf("telegraf 应有兜底 telegraf.conf，实得 %s ok=%v", fileName2, ok2)
	}
	if !strings.Contains(content2, `listen = ":9273"`) {
		t.Fatalf("telegraf 兜底须含 prometheus_client :9273，实得:\n%s", content2)
	}
	if !strings.Contains(content2, "[[inputs.internal]]") {
		t.Fatalf("telegraf 兜底须含 inputs.internal，实得:\n%s", content2)
	}
	if ref, ok := fallbackConfigRef("telegraf-gnmi"); !ok || ref.FilePath != "telegraf-gnmi.conf" {
		t.Fatalf("gnmi 兜底合成引用应为 telegraf-gnmi.conf，实得 %+v ok=%v", ref, ok)
	}
}

// F-V4：alertmanager 模板兜底——默认配置与向导模板同文（默认路由 + default 接收方），
// 文件名 alertmanager.yml；无配置安装不再崩溃（缺文件即 crash-loop，单 657）。
func TestInstallDefaultConfigAlertmanager(t *testing.T) {
	fileName, content, ok := installDefaultConfig("alertmanager")
	if !ok || fileName != "alertmanager.yml" {
		t.Fatalf("alertmanager 应有兜底 alertmanager.yml，实得 %s ok=%v", fileName, ok)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatalf("兜底内容须为合法 YAML: %v", err)
	}
	if !strings.Contains(content, "resolve_timeout: 5m") || !strings.Contains(content, "receiver: default") {
		t.Fatalf("兜底内容须含默认路由（resolve_timeout/receiver default），实得:\n%s", content)
	}
	if !strings.Contains(content, "- name: default") {
		t.Fatalf("兜底内容须含 default 接收方，实得:\n%s", content)
	}
	if ref, ok := fallbackConfigRef("alertmanager"); !ok || ref.FilePath != "alertmanager.yml" {
		t.Fatalf("alertmanager 兜底合成引用应为 alertmanager.yml，实得 %+v ok=%v", ref, ok)
	}
}

// F-V5：alloy 兜底是主机相关模板——run 的位置参数即配置文件路径，内容与向导模板
// 同文（日志 + 自抓 + remote_write 指目标主机单节点 VM :8428）；无主机 IP 时
// 不渲染（不许落 127.0.0.1 假默认）。
func TestInstallDefaultConfigAlloy(t *testing.T) {
	fileName, content, ok := installDefaultConfigForHost("alloy", "192.0.2.151")
	if !ok || fileName != "config.alloy" {
		t.Fatalf("alloy 有主机 IP 时应有兜底 config.alloy，实得 %s ok=%v", fileName, ok)
	}
	if !strings.Contains(content, `logging {`) || !strings.Contains(content, `prometheus.exporter.self "default"`) {
		t.Fatalf("alloy 兜底须含 logging 与自抓导出器，实得:\n%s", content)
	}
	if !strings.Contains(content, "http://192.0.2.151:8428/api/v1/write") {
		t.Fatalf("alloy 兜底 remote_write 须指目标主机单节点 VM，实得:\n%s", content)
	}
	if !strings.Contains(content, `prometheus.scrape "self"`) {
		t.Fatalf("alloy 兜底须含自抓 scrape，实得:\n%s", content)
	}
	if strings.Contains(content, "127.0.0.1") {
		t.Fatalf("alloy 兜底内容不许含 127.0.0.1 假默认")
	}
	if _, _, ok := installDefaultConfigForHost("alloy", ""); ok {
		t.Fatalf("无主机 IP 时 alloy 不许有兜底")
	}
	if _, _, ok := installDefaultConfig("alloy"); ok {
		t.Fatalf("静态模板不许覆盖 alloy（主机相关，须走 ForHost）")
	}
	if ref, ok := fallbackConfigRef("alloy"); !ok || ref.FilePath != "config.alloy" {
		t.Fatalf("alloy 兜底合成引用应为 config.alloy，实得 %+v ok=%v", ref, ok)
	}
}
