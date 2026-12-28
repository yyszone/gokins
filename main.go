package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"gokins/api"
	"gokins/runner"
	"gokins/scheduler"
	"gokins/store"
	"gokins/ui"
)

func main() {
	if err := run(); err != nil {
		log.Printf("[Fatal] Gokins 退出: %v", err)
		os.Exit(1)
	}
}

func run() error {
	logFile, err := os.OpenFile(
		"gokins_sys.log",
		os.O_CREATE|os.O_WRONLY|os.O_APPEND,
		0666,
	)
	if err != nil {
		fmt.Printf("无法创建系统日志文件: %v\n", err)
	} else {
		defer logFile.Close()

		log.SetOutput(io.MultiWriter(os.Stdout, logFile))
		log.SetFlags(log.Ldate | log.Ltime | log.Lshortfile)
	}

	log.Println("=== 启动 Gokins 引擎 ===")

	// 1. 初始化执行引擎和存储。
	runner.Init()

	store.Init()
	store.InitSettings()
	store.InitNotify()

	// 2. 恢复上次异常退出的构建历史。
	runner.RecoverStaleBuilds()

	// 3. 暂存升级前保存的未来预约任务。
	//
	// RestoreQueue 只恢复到内存，不删除快照，也不启动 worker。
	// 必须等 Listener 创建成功后，才能调用 CommitQueueRestore。
	if err := runner.RestoreQueue(); err != nil {
		return fmt.Errorf("恢复任务队列失败: %w", err)
	}

	// 4. 注册 HTTP 路由。
	mux := http.NewServeMux()
	api.RegisterRoutes(mux)
	ui.RegisterRoutes(mux)

	handler := api.BasicAuth(mux)

	port := getEnvDefault("GOKINS_PORT", "8080")
	if err := os.Setenv("GOKINS_PORT", port); err != nil {
		return fmt.Errorf("设置 GOKINS_PORT 失败: %w", err)
	}

	user := getEnvDefault("GOKINS_USER", "yys")

	// 5. 创建 HTTP Listener。
	//
	// 此时只创建监听 Socket，不启动 HTTP Serve。
	// 如果监听失败，队列快照仍然保留。
	listener, activated, err := systemdListener()
	if err != nil {
		return fmt.Errorf("接管 systemd Socket 失败: %w", err)
	}

	if !activated {
		listener, err = net.Listen("tcp", ":"+port)
		if err != nil {
			return fmt.Errorf("监听端口 %s 失败: %w", port, err)
		}

		log.Printf("[HTTP] 独立监听模式，端口 :%s", port)
	} else {
		log.Printf("[HTTP] systemd Socket Activation 模式，端口 :%s", port)
	}

	// Listener 创建成功后，后续启动步骤失败时必须关闭它。
	listenerReady := true
	defer func() {
		if listenerReady {
			_ = listener.Close()
		}
	}()

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	// 6. 提前注册退出信号。
	//
	// 避免恢复队列和启动 Scheduler 期间收到 SIGTERM，
	// 却还没有建立信号处理。
	signalCtx, stopSignal := signal.NotifyContext(
		context.Background(),
		syscall.SIGINT,
		syscall.SIGTERM,
	)
	defer stopSignal()

	// 7. 正式提交队列恢复。
	//
	// 如果之前存在 queue.json：
	//   - 删除快照成功后，才启动恢复 worker。
	//   - 删除失败时，保留快照和 restorePending 状态。
	//
	// 如果不存在快照，CommitQueueRestore 是安全的空操作。
	if err := runner.CommitQueueRestore(); err != nil {
		return fmt.Errorf("提交任务队列恢复失败: %w", err)
	}

	log.Println("[Startup] 任务队列恢复提交完成")

	// 8. 队列恢复完成后，再启动 Cron。
	//
	// Cron 回调只负责 Enqueue，不等待构建任务执行。
	scheduler.Init()
	scheduler.Reload()

	log.Println("[Startup] Cron 调度器初始化完成")

	// 9. 启动 HTTP 服务。
	serverErr := make(chan error, 1)
	serveDone := make(chan struct{})

	go func() {
		defer close(serveDone)

		err := server.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}

		serverErr <- err
	}()

	// HTTP Serve 已经启动，Listener 的生命周期交给 Server。
	listenerReady = false

	fmt.Printf(`
========================================
🚀 Gokins 启动成功！
🌐 访问地址:  http://localhost:%s
🔐 Basic Auth: %s / ***
========================================
`, port, user)

	var runErr error

	select {
	case <-signalCtx.Done():
		log.Println("[Shutdown] 收到退出信号，开始优雅关闭")

	case err := <-serverErr:
		if err != nil {
			runErr = fmt.Errorf("HTTP 服务异常: %w", err)
			log.Printf("[Shutdown] %v", runErr)
		} else {
			log.Println("[Shutdown] HTTP 服务已停止，开始清理后台任务")
		}
	}

	// 无论收到退出信号还是 HTTP 服务异常，都执行统一清理。
	shutdownErr := gracefulShutdown(server, serveDone)

	return errors.Join(runErr, shutdownErr)
}

