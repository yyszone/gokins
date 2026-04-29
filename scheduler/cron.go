package scheduler

import (

	"gokins/runner"
	"gokins/store"
	"log"
	"strings"

	"github.com/robfig/cron/v3"
)

var (
	cronEngine *cron.Cron
	entryIDs   = make(map[string][]cron.EntryID)
)

func Init() {
	cronEngine = cron.New(cron.WithParser(cron.NewParser(
		cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor,
	)))
	cronEngine.Start()
}

// Reload 重新加载所有的定时任务
func Reload() {
	// 清理旧任务
	for _, ids := range entryIDs {
		for _, id := range ids {
			cronEngine.Remove(id)
		}
	}
	entryIDs = make(map[string][]cron.EntryID)

	jobs := store.GetJobs()
	for _, job := range jobs {
		if job.Paused {
			continue // 如果暂停了，就不加入定时器
		}
		for _, cronStrLines := range job.BuildPeriodically {
			lines := strings.Split(cronStrLines, "\n")
			for _, line := range lines {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				// 替换 Jenkins 特有的 H 为标准 *
				line = strings.ReplaceAll(line, "H", "*")

				// 闭包捕获
				currentJob := job
				id, err := cronEngine.AddFunc(line, func() {
					// 定时器自动运行时，提取 DefaultValue 填入参数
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