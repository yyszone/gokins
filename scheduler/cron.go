package scheduler

import (

	"gokins/runner"
	"gokins/store"
	"log"
	"strings"
	"sync"
	"github.com/robfig/cron/v3"
)

var (
	cronEngine *cron.Cron
	entryIDs   = make(map[string][]cron.EntryID)
	schedulerMu      sync.Mutex
	maintenancePaused bool
)

func Init() {
	cronEngine = cron.New(cron.WithParser(cron.NewParser(
		cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
	)))
	cronEngine.Start()
}

// Reload 重新加载所有的定时任务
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
					go runner.Execute(currentJob, defaultParams)
				})

				if err != nil {
					log.Printf("解析 [%s] 的 cron 失败: %s - %v", job.JobName, line, err)
				} else {
					entryIDs[job.JobName] = append(entryIDs[job.JobName], id)
				}
			}
		}
	}
}

// PauseForMaintenance 暂停 Cron 调度。
// 已经触发的回调不强制取消，队列维护闸门会阻止它们再提交任务。
func PauseForMaintenance() {
	schedulerMu.Lock()
	defer schedulerMu.Unlock()

	if maintenancePaused {
		return
	}

	maintenancePaused = true

	if cronEngine != nil {
		cronEngine.Stop()
	}

	log.Println("[Maintenance] Cron 调度已暂停")
}

// ResumeAfterMaintenance 恢复 Cron 调度并重新加载任务。
func ResumeAfterMaintenance() {
	schedulerMu.Lock()

	if !maintenancePaused {
		schedulerMu.Unlock()
		return
	}

	maintenancePaused = false

	if cronEngine != nil {
		cronEngine.Start()
	}

	schedulerMu.Unlock()

	Reload()
	log.Println("[Maintenance] Cron 调度已恢复")
}