// gracefulShutdown 执行完整的优雅退出流程。
//
// 注意：
// 1. 不主动取消正在运行的构建任务。
// 2. 不调用 runner.Stop()。
// 3. 不修改 DAG 执行逻辑。
// 4. 未来预约任务保存到 queue.json，供下次启动恢复。
func gracefulShutdown(
	server *http.Server,
	serveDone <-chan struct{},
) error {
	var shutdownErrors []error

	// 1. 暂停 Cron，并等待已经启动的回调结束。
	log.Println("[Shutdown] 正在暂停 Cron 调度")

	if err := scheduler.PauseForMaintenanceAndWait(context.Background()); err != nil {
		shutdownErrors = append(
			shutdownErrors,
			fmt.Errorf("暂停 Cron 失败: %w", err),
		)
	}

	// 2. 冻结任务队列。
	//
	// 已经运行的任务不会被取消。
	runner.BeginMaintenance()

	log.Println("[Shutdown] 任务队列已进入维护模式")

	// 3. 关闭 HTTP 服务，停止接受新请求。
	httpCtx, httpCancel := context.WithTimeout(
		context.Background(),
		30*time.Second,
	)

	if err := server.Shutdown(httpCtx); err != nil {
		log.Printf("[Shutdown] HTTP 优雅关闭超时: %v", err)

		shutdownErrors = append(
			shutdownErrors,
			fmt.Errorf("HTTP 优雅关闭失败: %w", err),
		)

		// 只强制关闭 HTTP 连接，不取消后台构建任务。
		if closeErr := server.Close(); closeErr != nil {
			shutdownErrors = append(
				shutdownErrors,
				fmt.Errorf("关闭 HTTP 服务失败: %w", closeErr),
			)
		}
	} else {
		log.Println("[Shutdown] HTTP 请求已完成")
	}

	httpCancel()

	// 4. 等待 HTTP Serve goroutine 退出。
	select {
	case <-serveDone:
		log.Println("[Shutdown] HTTP Serve 已退出")

	case <-time.After(5 * time.Second):
		shutdownErrors = append(
			shutdownErrors,
			errors.New("等待 HTTP Serve 退出超时"),
		)
	}

	// 5. 等待运行中的任务和已经到期的预约任务自然完成。
	//
	// 未来预约任务不会阻塞这里。
	// 不主动取消正在执行的任务。
	log.Println("[Shutdown] 等待运行任务和已到期任务自然完成")

	if err := runner.WaitForMaintenance(context.Background()); err != nil {
		shutdownErrors = append(
			shutdownErrors,
			fmt.Errorf("等待任务队列排空失败: %w", err),
		)
	} else {
		log.Println("[Shutdown] 运行任务和已到期任务已全部完成")
	}

	// 6. 保存未来预约任务。
	if err := runner.SaveQueueSnapshot(); err != nil {
		shutdownErrors = append(
			shutdownErrors,
			fmt.Errorf("保存任务队列快照失败: %w", err),
		)
	} else {
		log.Println("[Shutdown] 未来预约任务已保存到 queue.json")
	}

	// 7. 同步刷新构建历史。
	if err := store.FlushHistory(); err != nil {
		shutdownErrors = append(
			shutdownErrors,
			fmt.Errorf("刷新构建历史失败: %w", err),
		)
	} else {
		log.Println("[Shutdown] 构建历史已完成落盘")
	}

	log.Println("[Shutdown] Gokins 主进程准备退出")

	return errors.Join(shutdownErrors...)
}

// systemdListener 接管 systemd socket activation 传入的监听 FD。
//
// systemd 约定：
// FD 3: 第一个监听 Socket
// LISTEN_PID: 当前进程 PID
// LISTEN_FDS: 传入的 FD 数量
//
// 当前只接受一个监听 Socket，避免错误接管其他 FD。
func systemdListener() (net.Listener, bool, error) {
	pidValue := strings.TrimSpace(os.Getenv("LISTEN_PID"))
	fdsValue := strings.TrimSpace(os.Getenv("LISTEN_FDS"))

	if pidValue == "" || fdsValue == "" {
		return nil, false, nil
	}

	pid, err := strconv.Atoi(pidValue)
	if err != nil {
		return nil, false, fmt.Errorf("LISTEN_PID 无效: %w", err)
	}

	if pid != os.Getpid() {
		return nil, false, nil
	}

	fds, err := strconv.Atoi(fdsValue)
	if err != nil {
		return nil, false, fmt.Errorf("LISTEN_FDS 无效: %w", err)
	}

	if fds != 1 {
		return nil, false, fmt.Errorf(
			"当前只支持一个监听 Socket，实际收到 %d 个 FD",
			fds,
		)
	}

	file := os.NewFile(uintptr(3), "systemd-listener")
	if file == nil {
		return nil, false, errors.New("无法读取 FD 3")
	}

	listener, err := net.FileListener(file)
	_ = file.Close()

	if err != nil {
		return nil, false, fmt.Errorf("转换监听 FD 失败: %w", err)
	}

	// 防止后续子进程意外继承旧激活环境。
	_ = os.Unsetenv("LISTEN_PID")
	_ = os.Unsetenv("LISTEN_FDS")
	_ = os.Unsetenv("LISTEN_FDNAMES")

	return listener, true, nil
}

func getEnvDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}

	return fallback
}
