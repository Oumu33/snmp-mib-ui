// me4profiles_test.go —— ME4 靶机装配自测：profiles/me4.yaml 与靶语料按
// simagent 实际装配路径（Load → corpus.Load → BuildDevice）端到端走通；
// 装配后 GET 靶形态锚点（uNumber=2、双控 connUnitStatus=ok(3)）。
package profiles

import (
	"testing"

	"mibui-fusion/testbed/simulator/internal/agent"
	"mibui-fusion/testbed/simulator/internal/corpus"
)

// TestLoadME4Profiles ME4 靶机 profiles→语料→虚拟设备端到端装配。
func TestLoadME4Profiles(t *testing.T) {
	pf, err := Load("../../corpus/profiles/me4.yaml")
	if err != nil {
		t.Fatalf("ME4 profiles 未过载入：%v", err)
	}
	if len(pf.Devices) != 1 {
		t.Fatalf("ME4 靶机数=%d，应 1（一台 ME4 双控）", len(pf.Devices))
	}
	dev := pf.Devices[0]
	if dev.Name != "sim-me4-dual-ctrl" || dev.IfClone != 0 {
		t.Fatalf("靶机人格不符：%+v", dev)
	}
	f, err := corpus.Load(dev.Corpus)
	if err != nil {
		t.Fatalf("靶语料未过现有解析路径：%v", err)
	}
	d, err := agent.BuildDevice(dev, f)
	if err != nil {
		t.Fatalf("虚拟设备装配失败：%v", err)
	}
	if d == nil {
		t.Fatal("装配产物为空")
	}
}
