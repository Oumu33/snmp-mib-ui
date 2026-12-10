package model

// component_link.go —— 组件一键关联（0024）：配置字段的对端不再手填地址，
// 从已部署组件勾选，平台拼地址、改写配置、落库成图。状态读时派生，不落库：
// active=快照与现行端点一致；stale=对端端点已变（换主机/换端口/重部署），
// 须重新保存关联；broken=对端实例已不存在。

const (
	LinkStatusActive = "active"
	LinkStatusStale  = "stale"
	LinkStatusBroken = "broken"

	EdgeOriginAssociation = "association"
)

type ComponentLink struct {
	ID                 int64  `json:"id"`
	SourceHostID       int64  `json:"source_host_id"`
	SourceComponentKey string `json:"source_component_key"`
	SourceInstanceID   *int64 `json:"source_instance_id,omitempty"`
	FieldID            string `json:"field_id"`
	// TargetKind 目标种类（0027 数据源统一）：instance=已部署实例（旧）；
	// datasource=数据源实体（新，三处选择器统一后新关联一律走它）。
	TargetKind         string `json:"target_kind"`
	TargetDatasourceID *int64 `json:"target_datasource_id,omitempty"`
	// CredentialID ：关联行直挂凭据（可空）——无数据源可依时的兜底事实源；
	// 渲染解析序为 行直挂 > 目标数据源凭据（见 deploy/link_auth.go）。
	CredentialID *int64 `json:"credential_id,omitempty"`
	TargetInstanceID   int64  `json:"target_instance_id"`
	TargetHostID       int64  `json:"target_host_id"`
	TargetComponentKey string `json:"target_component_key"`
	TargetEndpoint     string `json:"target_endpoint"` // 关联时刻快照 host:port
	RenderedURL        string `json:"rendered_url"`
	PriorValue         string `json:"-"`
	CreatedAt          int64  `json:"created_at"`
	UpdatedAt          int64  `json:"updated_at"`
	// 读时派生（不落库）
	Status           string `json:"status"` // active|stale|broken
	StaleReason      string `json:"stale_reason,omitempty"`
	TargetName       string `json:"target_name,omitempty"` // 展示名：数据源目标=数据源名称；实例目标=组件键
	TargetHostName   string `json:"target_host_name,omitempty"`
	CurrentEndpoint  string `json:"current_endpoint,omitempty"`
	TargetInstanceUp bool   `json:"target_instance_up"`
}
