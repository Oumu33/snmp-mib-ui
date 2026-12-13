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
			"current":      currentFor(v),
			"hide":         0,
			"skipUrlSync":  false,
		})
	}
	dash["templating"] = map[string]any{"list": list}
}

func currentFor(v TemplateVar) map[string]any {
	if v.IncludeAll {
		return map[string]any{"selected": true, "text": []string{"All"}, "value": []string{"$__all"}}
	}
	return map[string]any{}
}

// DefaultVarChain 基准五级变量链：区域→角色→品牌→设备→接口，逐级联动、
// 默认 All 不收窄（标签缺失时变量为空集但 All 通配不拦数据）。
func DefaultVarChain() []TemplateVar {
	return []TemplateVar{
		{Name: "region", Label: "区域", Query: "label_values(up, region)", Multi: true, IncludeAll: true},
		{Name: "role", Label: "角色", Query: `label_values(up{region=~"$region"}, role)`, Multi: true, IncludeAll: true},
		{Name: "brand", Label: "品牌", Query: `label_values(up{region=~"$region",role=~"$role"}, brand)`, Multi: true, IncludeAll: true},
		{Name: "device", Label: "设备", Query: `label_values(ifHCInOctets{brand=~"$brand"}, device_name)`},
		{Name: "index", Label: "接口", Query: `label_values(ifHCInOctets{device_name="$device"}, ifName)`, Multi: true, IncludeAll: true},
	}
}
