package api

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gokins/store"
)

// handleStaticReport 复用 Gokins 现有 HTTP 服务；不创建后台任务或常驻文件缓存。
func handleStaticReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/reports/"), "/", 2)
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	report, ok := store.GetStaticReport(parts[0])
	if !ok || report.Path == "" {
		http.NotFound(w, r)
		return
	}
	root, err := filepath.Abs(filepath.Clean(report.Path))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	rel := ""
	if len(parts) == 2 {
		rel = filepath.FromSlash(parts[1])
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	target, err := filepath.EvalSymlinks(filepath.Join(root, filepath.Clean(rel)))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	check, err := filepath.Rel(root, target)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	info, err := os.Stat(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
			return
		}
		index, indexErr := filepath.EvalSymlinks(filepath.Join(target, "index.html"))
		if indexErr == nil {
			indexRel, relErr := filepath.Rel(root, index)
			if relErr == nil && indexRel != ".." && !strings.HasPrefix(indexRel, ".."+string(filepath.Separator)) {
				if indexInfo, statErr := os.Stat(index); statErr == nil && !indexInfo.IsDir() {
					target, info = index, indexInfo
				} else {
					indexErr = os.ErrNotExist
				}
			} else {
				indexErr = os.ErrNotExist
			}
		}
		if indexErr != nil {
			if !report.Browse {
				http.NotFound(w, r)
				return
			}
			serveReportDirectory(w, r, target, parts[0], rel)
			return
		}
	}
	file, err := os.Open(target)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer file.Close()
	http.ServeContent(w, r, info.Name(), info.ModTime(), file)
}

func serveReportDirectory(w http.ResponseWriter, r *http.Request, dir, slug, rel string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	base := "/reports/" + url.PathEscape(slug) + "/"
	if rel != "" {
		base += escapeReportPath(filepath.ToSlash(rel)) + "/"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	fmt.Fprint(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>报告文件</title><style>body{font:14px system-ui;margin:40px auto;padding:0 18px;max-width:900px;color:#1e293b}h2{font-size:20px}a{display:block;padding:10px 12px;border-bottom:1px solid #e2e8f0;color:#2563eb;text-decoration:none}a:hover{background:#f8fafc}.muted{color:#94a3b8}</style><h2>报告文件</h2>`)
	if rel != "" {
		parent := path.Dir(filepath.ToSlash(rel))
		if parent == "." {
			parent = ""
		}
		parentURL := "/reports/" + url.PathEscape(slug) + "/"
		if parent != "" {
			parentURL += escapeReportPath(parent) + "/"
		}
		fmt.Fprintf(w, `<a href="%s">⬅ 返回上级目录</a>`, html.EscapeString(parentURL))
	}
	for _, entry := range entries {
		name := entry.Name()
		if name == "" || name == "." || name == ".." {
			continue
		}
		href := base + url.PathEscape(name)
		label := name
		if entry.IsDir() {
			href += "/"
			label += "/"
		}
		fmt.Fprintf(w, `<a href="%s">%s</a>`, html.EscapeString(href), html.EscapeString(label))
	}
	fmt.Fprint(w, `<p class="muted">由 Gokins 内置静态报告服务提供</p></html>`)
}

func escapeReportPath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}
