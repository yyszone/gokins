package store

import (
	"encoding/json"
	"gokins/models"
	"os"
	"sync"
	"time"
)

const jobsFile = "jobs.json"
const historyFile = "history.json"

var (
	jobs         []models.Job
	history      map[string][]models.BuildRecord
	mutex        sync.RWMutex
	historyTimer *time.Timer // 用于防抖保存
	saveMutex    sync.Mutex  // 专门保护 timer
)

func Init() {
	history = make(map[string][]models.BuildRecord)
	LoadAll()
}

func LoadAll() {
	mutex.Lock()
	defer mutex.Unlock()
	data, err := os.ReadFile(jobsFile)
	if err == nil {
		json.Unmarshal(data, &jobs)
	}
	hData, err := os.ReadFile(historyFile)
	if err == nil {
		json.Unmarshal(hData, &history)
	}
}

// SaveHistory 采用 Debounce (防抖) 异步写入
// 高频触发时只更新内存，等待 1 秒内无操作后再统一落盘，消除 IO 瓶颈
func SaveHistory() {
	saveMutex.Lock()
	defer saveMutex.Unlock()

	if historyTimer != nil {
		historyTimer.Stop()
	}
	historyTimer = time.AfterFunc(1*time.Second, func() {
		mutex.RLock()
		data, _ := json.MarshalIndent(history, "", "  ")
		mutex.RUnlock()
		os.WriteFile(historyFile, data, 0644)
	})
}

func SaveJobs() {
	data, _ := json.MarshalIndent(jobs, "", "  ")
	os.WriteFile(jobsFile, data, 0644)
}

func GetJobs() []models.Job {
	mutex.RLock()
	defer mutex.RUnlock()
	copied := make([]models.Job, len(jobs))
	copy(copied, jobs)
	return copied
}

func GetJob(name string) *models.Job {
	mutex.RLock()
	defer mutex.RUnlock()
	for _, j := range jobs {
		if j.JobName == name {
			return &j
		}
	}
	return nil
}

func SaveJob(job models.Job) {
	mutex.Lock()
	found := false
	for i, j := range jobs {
		if j.JobName == job.JobName {
			jobs[i] = job
			found = true
			break
		}
	}
	if !found {
		jobs = append(jobs, job)
	}
	SaveJobs()
	mutex.Unlock()
}

func DeleteJob(jobName string) {
	mutex.Lock()
	for i, j := range jobs {
		if j.JobName == jobName {
			jobs = append(jobs[:i], jobs[i+1:]...)
			break
		}
	}
	delete(history, jobName)
	SaveJobs()
	SaveHistory()
	mutex.Unlock()
}

func SetJobs(newJobs []models.Job) {
	mutex.Lock()
	jobs = newJobs
	SaveJobs()
	mutex.Unlock()
}

func TogglePause(jobName string) {
	mutex.Lock()
	for i, j := range jobs {
		if j.JobName == jobName {
			jobs[i].Paused = !jobs[i].Paused
			break
		}
	}
	SaveJobs()
	mutex.Unlock()
}

// NextBuildID 获取下一个 ID（必须在持有任务锁时调用，保证原子性）
func NextBuildID(jobName string) int {
	mutex.RLock()
	defer mutex.RUnlock()
	records := history[jobName]
	if len(records) == 0 {
		return 1
	}
	return records[0].BuildID + 1
}

func AddHistory(record models.BuildRecord) {
    mutex.Lock()
    defer mutex.Unlock()
    history[record.JobName] = append([]models.BuildRecord{record}, history[record.JobName]...)

    max := GetMaxHistory(record.JobName) // ← 改这一行
    if max <= 0 {
        max = 1000 // 安全兜底，防止无限增长
    }
    if len(history[record.JobName]) > max {
        history[record.JobName] = history[record.JobName][:max]
    }
    SaveHistory()
}
func UpdateHistoryStatus(jobName string, buildID int, status string, endTime int64) {
	mutex.Lock()
	defer mutex.Unlock()
	records := history[jobName]
	for i, r := range records {
		if r.BuildID == buildID {
			history[jobName][i].Status = status
			if endTime != 0 {
				history[jobName][i].EndTime = endTime
			}
			break
		}
	}
	SaveHistory()
}

func GetHistory(jobName string) []models.BuildRecord {
	mutex.RLock()
	defer mutex.RUnlock()
	return history[jobName]
}

func GetRecord(jobName string, buildID int) *models.BuildRecord {
	mutex.RLock()
	defer mutex.RUnlock()
	for _, r := range history[jobName] {
		if r.BuildID == buildID {
			return &r
		}
	}
	return nil
}

func UpdateBuildName(jobName string, buildID int, name string) bool {
    mutex.Lock()
    defer mutex.Unlock()
    for i, r := range history[jobName] {
        if r.BuildID == buildID {
            history[jobName][i].DisplayName = name
            SaveHistory()
            return true
        }
    }
    return false
}