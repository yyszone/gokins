package api

import (
	"encoding/json"
	"fmt"
	"github.com/robfig/cron/v3"
	"gokins/models"
	"gokins/runner"
	"gokins/scheduler"
	"gokins/store"
	"gokins/version"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

func RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/jobs", handleGetJobs)
	mux.HandleFunc("/api/job/detail", handleGetJobDetail)
	mux.HandleFunc("/api/run", handleRun)
	mux.HandleFunc("/api/queue/cancel", handleCancelQueued)
	mux.HandleFunc("/api/stop", handleStop)
	mux.HandleFunc("/api/pause", handlePause)
	mux.HandleFunc("/api/logs", handleLogs)
	mux.HandleFunc("/api/logs/stream", handleLogsStream) // ★ SSE 增量推送
	mux.HandleFunc("/api/import", handleImport)
	// ★ 新增：单个任务配置导出接口
	mux.HandleFunc("/api/export", handleExport)
	mux.HandleFunc("/api/job/export", handleExportSingle) // 👈 2. 详情页导出：导出单个任务配置 (对应 handleExportSingle)
	mux.HandleFunc("/api/job/save", handleSaveJob)
	mux.HandleFunc("/api/job/delete", handleDeleteJob)
	mux.HandleFunc("/api/webhook", handleWebhook) // ★ Git Webhook 触发
	mux.HandleFunc("/api/build/rename", handleBuildRename)
	mux.HandleFunc("/api/settings", handleGetSettings)
	mux.HandleFunc("/api/settings/save", handleSaveSettings)
	mux.HandleFunc("/api/version", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{
			"version": version.String(),
			"message": version.GitMessage,
		})
	})
	mux.HandleFunc("/api/notify/meta", handleNotifyMeta)                     // ★
	mux.HandleFunc("/api/notify/channels", handleNotifyChannels)             // ★
	mux.HandleFunc("/api/notify/channels/save", handleNotifyChannelSave)     // ★
	mux.HandleFunc("/api/notify/channels/delete", handleNotifyChannelDelete) // ★
	mux.HandleFunc("/api/notify/channels/test", handleNotifyChannelTest)     // ★
	mux.HandleFunc("/api/notify/rule", handleNotifyRule)
	mux.HandleFunc("/api/settings/export", handleExportSettings) // 👈 新增
	mux.HandleFunc("/api/settings/import", handleImportSettings) // 👈 新增
	mux.HandleFunc("/reports/", handleStaticReport)
	mux.HandleFunc("/api/status", handleStatus)
	mux.HandleFunc("/healthz", handleHealthz)
}

// handleStatus 返回 GoKins 当前正在执行的任务。
// 该接口只读取内存中的运行任务索引。
func handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	activeTasks := runner.GetActiveTasks()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Active      int                 `json:"active"`
		ActiveTasks []runner.ActiveTask `json:"active_tasks"`
	}{
		Active:      len(activeTasks),
		ActiveTasks: activeTasks,
	})
}

