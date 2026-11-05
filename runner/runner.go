package runner

import (
	"bytes"
	"context"
	"fmt"
	"gokins/models"
	"gokins/store"
	"gokins/notify"   
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
)

const logsDir = "logs"

var (
	cancelFunc  = make(map[string]context.CancelFunc)
	runningCmds = make(map[string]*exec.Cmd)
	jobQueues   sync.Map
	logCache    sync.Map
	mutex       sync.RWMutex
)

type logCacheEntry struct {
	Size    int64
	Content string
}

func Init() {
	os.MkdirAll(logsDir, 0755)
}

func getJobLock(jobName string) *sync.Mutex {
	v, _ := jobQueues.LoadOrStore(jobName, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// safeLogWriter 并发安全的日志写入器，防止多个 DAG 子任务日志混叠
type safeLogWriter struct {
	mu   sync.Mutex
	file *os.File
}

func (s *safeLogWriter) WriteLine(prefix, content string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.WriteString(fmt.Sprintf("[%s] %s\n", prefix, content))
	// s.file.Sync()
}

func (s *safeLogWriter) WriteRaw(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.file.Write(data)
	// s.file.Sync()
}


// Execute 异步执行，同名任务自动排队
func Execute(job models.Job, params map[string]string) {
	go func() {
		lock := getJobLock(job.JobName)
		lock.Lock()
		defer lock.Unlock()

		// ── 初始化构建记录 ──────────────────────────────────────────
		buildID := store.NextBuildID(job.JobName)
		jobLogDir := filepath.Join(logsDir, job.JobName)
		if err := os.MkdirAll(jobLogDir, 0755); err != nil {
			fmt.Printf("无法创建日志目录: %v\n", err)
			return
		}
		logFileName := filepath.Join(jobLogDir, fmt.Sprintf("%d.log", buildID))

		// ★ 打开日志文件（本次构建唯一入口）
		logFile, err := os.OpenFile(logFileName, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
		if err != nil {
			fmt.Printf("无法创建日志文件: %v\n", err)
			return
		}
		defer logFile.Close()

		safeLog := &safeLogWriter{file: logFile}

		store.AddHistory(models.BuildRecord{
			BuildID:   buildID,
			JobName:   job.JobName,
			StartTime: time.Now().Unix(),
			Status:    "RUNNING",
			LogFile:   logFileName,
		})
		
		notify.Dispatch(job.JobName, buildID, notify.EventStart, "") // ★ 任务开始通知
		store.RecordBuildStart(job.JobName)    

		// ── Context & 取消 ──────────────────────────────────────────
		var ctx context.Context
		var cancel context.CancelFunc
		timeoutMins := store.GetJobTimeout(job.JobName)
		if timeoutMins > 0 {
			ctx, cancel = context.WithTimeout(context.Background(), time.Duration(timeoutMins)*time.Minute)
			safeLog.WriteLine("SYSTEM", fmt.Sprintf("⏱ 已启用任务超时控制限制，最大运行时间: %d 分钟", timeoutMins))
		} else {
			ctx, cancel = context.WithCancel(context.Background())
		}
		mutex.Lock()
		cancelFunc[job.JobName] = cancel
		mutex.Unlock()

		defer func() {
			mutex.Lock()
			delete(cancelFunc, job.JobName)
			delete(runningCmds, job.JobName)
			mutex.Unlock()
			cancel()
		}()

		// ── ★ 1. 深度解析参数 (自动解包 Environment 类型的多行 KEY=VALUE) ───
		envMap := make(map[string]string)

		// A. 遍历 Job 配置的 Parameters
		for _, p := range job.Parameters {
			val, exists := params[p.Name]
			if !exists || val == "" {
				val = p.DefaultValue
			}

			// 如果是 Environment 类型，按行拆解 KEY=VALUE
			if p.Type == "Environment" {
				lines := strings.Split(val, "\n")
				for _, line := range lines {
					line = strings.TrimSpace(line)
					if line == "" || strings.HasPrefix(line, "#") {
						continue // 过滤空行与 # 开头的注释
					}
					parts := strings.SplitN(line, "=", 2)
					if len(parts) == 2 {
						k := strings.TrimSpace(parts[0])
						v := strings.TrimSpace(parts[1])
						if k != "" {
							envMap[k] = v // 提炼为独立的键值对
						}
					}
				}
			} else {
				envMap[p.Name] = val
			}
		}

		// B. 补全运行时额外传入但不在 Job.Parameters 列表中的自定义参数
		for k, v := range params {
			if _, exists := envMap[k]; !exists {
				envMap[k] = v
			}
		}

		// ── 公共环境变量构造 ──────────────────────────────────────────
		buildEnv := func() []string {
			gokinsURL := fmt.Sprintf("http://localhost:%s", os.Getenv("GOKINS_PORT"))
			env := os.Environ()
			env = append(env, "PYTHONUNBUFFERED=1", "FORCE_COLOR=1")
			env = append(env, fmt.Sprintf("BUILD_NUMBER=%d", buildID))
			env = append(env, fmt.Sprintf("JOB_NAME=%s", job.JobName))
			env = append(env, fmt.Sprintf("GOKINS_URL=%s", gokinsURL))
			user := os.Getenv("GOKINS_USER")
			if user == "" {
				user = "yys"
			}
			pass := os.Getenv("GOKINS_PASS")
			if pass == "" {
				pass = "123456"
			}
			env = append(env, fmt.Sprintf("GOKINS_USER=%s", user))
			env = append(env, fmt.Sprintf("GOKINS_PASS=%s", pass))

			// ★ 注入解包后的全部环境变量（含 Environment 类型拆解出来的 KEY=VALUE）
			for k, v := range envMap {
				env = append(env, fmt.Sprintf("%s=%s", k, v))
			}
			return env
		}

		// ── 核心分流：DAG 模式 vs 普通 Shell 模式 ────────────────────
		var execErr error

		if len(job.DagTasks) > 0 {
			// ════ DAG 模式 ════════════════════════════════════════════
			safeLog.WriteLine("DAG", fmt.Sprintf("=== 🧬 启动 DAG 工作流 (共 %d 个任务) ===", len(job.DagTasks)))

			// 单个子任务执行函数（由 dag.go 的 executeDAG 并发调用）
			executeSingleTask := func(ctx context.Context, task models.DagTask) error {
				script := strings.Join(task.Script, "\n")
				
				// ★ 对 DAG 子任务脚本中的 ${KEY} 进行全量替换
				for k, v := range envMap {
					script = strings.ReplaceAll(script, fmt.Sprintf("${%s}", k), v)
				}

				safeLog.WriteLine(task.Name, "🚀 开始执行...")

				var cmd *exec.Cmd
				if runtime.GOOS == "windows" {
					tmpBat := filepath.Join(os.TempDir(), fmt.Sprintf("%d_%s.bat", time.Now().UnixNano(), task.Name))
					os.WriteFile(tmpBat, []byte(script), 0755)
					defer os.Remove(tmpBat)
					cmd = exec.CommandContext(ctx, "cmd.exe", "/C", tmpBat)
				} else {
					cmd = exec.CommandContext(ctx, "bash", "-c", script)
					cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				}
				cmd.Env = buildEnv()

				stdoutPipe, _ := cmd.StdoutPipe()
				stderrPipe, _ := cmd.StderrPipe()

				if err := cmd.Start(); err != nil {
					safeLog.WriteLine(task.Name, fmt.Sprintf("❌ 启动失败: %v", err))
					return err
				}
				go func(p *os.Process) {
					<-ctx.Done() // 阻塞等待中断信号
					if p != nil {
						if runtime.GOOS == "windows" {
							exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(p.Pid)).Run()
						} else {
							// 注意 p.Pid 前面的负号！这代表杀死整个进程组(Process Group)
							syscall.Kill(-p.Pid, syscall.SIGKILL)
						}
					}
				}(cmd.Process)

				// 流式读取子任务输出，带任务名前缀写入日志
				streamWithPrefix := func(r io.Reader) {
					buf := make([]byte, 4096)
					for {
						n, err := r.Read(buf)
						if n > 0 {
							// 按行拆分并加前缀
							lines := strings.Split(string(buf[:n]), "\n")
							for _, line := range lines {
								if line != "" {
									safeLog.WriteLine(task.Name, line)
								}
							}
						}
						if err != nil {
							break
						}
					}
				}

				var wg sync.WaitGroup
				wg.Add(2)
				go func() { defer wg.Done(); streamWithPrefix(stdoutPipe) }()
				go func() { defer wg.Done(); streamWithPrefix(stderrPipe) }()
				wg.Wait()

				if err := cmd.Wait(); err != nil {
					safeLog.WriteLine(task.Name, fmt.Sprintf("❌ 执行失败: %v", err))
					return err
				}
				safeLog.WriteLine(task.Name, "✅ 完成")
				return nil
			}

			execErr = executeDAG(ctx, job.DagTasks, executeSingleTask)

		} else {
			// ════ 普通 Shell 模式 ══════════════════════════════════════
			script := strings.Join(job.ExecuteShell, "\n")
			
			// ★ 对普通 Shell 脚本中的 ${KEY} 进行全量替换
			for k, v := range envMap {
				script = strings.ReplaceAll(script, fmt.Sprintf("${%s}", k), v)
			}

			var cmd *exec.Cmd
			if runtime.GOOS == "windows" {
				tmpBat := filepath.Join(os.TempDir(), fmt.Sprintf("%d_%s.bat", time.Now().UnixNano(), job.JobName))
				os.WriteFile(tmpBat, []byte(script), 0755)
				defer os.Remove(tmpBat)
				cmd = exec.CommandContext(ctx, "cmd.exe", "/C", tmpBat)
			} else {
				cmd = exec.CommandContext(ctx, "bash", "-c", script)
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			}
			cmd.Env = buildEnv()

			mutex.Lock()
			runningCmds[job.JobName] = cmd
			mutex.Unlock()

			stdoutPipe, _ := cmd.StdoutPipe()
			stderrPipe, _ := cmd.StderrPipe()

			logFile.WriteString(fmt.Sprintf("=== 📜 执行命令 ===\n%s\n===================\n\n", script))
			// logFile.Sync()

			if err := cmd.Start(); err != nil {
				logFile.WriteString(fmt.Sprintf("\n=== ❌ 启动失败: %v ===", err))
				store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", time.Now().Unix())
				return
			}
			// 【关键修复3】普通 Shell 模式的进程组强杀逻辑
			go func(p *os.Process) {
				<-ctx.Done()
				if p != nil {
					if runtime.GOOS == "windows" {
						exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(p.Pid)).Run()
					} else {
						syscall.Kill(-p.Pid, syscall.SIGKILL) // 负号强杀进程树
					}
				}
			}(cmd.Process)

			var wg sync.WaitGroup
			wg.Add(2)
			streamLogger := func(r io.Reader) {
				defer wg.Done()
				buf := make([]byte, 4096)
				for {
					n, err := r.Read(buf)
					if n > 0 {
						logFile.Write(buf[:n])
						// logFile.Sync()
					}
					if err != nil {
						break
					}
				}
			}
			go streamLogger(stdoutPipe)
			go streamLogger(stderrPipe)
			wg.Wait()

			execErr = cmd.Wait()
		}

		// ── 统一写最终状态 + 触发通知 ─────────────────────────────────
		endTime := time.Now().Unix()
		if execErr != nil {
			if ctx.Err() == context.Canceled {
				safeLog.WriteLine("SYSTEM", "🛑 任务被手动中断")
				store.UpdateHistoryStatus(job.JobName, buildID, "ABORTED", endTime)
				notify.Dispatch(job.JobName, buildID, notify.EventAbort, "手动终止")
			} else if ctx.Err() == context.DeadlineExceeded {
				safeLog.WriteLine("SYSTEM", "⏰ 任务运行已超过预设时间，触发超时自动终止")
				store.UpdateHistoryStatus(job.JobName, buildID, "TIMEOUT", endTime)
				notify.Dispatch(job.JobName, buildID, notify.EventTimeout, "执行超时")
			} else {
				safeLog.WriteLine("SYSTEM", fmt.Sprintf("❌ 执行失败: %v", execErr))
				store.UpdateHistoryStatus(job.JobName, buildID, "FAILED", endTime)
				notify.Dispatch(job.JobName, buildID, notify.EventFailure, readLogTail(logFileName, 3))
			}
		} else {
			safeLog.WriteLine("SYSTEM", "✅ 执行成功")
			store.UpdateHistoryStatus(job.JobName, buildID, "SUCCESS", endTime)
			notify.Dispatch(job.JobName, buildID, notify.EventSuccess, "")
		}
	}()
}


// readLogTail 读取日志文件最后 n 行，用作失败通知的详情摘要
func readLogTail(logFile string, n int) string {
    data, err := os.ReadFile(logFile)
    if err != nil {
        return ""
    }
    lines := strings.Split(strings.TrimSpace(string(data)), "\n")
    if len(lines) <= n {
        return strings.Join(lines, "\n")
    }
    return strings.Join(lines[len(lines)-n:], "\n")
}

func Stop(jobName string) {
	mutex.Lock()
	cancel, hasCancel := cancelFunc[jobName]
	mutex.Unlock()

	// 只要调用 cancel()，所有的子任务守护协程都会瞬间收到 <-ctx.Done()
	// 从而触发 syscall.Kill(-pid, SIGKILL) 瞬间拔网线
	if hasCancel {
		cancel()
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
	if hasCmd && cmd.ProcessState != nil {
		return false
	}
	return true
}

// ReadLog 带 LRU 缓存的全量读取（供历史 build 查询）
func ReadLog(jobName string, buildID int, full bool) string { 
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "暂无日志或日志文件丢失"
	}

	stat, err := os.Stat(record.LogFile)
	if err != nil {
		return "无法读取日志文件"
	}

    // --- 这里是你的报错点 ---
	size := stat.Size()
	start := int64(0)
	if !full && size > 1024*100 { // 这里使用了 full
		start = size - 1024*100
	}
    // -----------------------

	file, err := os.Open(record.LogFile)
	if err != nil {
		return "无法打开日志文件"
	}
	defer file.Close()

	file.Seek(start, 0)
	buf := new(bytes.Buffer)
	io.Copy(buf, file)
	content := buf.String()

    // 只有在截断模式下才加这个提示
	if !full && size > 1024*100 {
		content = fmt.Sprintf("--- 📝 日志较长，已自动截断(仅显示末尾100KB)，点击上方 [查看全量] 按钮查看完整内容 ---\n\n%s", content)
	}

	return content
}

// ReadLogFrom 增量读取，供 SSE 推送使用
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