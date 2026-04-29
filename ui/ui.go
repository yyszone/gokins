package ui

import (
	"embed"
	"io/fs"
	"net/http"
)

// 把 index.html 和整个 assets 目录及其子文件都打包进执行文件
//go:embed index.html assets/*
var UI embed.FS

func RegisterRoutes(mux *http.ServeMux) {
	// 1. 映射静态资源目录 (例如访问 /assets/style.css 会读入这里)
	assetsFs, _ := fs.Sub(UI, "assets")
	mux.Handle("/assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(assetsFs))))

	// 2. 映射首页
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := UI.ReadFile("index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})
}