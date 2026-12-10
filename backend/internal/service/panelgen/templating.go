package panelgen

// templating.go —— Grafana 看板变量（ #3 变量链）。
//
// 模板看板逐级联动：设备变量（$device）→ 对象变量（$index，查询嵌
// $device，选设备后对象集随之收窄）→ 面板查询以 =~"$index" 跟随。
// 变量定义与下发端解耦：组装/下发只声明变量，链式求值由 Grafana 承担。

// TemplateVar 一个查询型模板变量。
type TemplateVar struct {
	Name       string
	Label      string
	Query      string
	Multi      bool
	IncludeAll bool
}

// ApplyTemplating 把变量链注入看板 JSON（templating.list）。
func ApplyTemplating(dash map[string]any, dsUID string, vars []TemplateVar) {
	list := make([]any, 0, len(vars))
	for _, v := range vars {
		list = append(list, map[string]any{
			"name":  v.Name,
			"label": v.Label,
			"type":  "query",
			"datasource": map[string]any{
				"type": "prometheus",
				"uid":  dsUID,
			},
			"query":        map[string]any{"query": v.Query, "refId": v.Name},
			"refresh":      2,
			"sort":         1,
			"multi":        v.Multi,
			"includeAll":   v.IncludeAll,
			"current":      map[string]any{},
			"hide":         0,
			"skipUrlSync":  false,
		})
	}
	dash["templating"] = map[string]any{"list": list}
}
