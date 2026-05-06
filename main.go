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
	// 0. 初始化系统级日志
	logFile, err := os.OpenFile("gokins_sys.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		fmt.Printf("无法创建系统日志文件: %v\n", err)
	} else {
		defer logFile.Close()
		multiWriter := io.MultiWriter(os.Stdout, logFile)
		log.SetOutput(multiWriter)
		log.SetFlags(log.Ldate | log.Ltime | log.Lshortfile)
	}

	log.Println("=== 启动 Gokins 引擎 ===")

	// 1. 初始化执行引擎
	runner.Init()
	
	// 2. 初始化数据存储
	store.Init()
	// 2.1
	runner.RecoverStaleBuilds()  // 清理重启前滞留的 RUNNING 构建（依赖 store 已加载数据）
	store.InitSettings()         // 初始化设置
	store.InitNotify()  // 初始化通知
	// 3. 初始化定时调度器
	scheduler.Init()
	scheduler.Reload()

	// 4. 注册路由
	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	ui.RegisterRoutes(mux)

	// 5. ★ 包裹 Basic Auth 中间件
	// 凭据通过环境变量配置，默认 admin / gokins123
	// /api/webhook 路径自动跳过（由 Job 的 WebhookToken 独立验证）
	authedHandler := api.BasicAuth(mux)

	port := getEnvDefault("GOKINS_PORT", "8080")  // ★ 原来是硬编码 "8080"

	// 启动前注入，让 runner 能读到
	os.Setenv("GOKINS_PORT", port)
	
	user := getEnvDefault("GOKINS_USER", "admin")
	fmt.Printf(`
========================================
🚀 Gokins 启动成功！
🌐 访问地址:  http://localhost:%s
🔐 Basic Auth: %s / ***
   (可通过环境变量 GOKINS_USER / GOKINS_PASS 修改)
========================================
`, port, user)

	log.Printf("Gokins 正在监听端口 :%s\n", port)
	if err := http.ListenAndServe(":"+port, authedHandler); err != nil {
		log.Fatalf("服务器异常退出: %v", err)
	}
}

func getEnvDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

