package scheduler

import (
	"context"
	"github.com/robfig/cron/v3"
	"gokins/runner"
	"gokins/store"
	"log"
	"strings"
	"sync"
)

var (
	cronEngine        *cron.Cron
	entryIDs          = make(map[string][]cron.EntryID)
	schedulerMu       sync.Mutex
	maintenancePaused bool

	// maintenanceOpMu 串行化暂停和恢复操作。
	maintenanceOpMu sync.Mutex

	// cronStopped 在 Cron 已停止且所有运行中的回调结束后关闭。
	// 即使等待超时，也保留这个信号供后续重试或取消维护使用。
	cronStopped <-chan struct{}
)

func Init() {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()

	if cronEngine != nil {
		return
	}

	cronEngine = cron.New(cron.WithParser(cron.NewParser(
		cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
	)))

	if !maintenancePaused {
		cronEngine.Start()
	}
}

// Reload 重新加载所有定时任务。
func Reload() {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()

	if maintenancePaused || cronEngine == nil {
		return
	}

	reloadLocked()
}

func reloadLocked() {
	for _, ids := range entryIDs {
		for _, id := range ids {
			cronEngine.Remove(id)
		}
	}
	entryIDs = make(map[string][]cron.EntryID)

	jobs := store.GetJobs()
	for _, job := range jobs {
		if job.Paused {
			continue
		}

		for _, cronStrLines := range job.BuildPeriodically {
			lines := strings.Split(cronStrLines, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}

				line = strings.ReplaceAll(line, "H", "*")
				currentJob := job

				id, err := cronEngine.AddFunc(line, func() {
					defaultParams := make(map[string]string)
					for _, p := range currentJob.Parameters {
						defaultParams[p.Name] = p.DefaultValue
					}

					// Execute 只负责入队。
					// 同步调用让 cron.Stop() 能等待回调结束。
					runner.Execute(currentJob, defaultParams)
				})

				if err != nil {
					log.Printf(
						"解析 [%s] 的 cron 失败: %s - %v",
						job.JobName,
						line,
						err,
					)
				} else {
					entryIDs[job.JobName] = append(entryIDs[job.JobName], id)
				}
			}
		}
	}
}

// PauseForMaintenance 暂停 Cron，并等待已经启动的回调结束。
func PauseForMaintenance() {
	if err := PauseForMaintenanceAndWait(context.Background()); err != nil {
		log.Printf("[Maintenance] 等待 Cron 回调失败: %v", err)
	}
}

// PauseForMaintenanceAndWait 暂停 Cron，并等待所有已启动的回调结束。
// 超时不会恢复 Cron；后续可以再次调用本函数继续等待。
func PauseForMaintenanceAndWait(ctx context.Context) error {
	maintenanceOpMu.Lock()
	defer maintenanceOpMu.Unlock()

	schedulerMu.Lock()

	if !maintenancePaused {
		maintenancePaused = true

		if cronEngine != nil {
			stopped := cronEngine.Stop()
			cronStopped = stopped.Done()
		}
	}

	done := cronStopped
	schedulerMu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	log.Println("[Maintenance] Cron 调度已暂停，正在运行的回调已结束")
	return nil
}

// ResumeAfterMaintenance 等待旧 Cron 回调全部结束后，再恢复调度。
// 如果等待超时，维护状态保持不变，调用方可以稍后重试。
func ResumeAfterMaintenance(ctx context.Context) error {
	maintenanceOpMu.Lock()
	defer maintenanceOpMu.Unlock()

	schedulerMu.Lock()

	if !maintenancePaused {
		schedulerMu.Unlock()
		return nil
	}

	done := cronStopped
	schedulerMu.Unlock()

	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	schedulerMu.Lock()
	defer schedulerMu.Unlock()

	if !maintenancePaused {
		return nil
	}

	maintenancePaused = false
	cronStopped = nil

	if cronEngine != nil {
		cronEngine.Start()
		reloadLocked()
	}

	log.Println("[Maintenance] Cron 调度已恢复")
	return nil
}
