package api

import (
	"strings"
	"testing"
)

// 第 5 步双视图「模板原文」数据源回归：占位符上下文渲染出未替换的模板形状，
// flags 只含产物中真实出现的占位符种类；无 Render 的描述符返回空。
func TestTemplateSourceOf(t *testing.T) {
	desc, ok := wizardDescriptorOf("victoria-metrics")
	if !ok {
		t.Fatal("victoria-metrics 描述符应存在")
	}
	src, flags := templateSourceOf("victoria-metrics", desc)
	if src == "" {
		t.Fatal("模板原文不应为空")
	}
	if !strings.Contains(src, "{{部署根目录}}") {
		t.Fatalf("模板原文应含部署根目录占位符，实际:\n%s", src)
	}
	if strings.Contains(src, "/opt/mibui") || strings.Contains(src, "127.0.0.1") && strings.Contains(src, "storageDataPath=127") {
		t.Fatalf("模板原文不应含已替换的真实值，实际:\n%s", src)
	}
	found := false
	for _, f := range flags {
		if f == "部署根目录" {
			found = true
		}
	}
	if !found {
		t.Fatalf("flags 应含「部署根目录」，实际 %v", flags)
	}

	// 集群型组件：nodes() 拼出的节点表应带主机地址占位符
	desc2, ok := wizardDescriptorOf("vminsert")
	if !ok {
		t.Fatal("vminsert 描述符应存在")
	}
	src2, flags2 := templateSourceOf("vminsert", desc2)
	if !strings.Contains(src2, "{{主机地址}}") {
		t.Fatalf("vminsert 模板原文应含主机地址占位符，实际:\n%s", src2)
	}
	found = false
	for _, f := range flags2 {
		if f == "主机地址" {
			found = true
		}
	}
	if !found {
		t.Fatalf("flags 应含「主机地址」，实际 %v", flags2)
	}

	// 无 Render 描述符 → 空（前端据此显示「后端暂未提供」）
	src3, flags3 := templateSourceOf("x", wizardConfigDescriptor{})
	if src3 != "" || flags3 != nil {
		t.Fatalf("无 Render 应返回空，实际 %q %v", src3, flags3)
	}
}
