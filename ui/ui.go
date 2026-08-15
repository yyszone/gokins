package ui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html login.html settings.html notify.html assets/*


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

	// 映射设置
	mux.HandleFunc("/settings", func(w http.ResponseWriter, r *http.Request) {
		b, _ := UI.ReadFile("settings.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})

	// 映射通知页
	mux.HandleFunc("/notify", func(w http.ResponseWriter, r *http.Request) {
		b, _ := UI.ReadFile("notify.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})

	// 映射首页及所有二级任务 URL (例如 /获取电脑信息)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		b, _ := UI.ReadFile("index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
	})
}