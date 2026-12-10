package sshx

import (
	"context"
	"strings"
	"testing"
)

// 裸文件名（无目录部分）必须回协议错误，禁 slice panic
// （2026-11-26 第八轮复审活验实锤：snmp.yml 裸名曾 panic 击穿部署进程）。
func TestPutFileBareNameRejected(t *testing.T) {
	c := &Client{}
	err := c.PutFile(context.Background(), "snmp.yml", []byte("x"), 0o600)
	if err == nil {
		t.Fatal("裸文件名应报错")
	}
	if !strings.Contains(err.Error(), "目录") {
		t.Fatalf("错误应点明缺目录部分，得：%v", err)
	}
}
