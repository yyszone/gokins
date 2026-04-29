package main

import (
	"fmt"
	"gokins/api"
	"gokins/runner"
	"gokins/scheduler"
	"gokins/store"
	"gokins/ui"
	"log"
	"net/http"
)

func main() {
	// 1. 初始化执行引擎 (创建日志目录)
	runner.Init()

	// 2. 初始化数据存储 (加载 jobs 和 history)
	store.Init()

	// 3. 初始化定时调度器并推送任务
	scheduler.Init()
	scheduler.Reload()

	// 4. 注册路由
	mux := http.NewServeMux()
	api.RegisterRoutes(mux) // 后端 API
	ui.RegisterRoutes(mux)  // 前端 UI 

	// 5. 启动服务器
	port := "8080"
	fmt.Printf(`
========================================
🚀 Gokins V3 (单页应用版) 启动成功！
🌐 访问地址: http://localhost:%s
========================================
`, port)

	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatalf("服务器启动失败: %v", err)
	}
}