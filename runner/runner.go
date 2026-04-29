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
	cancelFunc = make(map[string]context.CancelFunc)
	mutex      sync.RWMutex
)

func Init() {
	os.MkdirAll(logsDir, 0755)
}

func Execute(job models.Job, params map[string]string) {
	mutex.Lock()
	if _, isRunning := cancelFunc[job.JobName]; isRunning {
		mutex.Unlock()
		return
	}

	buildID := store.GenerateBuildID(job.JobName)
	logFileName := filepath.Join(logsDir, fmt.Sprintf("%s_%d.log", job.JobName, buildID))

	record := models.BuildRecord{
		BuildID:   buildID,
		JobName:   job.JobName,
		StartTime: time.Now().Format("2006-01-02 15:04:05"),
		EndTime:   "", // 刚开始为空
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
		store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", time.Now().Format("2006-01-02 15:04:05"))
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

	env := os.Environ()
	env = append(env, "PYTHONUNBUFFERED=1")
	env = append(env, "FORCE_COLOR=1")
	for k, v := range params {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	cmd.Env = env

	stdoutPipe, _ := cmd.StdoutPipe()
	stderrPipe, _ := cmd.StderrPipe()

	logFile.WriteString(fmt.Sprintf("=== 🚀 开始构建: #%d ===\n", buildID))
	logFile.Sync()

	if err := cmd.Start(); err != nil {
		logFile.WriteString(fmt.Sprintf("\n=== ❌ 启动失败: %v ===", err))
		store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", time.Now().Format("2006-01-02 15:04:05"))
		return
	}

	var wg sync.WaitGroup
	wg.Add(2)
	streamLogger := func(r io.Reader) {
		defer wg.Done()
		buf := make([]byte, 1024)
		for {
			n, err := r.Read(buf)
			if n > 0 {
				logFile.Write(buf[:n])
				logFile.Sync()
			}
			if err != nil {
				break
			}
		}
	}
	go streamLogger(stdoutPipe)
	go streamLogger(stderrPipe)

	wg.Wait()
	err = cmd.Wait()

	// === 重点修改：记录执行完成时间 ===
	endTime := time.Now().Format("2006-01-02 15:04:05")

	if err != nil {
		if ctx.Err() == context.Canceled {
			logFile.WriteString("\n=== 🛑 任务被手动中断 ===")
			store.UpdateHistoryStatus(job.JobName, buildID, "ABORTED", endTime)
		} else {
			logFile.WriteString(fmt.Sprintf("\n=== ❌ 执行失败: %v ===", err))
			store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", endTime)
		}
	} else {
		logFile.WriteString("\n=== ✅ 执行成功 ===")
		store.UpdateHistoryStatus(job.JobName, buildID, "SUCCESS", endTime)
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
	if size > 1024*100 {
		start = size - 1024*100
	}
	file.Seek(start, 0)
	buf := new(bytes.Buffer)
	io.Copy(buf, file)
	return buf.String()
}