package api

import (
	"encoding/json"
	"gokins/models"
	"gokins/runner"
	"gokins/scheduler"
	"gokins/store"
	"net/http"
	"strconv"
	"sort"
	"gokins/version"
	"os"
	"github.com/robfig/cron/v3"
	"time"
	"strings"
	"fmt"
)

func RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/jobs", handleGetJobs)
	mux.HandleFunc("/api/job/detail", handleGetJobDetail)
	mux.HandleFunc("/api/run", handleRun)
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
	mux.HandleFunc("/api/notify/meta",             handleNotifyMeta)             // ★
    mux.HandleFunc("/api/notify/channels",         handleNotifyChannels)         // ★
    mux.HandleFunc("/api/notify/channels/save",    handleNotifyChannelSave)      // ★
    mux.HandleFunc("/api/notify/channels/delete",  handleNotifyChannelDelete)    // ★
    mux.HandleFunc("/api/notify/channels/test",    handleNotifyChannelTest)      // ★
    mux.HandleFunc("/api/notify/rule",             handleNotifyRule) 
	mux.HandleFunc("/api/settings/export", handleExportSettings) // 👈 新增
	mux.HandleFunc("/api/settings/import", handleImportSettings) // 👈 新增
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

	// 1. 如果任务正在运行，先强制中断进程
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
	IsRunning   bool   `json:"is_running"`
	LastRun     int64  `json:"last_run"`
	LastDuration int64    `json:"last_duration"` // 耗时（秒）
	LastState   string `json:"last_state"`
	NextRun      int64    `json:"next_run"`      // 下次运行时间戳
	LastBuildID int    `json:"last_build_id"`
	Health       []string `json:"health"`        // 最近5次状态 ["SUCCESS", "FAILED", ...]
	MaxHistory   int      `json:"max_history"`   // 👈 新增：最大历史保留数
	Timeout      int      `json:"timeout"`       // 👈 新增：超时限制时间
	NotifyTypes  []string `json:"notify_types"`  // 👈 新增：当前任务激活的通知类型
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
			Job: j,
			IsRunning: isRunning,
			Health: []string{},
			MaxHistory: store.GetMaxHistory(j.JobName), 
			Timeout:    store.GetJobTimeout(j.JobName),  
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
			if len(history) < 5 { limit = len(history) }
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
					if p == "" { continue }
					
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
	}
	json.NewEncoder(w).Encode(res)
}

func handleRun(w http.ResponseWriter, r *http.Request) {
	// 🌟 1. 允许跨域（解决浏览器 fetch 报 Failed to fetch）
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
	}

	// 🌟 2. 兼容 GET 请求直接触发（例如直接在浏览器打开：/api/run?job_name=xxx&ACTION=resume&TARGET_IP=192.168.31.182）
	if r.Method == http.MethodGet {
		req.JobName = r.URL.Query().Get("job_name")
		req.Params = make(map[string]string)
		for k, v := range r.URL.Query() {
			if k != "job_name" && len(v) > 0 {
				req.Params[k] = v[0]
			}
		}
	} else {
		// 常规 POST JSON 解析
		json.NewDecoder(r.Body).Decode(&req)
	}

	job := store.GetJob(req.JobName)
	if job != nil {
		go runner.Execute(*job, req.Params)
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Write([]byte(fmt.Sprintf(`{"ok":true,"msg":"任务 [%s] 已成功触发"}`, req.JobName)))
		return
	}

	http.Error(w, "Job not found", http.StatusNotFound)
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