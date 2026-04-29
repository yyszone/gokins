package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"

	"gokins/api"
	"gokins/runner"
	"gokins/scheduler"
	"gokins/store"
	"gokins/ui"
)

func main() {
	// === 0. 初始化系统级日志 (记录程序本身的崩溃和运行情况) ===
	logFile, err := os.OpenFile("gokins_sys.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		fmt.Printf("无法创建系统日志文件: %v\n", err)
	} else {
		defer logFile.Close()
		// 同时输出到控制台和文件
		multiWriter := io.MultiWriter(os.Stdout, logFile)
		log.SetOutput(multiWriter)
		log.SetFlags(log.Ldate | log.Ltime | log.Lshortfile)
	}

	log.Println("=== 启动 Gokins 引擎 ===")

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
	log.Printf("Gokins 正在监听端口 :%s\n", port)

	if err := http.ListenAndServe(":"+port, mux); err != nil {
		log.Fatalf("服务器异常退出: %v", err)
	}
}