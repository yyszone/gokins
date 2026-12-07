package runner

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"gokins/models"
	"gokins/notify"
	"gokins/store"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const logsDir = "logs"

var (
	cancelFunc  = make(map[string]context.CancelFunc)
	runningCmds = make(map[string]*exec.Cmd)
	logCache    sync.Map
	mutex       sync.RWMutex
)

type logCacheEntry struct {
	Size    int64
	Content string
}

func Init() {
	_ = os.MkdirAll(logsDir, 0755)
}

// createTempBatch 创建 Windows 临时 BAT 文件，统一使用 CRLF。
func createTempBatch(script string) (string, error) {
	f, err := os.CreateTemp(os.TempDir(), "gokins-*.bat")
	if err != nil {
		return "", fmt.Errorf("创建临时 BAT 文件失败: %w", err)
	}

	path := f.Name()

	script = strings.ReplaceAll(script, "\r\n", "\n")
	script = strings.ReplaceAll(script, "\r", "\n")
	script = strings.ReplaceAll(script, "\n", "\r\n")

	if !strings.HasSuffix(script, "\r\n") {
		script += "\r\n"
	}

	if _, err := io.WriteString(f, script); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("写入临时 BAT 文件失败: %w", err)
	}

	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("关闭临时 BAT 文件失败: %w", err)
	}

	return path, nil
}

// newShellCommand 统一创建跨平台 Shell 命令。
func newShellCommand(ctx context.Context, script string) (*exec.Cmd, func(), error) {
	if runtime.GOOS != "windows" {
		cmd := exec.CommandContext(ctx, "bash", "-c", script)
		configureProcessGroup(cmd)
		return cmd, func() {}, nil
	}

	batPath, err := createTempBatch(script)
	if err != nil {
		return nil, nil, err
	}

	comspec := os.Getenv("ComSpec")
	if comspec == "" {
		if root := os.Getenv("SystemRoot"); root != "" {
			comspec = filepath.Join(root, "System32", "cmd.exe")
		} else {
			comspec = "cmd.exe"
		}
	}

	if _, err := os.Stat(comspec); err != nil {
		comspec = "cmd.exe"
	}

	cmd := exec.CommandContext(ctx, comspec, "/D", "/C", batPath)
	cleanup := func() {
		_ = os.Remove(batPath)
	}

	return cmd, cleanup, nil
}

// watchProcess 在任务取消或超时时终止进程树。
func watchProcess(ctx context.Context, process *os.Process) func() {
	done := make(chan struct{})
	var once sync.Once

	go func() {
		select {
		case <-ctx.Done():
			if process != nil {
				killProcessTree(process)
			}
		case <-done:
		}
	}()

	return func() {
		once.Do(func() {
			close(done)
		})
	}
}

// safeLogWriter 并发安全的日志写入器。
type safeLogWriter struct {
	mu     sync.Mutex
	writer *bufio.Writer
}

func (s *safeLogWriter) WriteLine(prefix, content string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, _ = fmt.Fprintf(s.writer, "[%s] %s\n", prefix, content)
}

func (s *safeLogWriter) WriteRaw(data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, _ = s.writer.Write(data)
}

func (s *safeLogWriter) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.writer.Flush()
}

// startAutoFlush 定时刷新日志。
func (s *safeLogWriter) startAutoFlush(interval time.Duration) func() {
	if interval <= 0 {
		interval = 100 * time.Millisecond
	}

	stop := make(chan struct{})
	done := make(chan struct{})

	go func() {
		defer close(done)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				_ = s.Flush()
			case <-stop:
				return
			}
		}
	}()

	return func() {
		close(stop)
		<-done
		_ = s.Flush()
	}
}

func isEnvironmentParameter(paramType string) bool {
	t := strings.ToLower(strings.TrimSpace(paramType))
	t = strings.ReplaceAll(t, "-", "_")
	t = strings.ReplaceAll(t, " ", "_")

	switch t {
	case "environment",
		"env",
		"environment_variable",
		"environment_variables",
		"env_variable",
		"env_variables":
		return true
	default:
		return false
	}
}

