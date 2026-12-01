package transport

// 本文件负责：前台和管理端静态文件托管及 SPA 路由回退。

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// NotFoundHandler 在启用静态目录后处理页面及文档；API 和探针路径不回退为 SPA 页面。
// API 路径始终返回接口错误，不用页面 HTML 掩盖接口不存在。
func (a *API) NotFoundHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fallback := a.ErrorHandler(http.StatusNotFound, "接口不存在")
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) ||
			r.URL.Path == "/api" ||
			strings.HasPrefix(r.URL.Path, "/api/") ||
			r.URL.Path == "/healthz" ||
			r.URL.Path == "/readyz" {
			fallback.ServeHTTP(w, r)
			return
		}
		if a.serveDocs(w, r) {
			return
		}

		root := a.Config.SiteDir
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "admin" || strings.HasPrefix(path, "admin/") {
			root = a.Config.AdminDir
			path = strings.TrimPrefix(strings.TrimPrefix(path, "admin"), "/")
		}
		if root == "" {
			fallback.ServeHTTP(w, r)
			return
		}

		for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
			if part == ".." || strings.Contains(part, ":") || strings.HasPrefix(part, ".") {
				fallback.ServeHTTP(w, r)
				return
			}
		}

		base, err := filepath.EvalSymlinks(root)
		if err != nil {
			fallback.ServeHTTP(w, r)
			return
		}
		base, err = filepath.Abs(base)
		if err != nil {
			fallback.ServeHTTP(w, r)
			return
		}

		candidate := filepath.Join(base, filepath.FromSlash(path))
		stat, err := os.Stat(candidate)
		if err != nil || stat.IsDir() {
			if filepath.Ext(path) != "" {
				fallback.ServeHTTP(w, r)
				return
			}
			candidate = filepath.Join(base, "index.html")
		}

		// 解析符号链接后再次检查目录边界，单纯清理 ../ 不能阻止链接指向目录外。
		actual, err := filepath.EvalSymlinks(candidate)
		if err != nil {
			fallback.ServeHTTP(w, r)
			return
		}
		relative, err := filepath.Rel(base, actual)
		if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			fallback.ServeHTTP(w, r)
			return
		}

		f, err := os.Open(actual)
		if err != nil {
			fallback.ServeHTTP(w, r)
			return
		}
		defer func() { _ = f.Close() }()

		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			fallback.ServeHTTP(w, r)
			return
		}

		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeContent(w, r, info.Name(), info.ModTime(), f)
	})
}
