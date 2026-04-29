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

// 获取某个任务专属的排队锁
func getJobLock(jobName string) *sync.Mutex {
	v, _ := jobQueues.LoadOrStore(jobName, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// Execute 异步执行，同名任务会自动排队
func Execute(job models.Job, params map[string]string) {
	go func() {
		// 1. 获取任务锁（实现同任务排队机制）
		lock := getJobLock(job.JobName)
		lock.Lock()
		defer lock.Unlock()

		// 2. 加锁后获取唯一 BuildID (保证绝对原子性)
		buildID := store.NextBuildID(job.JobName)
		jobLogDir := filepath.Join(logsDir, job.JobName) // 例如 logs/test-job
				err := os.MkdirAll(jobLogDir, 0755)             // 递归创建文件夹
				if err != nil {
					fmt.Printf("无法创建日志目录: %v\n", err)
					return
				}
				
		// 修改日志文件路径：logs/任务名/序号.log
		logFileName := filepath.Join(jobLogDir, fmt.Sprintf("%d.log", buildID))

		record := models.BuildRecord{
			BuildID:   buildID,
			JobName:   job.JobName,
			StartTime: time.Now().Format("2006-01-02 15:04:05"),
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
		env = append(env, "PYTHONUNBUFFERED=1", "FORCE_COLOR=1")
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
	}()
}

func Stop(jobName string) {
	mutex.RLock()
	defer mutex.RUnlock()
	if cancel, ok := cancelFunc[jobName]; ok {
		cancel() // 只中断当前正在执行的进程，队列里的下一个会自动开始
	}
}

func IsRunning(jobName string) bool {
	mutex.RLock()
	defer mutex.RUnlock()
	_, ok := cancelFunc[jobName]
	return ok
}

// ReadLog 高性能带 LRU 缓存的读取
func ReadLog(jobName string, buildID int) string {
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "暂无日志或日志文件丢失"
	}

	stat, err := os.Stat(record.LogFile)
	if err != nil {
		return "无法读取日志文件"
	}

	// 1. 尝试读缓存 (如果文件大小没变，直接返回内存数据，消除每秒读取的 IO)
	if cached, ok := logCache.Load(record.LogFile); ok {
		entry := cached.(logCacheEntry)
		if entry.Size == stat.Size() {
			return entry.Content
		}
	}

	// 2. 文件有更新，重新读取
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

	// 3. 写入缓存
	logCache.Store(record.LogFile, logCacheEntry{Size: size, Content: content})

	return content
}