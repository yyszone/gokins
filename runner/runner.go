package runner

import (
	"bytes"
	"context"
	"fmt"
	"gokins/models"
	"gokins/store"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const logsDir = "logs"

var (
	cancelFunc = make(map[string]context.CancelFunc) // jobName -> cancel
	mutex      sync.RWMutex
)

func Init() {
	os.MkdirAll(logsDir, 0755)
}

func Execute(job models.Job, params map[string]string) {
	mutex.Lock()
	if _, isRunning := cancelFunc[job.JobName]; isRunning {
		mutex.Unlock()
		return // 防止重复运行
	}

	buildID := store.GenerateBuildID(job.JobName)
	logFileName := filepath.Join(logsDir, fmt.Sprintf("%s_%d.log", job.JobName, buildID))

	record := models.BuildRecord{
		BuildID:   buildID,
		JobName:   job.JobName,
		StartTime: time.Now().Format("2006-01-02 15:04:05"),
		Status:    "RUNNING",
		LogFile:   logFileName,
	}
	store.AddHistory(record)

	ctx, cancel := context.WithCancel(context.Background())
	cancelFunc[job.JobName] = cancel
	mutex.Unlock()

	defer func() {
		mutex.Lock()
		delete(cancelFunc, job.JobName)
		mutex.Unlock()
	}()

	logFile, err := os.Create(logFileName)
	if err != nil {
		store.UpdateHistoryStatus(job.JobName, buildID, "FAILED")
		return
	}
	defer logFile.Close()

	script := strings.Join(job.ExecuteShell, "\n")
	for k, v := range params {
		script = strings.ReplaceAll(script, fmt.Sprintf("${%s}", k), v)
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		tmpBat := filepath.Join(os.TempDir(), fmt.Sprintf("%s.bat", time.Now().UnixNano()))
		os.WriteFile(tmpBat, []byte(script), 0755)
		defer os.Remove(tmpBat)
		cmd = exec.CommandContext(ctx, "cmd.exe", "/C", tmpBat)
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-c", script)
	}

	// ==========================================
	// 核心黑科技：强制注入环境变量，防止程序输出缓冲
	// ==========================================
	env := os.Environ()
	// 1. 强制 Python 实时输出日志
	env = append(env, "PYTHONUNBUFFERED=1")
	// 2. 强制 Node.js 等程序在写入文件时依然保留带颜色的日志
	env = append(env, "FORCE_COLOR=1") 
	
	for k, v := range params {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	cmd.Env = env

	// ==========================================
	// 核心黑科技 2：使用管道读取并强制 Sync 刷入硬盘
	// ==========================================
	stdoutPipe, _ := cmd.StdoutPipe()
	stderrPipe, _ := cmd.StderrPipe()

	logFile.WriteString(fmt.Sprintf("=== 🚀 开始构建: #%d ===\n", buildID))
	logFile.Sync() // 立即刷入硬盘

	// 启动命令
	if err := cmd.Start(); err != nil {
		logFile.WriteString(fmt.Sprintf("\n=== ❌ 启动失败: %v ===", err))
		store.UpdateHistoryStatus(job.JobName, buildID, "FAILED")
		return
	}

	// 创建一个多路复用器，把标准输出和错误输出实时写入文件并同步磁盘
	var wg sync.WaitGroup
	wg.Add(2)
	
	streamLogger := func(r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 1024)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				logFile.Write(buf[:n])
				logFile.Sync() // 强制将刚才收到的日志立刻刷入磁盘！
			}
			if err != nil {
				break
			}
		}
	}

	go streamLogger(stdoutPipe)
	go streamLogger(stderrPipe)

	// 等待日志读取完毕和命令执行结束
	wg.Wait()
	err = cmd.Wait()

	if err != nil {
		if ctx.Err() == context.Canceled {
			logFile.WriteString("\n=== 🛑 任务被手动中断 ===")
			store.UpdateHistoryStatus(job.JobName, buildID, "ABORTED")
		} else {
			logFile.WriteString(fmt.Sprintf("\n=== ❌ 执行失败: %v ===", err))
			store.UpdateHistoryStatus(job.JobName, buildID, "FAILED")
		}
	} else {
		logFile.WriteString("\n=== ✅ 执行成功 ===")
		store.UpdateHistoryStatus(job.JobName, buildID, "SUCCESS")
	}
	logFile.Sync()
}

func Stop(jobName string) {
	mutex.RLock()
	defer mutex.RUnlock()
	if cancel, ok := cancelFunc[jobName]; ok {
		cancel()
	}
}

func IsRunning(jobName string) bool {
	mutex.RLock()
	defer mutex.RUnlock()
	_, ok := cancelFunc[jobName]
	return ok
}

func ReadLog(jobName string, buildID int) string {
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "暂无日志或日志文件丢失"
	}
	file, err := os.Open(record.LogFile)
	if err != nil {
		return "无法读取日志文件"
	}
	defer file.Close()

	stat, _ := file.Stat()
	size := stat.Size()
	start := int64(0)
	if size > 1024*100 { // 最多读取最后 100KB
		start = size - 1024*100
	}
	file.Seek(start, 0)
	buf := new(bytes.Buffer)
	io.Copy(buf, file)
	return buf.String()
}