package ui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html login.html assets/*
var UI embed.FS

func RegisterRoutes(mux *http.ServeMux) {
	// 映射静态资源
	assetsFs, _ := fs.Sub(UI, "assets")
	mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFs))))

	// 映射登录页
	mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
		b, _ := UI.ReadFile("login.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})

	// 映射首页 (所有非 API/Assets 路径尝试返回首页，交给前端路由或直接重定向)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		b, _ := UI.ReadFile("index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})
}