// parseJobEnvironment 统一解析本次构建的环境变量。
//
// 优先级：
// 1. Gokins 进程继承的多行环境变量块。
// 2. Job.Parameters 配置。
// 3. 运行时额外参数（只补充不存在的变量）。
func parseJobEnvironment(job models.Job, params map[string]string) map[string]string {
	envMap := make(map[string]string)

	// ① 解析 Gokins 进程继承的多行环境变量块。
	for _, item := range os.Environ() {
		i := strings.IndexByte(item, '=')
		if i <= 0 {
			continue
		}

		rawValue := item[i+1:]

		if !strings.ContainsAny(rawValue, "\r\n") &&
			!strings.Contains(rawValue, `\n`) {
			continue
		}

		for k, v := range parseEnvironmentBlock(rawValue) {
			envMap[k] = v
		}
	}

	// ② 解析 Job.Parameters。
	for _, p := range job.Parameters {
		// Tag 仅用于构建历史展示，不得注入 Shell 环境变量。
		if strings.EqualFold(strings.TrimSpace(p.Type), "Tag") {
			continue
		}

		val, exists := params[p.Name]

		if isEnvironmentParameter(p.Type) {
			// 先解析默认配置。
			for k, v := range parseEnvironmentBlock(p.DefaultValue) {
				envMap[k] = v
			}

			// 再解析运行时配置。
			// 同名变量以运行时配置为准。
			if exists && val != "" {
				for k, v := range parseEnvironmentBlock(val) {
					envMap[k] = v
				}
			}

			continue
		}

		// 普通参数仍然使用运行时值优先。
		if !exists || val == "" {
			val = p.DefaultValue
		}

		envMap[p.Name] = val
	}

	// ③ 补全运行时自定义参数，不覆盖已经解析的变量。
	tagNames := make(map[string]struct{})
	for _, p := range job.Parameters {
		if strings.EqualFold(strings.TrimSpace(p.Type), "Tag") && p.Name != "" {
			tagNames[p.Name] = struct{}{}
		}
	}
	for k, v := range params {
		if _, isTag := tagNames[k]; isTag {
			continue
		}
		if _, exists := envMap[k]; !exists {
			envMap[k] = v
		}
	}

	return envMap
}

// buildCommandEnvironment 构造子进程环境变量。
func buildCommandEnvironment(job models.Job, buildID int, envMap map[string]string) []string {
	values := make(map[string]string)

	keyOf := func(key string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(key)
		}
		return key
	}

	// 继承 Gokins 当前进程环境。
	for _, item := range os.Environ() {
		i := strings.IndexByte(item, '=')
		if i > 0 {
			values[keyOf(item[:i])] = item
		}
	}

	user := os.Getenv("GOKINS_USER")
	if user == "" {
		user = "yys"
	}

	pass := os.Getenv("GOKINS_PASS")
	if pass == "" {
		pass = "123456"
	}

	// 系统内置变量。
	builtin := map[string]string{
		"PYTHONUNBUFFERED": "1",
		"FORCE_COLOR":      "1",
		"BUILD_NUMBER":     fmt.Sprintf("%d", buildID),
		"JOB_NAME":         job.JobName,
		"GOKINS_URL":       fmt.Sprintf("http://localhost:%s", os.Getenv("GOKINS_PORT")),
		"GOKINS_USER":      user,
		"GOKINS_PASS":      pass,
	}

	for k, v := range builtin {
		values[keyOf(k)] = k + "=" + v
	}

	// 用户配置优先于系统默认变量。
	for k, v := range envMap {
		values[keyOf(k)] = k + "=" + v
	}

	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	env := make([]string, 0, len(keys))
	for _, k := range keys {
		env = append(env, values[k])
	}

	return env
}

// Execute 保留旧接口：调用方仍可直接触发任务，实际执行交由队列管理。
func Execute(job models.Job, params map[string]string) {
	if _, err := Enqueue(job, params, time.Time{}); err != nil {
		fmt.Printf("[Queue] 任务入队失败 Job=%s: %v\n", job.JobName, err)
	}
}

