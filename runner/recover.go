package runner

import (
	"fmt"
	"gokins/store"
	"os"
	"time"
)

// RecoverStaleBuilds 服务重启时调用：
// 将所有仍处于 RUNNING 状态的历史记录标记为 ABORTED，
// 并在对应日志文件末尾追加说明，防止前端永久空跑计时。
func RecoverStaleBuilds() {
	jobs := store.GetJobs()
	now := time.Now().Unix()
	recovered := 0

	for _, job := range jobs {
		history := store.GetHistory(job.JobName)
		for _, record := range history {
			if record.Status != "RUNNING" {
				continue
			}

			// 1. 在日志文件末尾追加终止说明（让 terminal 有内容可显示）
			if record.LogFile != "" {
				if f, err := os.OpenFile(record.LogFile, os.O_APPEND|os.O_WRONLY, 0644); err == nil {
					msg := fmt.Sprintf(
						"\n\n=== ⚠️  服务已重启，构建 #%d 因进程丢失被强制终止 (ABORTED) ===\n"+
							"    Start : %s\n"+
							"    Killed: %s\n",
						record.BuildID,
						time.Unix(record.StartTime, 0).Format("2006-01-02 15:04:05"),
						time.Unix(now, 0).Format("2006-01-02 15:04:05"),
					)
					f.WriteString(msg)
					f.Close()
				}
			}

			// 2. 更新 history.json 状态
			store.UpdateHistoryStatus(job.JobName, record.BuildID, "ABORTED", now)
			recovered++
			fmt.Printf("[Recover] Job=%s Build=#%d  RUNNING → ABORTED\n",
				job.JobName, record.BuildID)
		}
	}

	if recovered > 0 {
		fmt.Printf("[Recover] 共清理 %d 个滞留构建\n", recovered)
	}
}