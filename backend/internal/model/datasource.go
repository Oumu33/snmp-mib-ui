package model

// datasource.go —— 数据源一等实体（0027，2026-11-25 用户拍板优先1）：
// vmagent remote_write、vmalert 数据源、grafana 数据源三处选择器统一的数据面
// 对端清单。两种来源：manual=用户手动登记的外部已有数据源；platform=平台
// 部署的实例自动登记（vmauth/VM 单机/Prometheus/victoria-logs/loki；集群成员口
// vmselect/vminsert/vmstorage 不登记——2026-11-29 数据面口径：集群对外只留
// vmauth 一个口，成员口不许成为可选数据源，），行由同步器按实例现状
// 维护，禁止手改/手删。
// 状态只由探活派生：unknown（未探，留灰）/up/down，不许手填涂绿。

const (
	DatasourceKindVictoriaMetrics = "victoriametrics"
	DatasourceKindPrometheus      = "prometheus"
	DatasourceKindVictoriaLogs    = "victoria-logs"
	DatasourceKindLoki            = "loki"

	DatasourceOriginManual   = "manual"
	DatasourceOriginPlatform = "platform"

	DatasourceStatusUnknown = "unknown"
	DatasourceStatusUp      = "up"
	DatasourceStatusDown    = "down"
)

// DatasourceKinds 全部合法类型（API 校验用）。
var DatasourceKinds = []string{
	DatasourceKindVictoriaMetrics, DatasourceKindPrometheus,
	DatasourceKindVictoriaLogs, DatasourceKindLoki,
}

// IsMetricsKind 指标类（有写入面/查询面区分）；日志类只有 base_url。
func IsMetricsKind(kind string) bool {
	return kind == DatasourceKindVictoriaMetrics || kind == DatasourceKindPrometheus
}

type Datasource struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	BaseURL      string `json:"base_url"`
	WriteURL     string `json:"write_url"`
	AuthType     string `json:"auth_type"` // none|basic|bearer
	CredentialID *int64 `json:"credential_id,omitempty"`
	Note         string `json:"note"`
	Origin       string `json:"origin"` // manual|platform
	InstanceID   *int64 `json:"instance_id,omitempty"`
	Status       string `json:"status"` // unknown|up|down
	LastProbeAt  int64  `json:"last_probe_at"`
	LastError    string `json:"last_error,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
	// 读时派生（不落库）：platform 行的宿主/实例状态展示
	InstanceHostName string `json:"instance_host_name,omitempty"`
	InstanceStatus   string `json:"instance_status,omitempty"`
}
