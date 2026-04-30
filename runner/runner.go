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
	"syscall"
	
)

const logsDir = "logs"

var (
	cancelFunc = make(map[string]context.CancelFunc)
	runningCmds = make(map[string]*exec.Cmd)  // 正在运行的命令
	jobQueues  sync.Map // 每个 Job 独立的执行锁，实现排队
	logCache   sync.Map // 日志 LRU 缓存 map[string]logCacheEntry
	mutex      sync.RWMutex
)

type logCacheEntry struct {
	Size    int64
	Content string
}

func Init() {
	os.MkdirAll(logsDir, 0755)
}

// getJobLock 获取某个任务专属的排队锁
func getJobLock(jobName string) *sync.Mutex {
	v, _ := jobQueues.LoadOrStore(jobName, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// Execute 异步执行，同名任务会自动排队
func Execute(job models.Job, params map[string]string) {
	go func() {
		lock := getJobLock(job.JobName)
		lock.Lock()
		defer lock.Unlock()

		buildID := store.NextBuildID(job.JobName)
		jobLogDir := filepath.Join(logsDir, job.JobName)
		if err := os.MkdirAll(jobLogDir, 0755); err != nil {
			fmt.Printf("无法创建日志目录: %v\n", err)
			return
		}

		logFileName := filepath.Join(jobLogDir, fmt.Sprintf("%d.log", buildID))

		record := models.BuildRecord{
			BuildID:   buildID,
			JobName:   job.JobName,
			StartTime: time.Now().Unix(),
			Status:    "RUNNING",
			LogFile:   logFileName,
		}
		store.AddHistory(record)

		ctx, cancel := context.WithCancel(context.Background())
		mutex.Lock()
		cancelFunc[job.JobName] = cancel
		
		mutex.Unlock()

		defer func() {
			mutex.Lock()
			delete(cancelFunc, job.JobName)
			delete(runningCmds, job.JobName) // 删除正在运行的命令
			mutex.Unlock()
		}()

		logFile, err := os.Create(logFileName)
		if err != nil {
    		store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", time.Now().Unix()) // 改为 Unix()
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
			cmd = exec.Command("cmd.exe", "/C", tmpBat) // ✅ Windows 用 cmd.exe

		} else {
			cmd = exec.Command("bash", "-c", script)           // ✅ 不用 CommandContext
    		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // ✅ 仅 Linux/Mac
		}
		
		gokinsURL := fmt.Sprintf("http://localhost:%s", os.Getenv("GOKINS_PORT"))
		env := os.Environ()
		env = append(env, "PYTHONUNBUFFERED=1", "FORCE_COLOR=1")
		env = append(env, fmt.Sprintf("BUILD_NUMBER=%d", buildID))  // ★
		env = append(env, fmt.Sprintf("JOB_NAME=%s", job.JobName))  // ★
		env = append(env, fmt.Sprintf("GOKINS_URL=%s", gokinsURL))           // ★
		user := os.Getenv("GOKINS_USER") 
		if user == "" { user = "yys" }
		pass := os.Getenv("GOKINS_PASS") 
		if pass == "" { pass = "123456" }
		env = append(env, fmt.Sprintf("GOKINS_USER=%s", user))
		env = append(env, fmt.Sprintf("GOKINS_PASS=%s", pass))

		for k, v := range params {
			env = append(env, fmt.Sprintf("%s=%s", k, v))
		}

		mutex.Lock()
		runningCmds[job.JobName] = cmd
		mutex.Unlock()
		
		cmd.Env = env

		stdoutPipe, _ := cmd.StdoutPipe()
		stderrPipe, _ := cmd.StderrPipe()

		logFile.WriteString(fmt.Sprintf("=== 📜 执行命令 ===\n%s\n===================\n\n", script))
		logFile.Sync()

		if err := cmd.Start(); err != nil {
			logFile.WriteString(fmt.Sprintf("\n=== ❌ 启动失败: %v ===", err))
			store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", time.Now().Unix())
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

		endTime := time.Now().Unix()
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
	}()
}

func Stop(jobName string) {
    mutex.Lock()
    cancel, hasCancel := cancelFunc[jobName]
    cmd, hasCmd := runningCmds[jobName]
    mutex.Unlock()

    // 标记 context 为 Canceled（保证结束后写 ABORTED 状态）
    if hasCancel {
        cancel()
    }

    // 杀整个进程组（负 PID = 进程组）
    if hasCmd && cmd.Process != nil {
        pgid := cmd.Process.Pid
        // 先 SIGTERM，给子进程清理机会
        syscall.Kill(-pgid, syscall.SIGTERM)
        // 3 秒后强制 SIGKILL，确保彻底结束
        go func() {
            time.Sleep(3 * time.Second)
            syscall.Kill(-pgid, syscall.SIGKILL)
        }()
    }
}

func IsRunning(jobName string) bool {
	mutex.RLock()
	_, hasCancel := cancelFunc[jobName]
	cmd, hasCmd := runningCmds[jobName]
	mutex.RUnlock()

	if !hasCancel {
		return false
	}
	// 进程已退出（cmd.Wait 还没返回时 ProcessState 为 nil，已退出则非 nil）
	if hasCmd && cmd.ProcessState != nil {
		return false
	}
	return true
}
// ReadLog 高性能带 LRU 缓存的读取（供历史 build 查询使用）
func ReadLog(jobName string, buildID int) string {
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "暂无日志或日志文件丢失"
	}

	stat, err := os.Stat(record.LogFile)
	if err != nil {
		return "无法读取日志文件"
	}

	// 尝试读缓存
	if cached, ok := logCache.Load(record.LogFile); ok {
		entry := cached.(logCacheEntry)
		if entry.Size == stat.Size() {
			return entry.Content
		}
	}

	file, err := os.Open(record.LogFile)
	if err != nil {
		return "无法打开日志文件"
	}
	defer file.Close()

	size := stat.Size()
	start := int64(0)
	if size > 1024*100 {
		start = size - 1024*100
	}
	file.Seek(start, 0)
	buf := new(bytes.Buffer)
	io.Copy(buf, file)
	content := buf.String()

	logCache.Store(record.LogFile, logCacheEntry{Size: size, Content: content})

	return content
}

// ReadLogFrom 从指定 offset 增量读取日志，供 SSE 推送使用
// 返回：新增内容字符串 + 新的文件偏移量
// 若文件无更新则返回 ("", offset)，零内存分配
func ReadLogFrom(jobName string, buildID int, offset int64) (string, int64) {
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "", offset
	}

	file, err := os.Open(record.LogFile)
	if err != nil {
		return "", offset
	}
	defer file.Close()

	stat, err := file.Stat()
	if err != nil || stat.Size() <= offset {
		return "", offset
	}

	if _, err = file.Seek(offset, io.SeekStart); err != nil {
		return "", offset
	}

	buf := new(bytes.Buffer)
	io.Copy(buf, file)
	return buf.String(), stat.Size()
}

