package api

// webstatic.go —— 单容器部署的静态 UI 托管：MIBUI_WEB_ROOT 指向前端构建产物
// 目录时，非 /api 的 GET 请求先找真实文件、找不到回退 index.html（SPA 路由）。
// 未设该环境变量时行为不变（前后端分离部署）。

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
)

// WebRoot 前端静态目录（空=不托管）。
func WebRoot() string { return os.Getenv("MIBUI_WEB_ROOT") }

// serveWebStatic 在 NoRoute 中尝试托管静态文件；已处理返回 true。
func serveWebStatic(c *gin.Context) bool {
	root := WebRoot()
	if root == "" || c.Request.Method != http.MethodGet {
		return false
	}
	p := c.Request.URL.Path
	if strings.HasPrefix(p, "/api/") || p == "/api" {
		return false
	}
	clean := filepath.Clean("/" + p)
	full := filepath.Join(root, clean)
	if fi, err := os.Stat(full); err == nil && !fi.IsDir() {
		c.File(full)
		return true
	}
	index := filepath.Join(root, "index.html")
	if _, err := os.Stat(index); err == nil {
		c.File(index)
		return true
	}
	return false
}