// executeNow 执行一个已经从队列取出的任务；同一 Job 由单独 worker 串行调用。
func executeNow(job models.Job, params map[string]string) {
	// ── 1. 初始化构建记录 ──────────────────────────────
	buildID := store.NextBuildID(job.JobName)

	jobLogDir := filepath.Join(logsDir, job.JobName)
	if err := os.MkdirAll(jobLogDir, 0755); err != nil {
		fmt.Printf("无法创建日志目录: %v\n", err)
		return
	}

	logFileName := filepath.Join(jobLogDir, fmt.Sprintf("%d.log", buildID))

	logFile, err := os.OpenFile(
		logFileName,
		os.O_CREATE|os.O_WRONLY|os.O_TRUNC,
		0644,
	)
	if err != nil {
		fmt.Printf("无法创建日志文件: %v\n", err)
		return
	}

	// ── 2. 日志系统 ────────────────────────────────────
	safeLog := &safeLogWriter{
		writer: bufio.NewWriterSize(logFile, 32*1024),
	}

	stopLogFlush := safeLog.startAutoFlush(100 * time.Millisecond)

	defer func() {
		stopLogFlush()
		_ = logFile.Close()
	}()

	store.AddHistory(models.BuildRecord{
		BuildID:   buildID,
		JobName:   job.JobName,
		StartTime: time.Now().Unix(),
		Status:    "RUNNING",
		LogFile:   logFileName,
	})

	notify.Dispatch(job.JobName, buildID, notify.EventStart, "")
	store.RecordBuildStart(job.JobName)

	// ── 3. Context 和取消管理 ──────────────────────────
	var ctx context.Context
	var cancel context.CancelFunc

	timeoutMins := store.GetJobTimeout(job.JobName)

	if timeoutMins > 0 {
		ctx, cancel = context.WithTimeout(
			context.Background(),
			time.Duration(timeoutMins)*time.Minute,
		)

		safeLog.WriteLine("SYSTEM", fmt.Sprintf(
			"⏱ 已启用任务超时控制限制，最大运行时间: %d 分钟",
			timeoutMins,
		))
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

	// ── 4. 环境变量解析 ────────────────────────────────

	envMap := parseJobEnvironment(job, params)

	if len(envMap) > 0 {
		envNames := make([]string, 0, len(envMap))

		for k := range envMap {
			envNames = append(envNames, k)
		}

		sort.Strings(envNames)

		safeLog.WriteLine("ENV", fmt.Sprintf(
			"已解析 %d 个环境变量: %s",
			len(envNames),
			strings.Join(envNames, ", "),
		))
	}

	// 本次构建固定一份环境变量，DAG 子任务共享。
	commandEnv := buildCommandEnvironment(job, buildID, envMap)

	// ── 5. 执行任务 ────────────────────────────────────
	var execErr error

	if len(job.DagTasks) > 0 {
		// ═══════════════ DAG 模式 ═══════════════════════
		safeLog.WriteLine(
			"DAG",
			fmt.Sprintf("=== 🧬 启动 DAG 工作流 (共 %d 个任务) ===", len(job.DagTasks)),
		)

		executeSingleTask := func(
			taskCtx context.Context,
			task models.DagTask,
		) error {
			script := strings.Join(task.Script, "\n")
			script = expandEnvironmentPlaceholders(script, envMap)

			safeLog.WriteLine(task.Name, "🚀 开始执行...")

			cmd, cleanup, err := newShellCommand(taskCtx, script)
			if err != nil {
				safeLog.WriteLine(task.Name, fmt.Sprintf(
					"创建临时脚本失败: %v", err,
				))
				return err
			}
			defer cleanup()

			cmd.Env = commandEnv

			stdoutPipe, err := cmd.StdoutPipe()
			if err != nil {
				safeLog.WriteLine(task.Name, fmt.Sprintf(
					"创建 stdout 管道失败: %v", err,
				))
				return err
			}

			stderrPipe, err := cmd.StderrPipe()
			if err != nil {
				safeLog.WriteLine(task.Name, fmt.Sprintf(
					"创建 stderr 管道失败: %v", err,
				))
				return err
			}

			if err := cmd.Start(); err != nil {
				safeLog.WriteLine(task.Name, fmt.Sprintf(
					"❌ 启动失败: %v", err,
				))
				return err
			}

			stopProcessWatch := watchProcess(taskCtx, cmd.Process)

			streamWithPrefix := func(r io.Reader) {
				reader := bufio.NewReaderSize(r, 16*1024)

				for {
					line, readErr := reader.ReadString('\n')

					if len(line) > 0 {
						line = strings.TrimRight(line, "\r\n")
						if line != "" {
							safeLog.WriteLine(task.Name, line)
						}
					}

					if readErr != nil {
						break
					}
				}
			}

			var wg sync.WaitGroup
			wg.Add(2)

			go func() {
				defer wg.Done()
				streamWithPrefix(stdoutPipe)
			}()

			go func() {
				defer wg.Done()
				streamWithPrefix(stderrPipe)
			}()

			wg.Wait()

			waitErr := cmd.Wait()
			stopProcessWatch()

			if waitErr != nil {
				safeLog.WriteLine(task.Name, fmt.Sprintf(
					"❌ 执行失败: %v", waitErr,
				))
				return waitErr
			}

			safeLog.WriteLine(task.Name, "✅ 完成")
			return nil
		}

		execErr = executeDAG(ctx, job.DagTasks, executeSingleTask)

	}
	if execErr == nil && ctx.Err() == nil && len(job.ExecuteShell) > 0 {
		// ═══════════════ 普通 Shell 模式 ════════════════
		script := strings.Join(job.ExecuteShell, "\n")
		script = expandEnvironmentPlaceholders(script, envMap)

		cmd, cleanup, err := newShellCommand(ctx, script)
		if err != nil {
			execErr = fmt.Errorf("创建 Shell 脚本失败: %w", err)
		} else {
			defer cleanup()

			cmd.Env = commandEnv

			stdoutPipe, pipeErr := cmd.StdoutPipe()
			if pipeErr != nil {
				execErr = fmt.Errorf("创建 stdout 管道失败: %w", pipeErr)
			}

			if execErr == nil {
				stderrPipe, pipeErr := cmd.StderrPipe()
				if pipeErr != nil {
					execErr = fmt.Errorf("创建 stderr 管道失败: %w", pipeErr)
				} else {
					mutex.Lock()
					runningCmds[job.JobName] = cmd
					mutex.Unlock()

					safeLog.WriteLine("SYSTEM", "=== 📜 开始执行 Shell 脚本 ===")

					if startErr := cmd.Start(); startErr != nil {
						execErr = fmt.Errorf("启动 Shell 失败: %w", startErr)
					} else {
						stopProcessWatch := watchProcess(ctx, cmd.Process)

						var wg sync.WaitGroup
						wg.Add(2)

						streamLogger := func(r io.Reader) {
							defer wg.Done()

							buf := make([]byte, 4096)

							for {
								n, readErr := r.Read(buf)

								if n > 0 {
									safeLog.WriteRaw(buf[:n])
								}

								if readErr != nil {
									break
								}
							}
						}

						go streamLogger(stdoutPipe)
						go streamLogger(stderrPipe)

						wg.Wait()

						execErr = cmd.Wait()
						stopProcessWatch()
					}
				}
			}

			mutex.Lock()
			delete(runningCmds, job.JobName)
			mutex.Unlock()
		}
	}

	// ── 6. 统一写最终状态和通知 ────────────────────────
	endTime := time.Now().Unix()
	finalStatus := "SUCCESS"

	if execErr != nil {
		if ctx.Err() == context.Canceled {
			finalStatus = "ABORTED"
			safeLog.WriteLine("SYSTEM", "🛑 任务被手动中断")

			store.UpdateHistoryStatus(
				job.JobName, buildID, "ABORTED", endTime,
			)

			notify.Dispatch(
				job.JobName, buildID, notify.EventAbort, "手动终止",
			)

		} else if ctx.Err() == context.DeadlineExceeded {
			finalStatus = "TIMEOUT"
			safeLog.WriteLine("SYSTEM", "⏰ 任务运行已超过预设时间，触发超时自动终止")

			store.UpdateHistoryStatus(
				job.JobName, buildID, "TIMEOUT", endTime,
			)

			notify.Dispatch(
				job.JobName, buildID, notify.EventTimeout, "执行超时",
			)

		} else {
			finalStatus = "FAILED"
			safeLog.WriteLine("SYSTEM", fmt.Sprintf(
				"❌ 执行失败: %v", execErr,
			))

			store.UpdateHistoryStatus(
				job.JobName, buildID, "FAILED", endTime,
			)

			_ = safeLog.Flush()

			notify.Dispatch(
				job.JobName,
				buildID,
				notify.EventFailure,
				readLogTail(logFileName, 3),
			)
		}
	} else {
		safeLog.WriteLine("SYSTEM", "✅ 执行成功")

		store.UpdateHistoryStatus(
			job.JobName, buildID, "SUCCESS", endTime,
		)

		notify.Dispatch(
			job.JobName, buildID, notify.EventSuccess, "",
		)
	}

	// 构建结束后统一生成历史 Tag；只有正则模式才会读取一次完整日志。
	_ = safeLog.Flush()
	if displayName := buildHistoryTags(job, params, envMap, logFileName, buildID, finalStatus, time.Unix(endTime, 0)); displayName != "" {
		store.UpdateBuildName(job.JobName, buildID, displayName)
	}
}

// readLogTail 读取日志文件最后 n 行。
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

// ReadLog 读取构建日志，默认最多显示末尾 100KB。
func ReadLog(jobName string, buildID int, full bool) string {
	record := store.GetRecord(jobName, buildID)
	if record == nil || record.LogFile == "" {
		return "暂无日志或日志文件丢失"
	}

	stat, err := os.Stat(record.LogFile)
	if err != nil {
		return "无法读取日志文件"
	}

	size := stat.Size()
	start := int64(0)

	if !full && size > 1024*100 {
		start = size - 1024*100
	}

	file, err := os.Open(record.LogFile)
	if err != nil {
		return "无法打开日志文件"
	}
	defer file.Close()

	if _, err := file.Seek(start, io.SeekStart); err != nil {
		return "无法定位日志内容"
	}

	buf := new(bytes.Buffer)
	if _, err := io.Copy(buf, file); err != nil {
		return "读取日志内容失败"
	}

	content := buf.String()

	if !full && size > 1024*100 {
		content = fmt.Sprintf(
			"--- 📝 日志较长，已自动截断(仅显示末尾100KB)，点击上方 [查看全量] 按钮查看完整内容 ---\n\n%s",
			content,
		)
	}

	return content
}

// ReadLogFrom 增量读取日志，供 SSE 推送使用。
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

	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return "", offset
	}

	buf := new(bytes.Buffer)
	if _, err := io.Copy(buf, file); err != nil {
		return "", offset
	}

	return buf.String(), stat.Size()
}
