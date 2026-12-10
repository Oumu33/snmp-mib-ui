package deploy

import "testing"

// HasCredRefs 与回填同尺：只有 cred://<id> 记法本体算引用；注释里只提及
// cred:// 字面（无 id）不算——防纯说明内容被误判凭据承载、落盘误收 0600。
func TestHasCredRefsMatchesRefGrammarOnly(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    bool
	}{
		{"真实引用", "community = cred://20", true},
		{"带槽位引用", "auth_pass = cred://7#auth", true},
		{"注释提及字面", "# 凭据走 cred:// 引用，通道层回填后落盘", false},
		{"英文注释提及", "# credentials are injected via cred:// references", false},
		{"只有协议头无 id", "see cred:// for details", false},
		{"普通内容", "global:\n  scrape_interval: 120s", false},
	}
	for _, c := range cases {
		if got := HasCredRefs(c.content); got != c.want {
			t.Errorf("%s: HasCredRefs(%q) = %v, want %v", c.name, c.content, got, c.want)
		}
	}
}

// FileModeForContent：元数据标记仍恒 0600；内容级判定只认真引用。
func TestFileModeForContentCommentMentionStays0644(t *testing.T) {
	if got := FileModeForContent(false, "# cred:// 引用说明\nkey = value"); got != 0o644 {
		t.Errorf("注释提及被误判: mode = %o, want 644", got)
	}
	if got := FileModeForContent(false, "community = cred://20"); got != 0o600 {
		t.Errorf("真引用未收紧: mode = %o, want 600", got)
	}
	if got := FileModeForContent(true, "plain content"); got != 0o600 {
		t.Errorf("元数据标记未生效: mode = %o, want 600", got)
	}
	if got := FileModeForContent(false, "plain content"); got != 0o644 {
		t.Errorf("普通内容: mode = %o, want 644", got)
	}
}