func handleBuildRename(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		JobName string `json:"job_name"`
		BuildID int    `json:"build_id"`
		Name    string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.JobName == "" || req.BuildID == 0 {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}
	if !store.UpdateBuildName(req.JobName, req.BuildID, req.Name) {
		http.Error(w, "build not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	jobName := r.URL.Query().Get("name")
	if jobName == "" {
		http.Error(w, "missing name", http.StatusBadRequest)
		return
	}

	// 1. 删除前先清理等待中的构建，再终止当前构建
	runner.CancelAllQueued(jobName)
	runner.Stop(jobName)

	// 2. 清理内存并在 jobs.json 和 history.json 中剔除该任务
	store.DeleteJob(jobName)

	// 3. 连根拔起：彻底删除物理日志文件夹 (包含下面所有 txt/log 碎片)
	os.RemoveAll("logs/" + jobName)

	// 4. 重载 Cron 调度器，移除该任务相关的定时器
	scheduler.Reload()

	w.WriteHeader(http.StatusOK)
}
func handleExport(w http.ResponseWriter, r *http.Request) {
	jobs := store.GetJobs()
	w.Header().Set("Content-Disposition", "attachment; filename=gokins_jobs.json")
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(jobs)
}

type JobListView struct {
	models.Job
	IsRunning    bool               `json:"is_running"`
	Queue        []runner.QueueItem `json:"queue"`
	LastRun      int64              `json:"last_run"`
	LastDuration int64              `json:"last_duration"` // 耗时（秒）
	LastState    string             `json:"last_state"`
	NextRun      int64              `json:"next_run"` // 下次运行时间戳
	LastBuildID  int                `json:"last_build_id"`
	Health       []string           `json:"health"`       // 最近5次状态 ["SUCCESS", "FAILED", ...]
	MaxHistory   int                `json:"max_history"`  // 👈 新增：最大历史保留数
	Timeout      int                `json:"timeout"`      // 👈 新增：超时限制时间
	NotifyTypes  []string           `json:"notify_types"` // 👈 新增：当前任务激活的通知类型
}

func handleGetJobs(w http.ResponseWriter, r *http.Request) {
	jobs := store.GetJobs()
	var view []JobListView
	cronParser := cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

	// 1. 提前查出所有已启用的渠道并做映射，避免在循环中高频 I/O 读盘，确保性能
	channels := store.GetNotifyChannels()
	chanMap := make(map[int64]string)
	for _, ch := range channels {
		if ch.Enabled {
			chanMap[ch.ID] = ch.Type
		}
	}

	for _, j := range jobs {
		history := store.GetHistory(j.JobName)
		isRunning := runner.IsRunning(j.JobName)
		queuedItems := runner.GetQueue(j.JobName)

		// 2. 查找该任务绑定的通知规则
		var activeNotifies []string
		rule := store.GetTaskNotifyRule(j.JobName)
		if rule != nil && len(rule.ChannelIDs) > 0 {
			for _, cid := range rule.ChannelIDs {
				if t, exists := chanMap[cid]; exists {
					// 简单去重
					found := false
					for _, existing := range activeNotifies {
						if existing == t {
							found = true
							break
						}
					}
					if !found {
						activeNotifies = append(activeNotifies, t)
					}
				}
			}
		}

		item := JobListView{
			Job:         j,
			IsRunning:   isRunning,
			Queue:       queuedItems,
			Health:      []string{},
			MaxHistory:  store.GetMaxHistory(j.JobName),
			Timeout:     store.GetJobTimeout(j.JobName),
			NotifyTypes: activeNotifies, // 👈 新增：将匹配到的渠道列表传入
		}

		if len(history) > 0 {
			last := history[0]
			item.LastRun = last.StartTime
			item.LastBuildID = last.BuildID
			if last.Status != "RUNNING" && last.EndTime > last.StartTime {
				item.LastDuration = last.EndTime - last.StartTime
			}

			// 取最近5次状态（健康预览）
			limit := 5
			if len(history) < 5 {
				limit = len(history)
			}
			for i := 0; i < limit; i++ {
				item.Health = append(item.Health, history[i].Status)
			}
		}

		// 计算下次运行倒计时（仅当有Cron且未暂停）
		// 【优化：多行 Cron 处理与 H 字符替换】
		if !j.Paused && len(j.BuildPeriodically) > 0 {
			var earliestNext int64 = 0
			now := time.Now()

			for _, cronLine := range j.BuildPeriodically {
				// 支持单行内包含换行符的情况
				lines := strings.Split(cronLine, "\n")
				for _, line := range lines {
					p := strings.TrimSpace(line)
					if p == "" {
						continue
					}

					// 必须兼容 Jenkins 的 H 语法
					p = strings.ReplaceAll(p, "H", "*")

					sched, err := cronParser.Parse(p)
					if err == nil {
						next := sched.Next(now).Unix()
						// 记录所有定时任务中最先触发的那个时间
						if earliestNext == 0 || next < earliestNext {
							earliestNext = next
						}
					}
				}
			}
			item.NextRun = earliestNext
		}

		view = append(view, item)
	}

	// ★ 按最近运行时间降序排列（从未运行的排最后）
	sort.Slice(view, func(i, j int) bool {
		return view[i].LastRun > view[j].LastRun
	})

	json.NewEncoder(w).Encode(view)
}

func handleGetJobDetail(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	job := store.GetJob(name)
	if job == nil {
		http.Error(w, "Job not found", 404)
		return
	}
	history := store.GetHistory(name)
	if history == nil {
		history = []models.BuildRecord{}
	}
	res := map[string]interface{}{
		"job":        job,
		"history":    history,
		"is_running": runner.IsRunning(name),
		"queue":      runner.GetQueue(name),
	}
	json.NewEncoder(w).Encode(res)
}

func handleRun(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}

	var req struct {
		JobName string            `json:"job_name"`
		Params  map[string]string `json:"params"`
		RunAt   string            `json:"run_at"`
	}

	// 保留旧版 GET 触发方式，未提供 run_at 时仍然立即执行。
	switch r.Method {
	case http.MethodGet:
		req.JobName = r.URL.Query().Get("job_name")
		req.RunAt = r.URL.Query().Get("run_at")
		req.Params = make(map[string]string)
		for key, values := range r.URL.Query() {
			if key != "job_name" && key != "run_at" && len(values) > 0 {
				req.Params[key] = values[0]
			}
		}
	case http.MethodPost:
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	job := store.GetJob(req.JobName)
	if job == nil {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}

	var runAt time.Time
	if strings.TrimSpace(req.RunAt) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(req.RunAt))
		if err != nil {
			// 同时兼容直接提交 YYYY-MM-DDTHH:mm 的客户端格式。
			parsed, err = time.ParseInLocation("2006-01-02T15:04", strings.TrimSpace(req.RunAt), time.Local)
		}
		if err != nil {
			http.Error(w, "执行时间格式错误，请使用日期和 24 小时时间格式", http.StatusBadRequest)
			return
		}
		if !parsed.After(time.Now()) {
			http.Error(w, "执行时间必须晚于当前时间", http.StatusBadRequest)
			return
		}
		runAt = parsed
	}

	item, err := runner.Enqueue(*job, req.Params, runAt)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	msg := fmt.Sprintf("任务 [%s] 已加入构建队列", req.JobName)
	if !runAt.IsZero() {
		msg = fmt.Sprintf("任务 [%s] 已加入定时队列", req.JobName)
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"ok":    true,
		"msg":   msg,
		"queue": item,
	})
}

