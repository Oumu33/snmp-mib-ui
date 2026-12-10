package deploy

// filemode_test.go ——  落盘权限判定钉子：凭据承载判定必须看引用态
// 内容（回填后内容无 cred:// 字面）；元数据标记与内容依据任一命中即 0600。

import "testing"

func TestFileModeForContent(t *testing.T) {
	if got := FileModeForContent(false, "plain: true\n"); got != 0o644 {
		t.Fatalf("无凭据内容应 0644，得 %04o", got)
	}
	if got := FileModeForContent(false, "basic_auth_pass = \"cred://19#pass\"\n"); got != 0o600 {
		t.Fatalf("引用态含 cred:// 应 0600，得 %04o", got)
	}
	if got := FileModeForContent(true, "plain: true\n"); got != 0o600 {
		t.Fatalf("元数据标记凭据承载应 0600，得 %04o", got)
	}
	// 回填态（明文口令、无 cred:// 字面、无标记）按现行口径为 0644——
	// 调用方必须传引用态内容，此用例钉住该契约边界。
	if got := FileModeForContent(false, "basic_auth_pass = \"s3cret\"\n"); got != 0o644 {
		t.Fatalf("回填态无标记应 0644（契约：调用方传引用态），得 %04o", got)
	}
}
