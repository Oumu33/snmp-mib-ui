package panelgen

import (
	"encoding/json"
	"strings"
	"testing"
)

//  #3 变量链注入：设备→对象逐级联动（对象查询嵌 $device）。
func TestApplyTemplatingChain(t *testing.T) {
	dash := map[string]any{"title": "t"}
	ApplyTemplating(dash, "ds1", []TemplateVar{
		{Name: "device", Label: "设备", Query: "label_values(ifHCInOctets, device_name)"},
		{Name: "index", Label: "对象", Multi: true, IncludeAll: true,
			Query: `label_values(hwEntityOpticalTxPower{device_name="$device"}, entPhysicalName)`},
	})
	raw, _ := json.Marshal(dash)
	s := string(raw)
	for _, want := range []string{
		`"name":"device"`, `"name":"index"`,
		`label_values(hwEntityOpticalTxPower{device_name=\"$device\"}, entPhysicalName)`,
		`"multi":true`, `"includeAll":true`, `"uid":"ds1"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("templating JSON 缺 %s", want)
		}
	}
}