func handleCancelQueued(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.ID) == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return
	}

	if !runner.CancelQueued(req.ID) {
		http.Error(w, "排队任务不存在或已经开始执行", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
}

func handleStop(w http.ResponseWriter, r *http.Request) {
	runner.Stop(r.URL.Query().Get("name"))
	w.WriteHeader(http.StatusOK)
}

func handlePause(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	store.TogglePause(name)
	scheduler.Reload()
	w.WriteHeader(http.StatusOK)
}

func handleLogs(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	buildID, _ := strconv.Atoi(r.URL.Query().Get("build_id"))
	// ★ 接收前端传来的 full 参数
	full := r.URL.Query().Get("full") == "true"
	logStr := runner.ReadLog(name, buildID, full)
	w.Write([]byte(logStr))
}

func handleImport(w http.ResponseWriter, r *http.Request) {
	var importedJobs []models.Job
	if err := json.NewDecoder(r.Body).Decode(&importedJobs); err != nil {
		http.Error(w, "JSON 解析失败: "+err.Error(), http.StatusBadRequest)
		return
	}

	// 处理参数类型兼容
	for i := range importedJobs {
		for j, p := range importedJobs[i].Parameters {
			if p.Type == "hudson.model.StringParameterDefinition" {
				importedJobs[i].Parameters[j].Type = "String"
			} else if p.Type == "hudson.model.ChoiceParameterDefinition" {
				importedJobs[i].Parameters[j].Type = "Choice"
			}
		}
	}

	// 调用新方法
	added, skipped := store.ImportJobs(importedJobs)
	scheduler.Reload()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]int{
		"added":   added,
		"skipped": skipped,
	})
}

func handleSaveJob(w http.ResponseWriter, r *http.Request) {
	// 定义一个带 OldJobName 的临时结构体接收前端数据
	var payload struct {
		models.Job
		OldJobName string `json:"old_job_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "数据格式错误", http.StatusBadRequest)
		return
	}

	// 调用改名逻辑
	err := store.SaveJobWithRename(payload.Job, payload.OldJobName)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest) // 名字冲突报错
		return
	}

	scheduler.Reload()
	w.WriteHeader(http.StatusOK)
}

func handleExportSingle(w http.ResponseWriter, r *http.Request) {
	jobName := r.URL.Query().Get("name")
	if jobName == "" {
		http.Error(w, "missing name", http.StatusBadRequest)
		return
	}

	job := store.GetJob(jobName)
	if job == nil {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Disposition", "attachment; filename=gokins_job_"+jobName+".json")
	w.Header().Set("Content-Type", "application/json")

	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(job)
}
