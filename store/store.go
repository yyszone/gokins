package store

import (
	"encoding/json"
	"gokins/models"
	"os"
	"sync"
)

const jobsFile = "jobs.json"
const historyFile = "history.json"

var (
	jobs    []models.Job
	history map[string][]models.BuildRecord // jobName -> records
	mutex   sync.RWMutex
)

func Init() {
	history = make(map[string][]models.BuildRecord)
	LoadAll()
}

func LoadAll() {
	mutex.Lock()
	defer mutex.Unlock()
	
	// 加载 Jobs
	data, err := os.ReadFile(jobsFile)
	if err == nil {
		json.Unmarshal(data, &jobs)
	}

	// 加载 History
	hData, err := os.ReadFile(historyFile)
	if err == nil {
		json.Unmarshal(hData, &history)
	}
}

func SaveJobs() {
	data, _ := json.MarshalIndent(jobs, "", "  ")
	os.WriteFile(jobsFile, data, 0644)
}

func SaveHistory() {
	data, _ := json.MarshalIndent(history, "", "  ")
	os.WriteFile(historyFile, data, 0644)
}

// --- Jobs API ---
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
	delete(history, jobName) // 删除对应的历史记录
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

// --- History API ---
func GenerateBuildID(jobName string) int {
	mutex.RLock()
	defer mutex.RUnlock()
	records := history[jobName]
	if len(records) == 0 {
		return 1
	}
	return records[0].BuildID + 1 // 假设索引0总是最新的
}

func AddHistory(record models.BuildRecord) {
	mutex.Lock()
	defer mutex.Unlock()
	// 把新记录插到最前面
	history[record.JobName] = append([]models.BuildRecord{record}, history[record.JobName]...)
	// 保留最近 50 条
	if len(history[record.JobName]) > 50 {
		history[record.JobName] = history[record.JobName][:50]
	}
	SaveHistory()
}

func UpdateHistoryStatus(jobName string, buildID int, status string) {
	mutex.Lock()
	defer mutex.Unlock()
	records := history[jobName]
	for i, r := range records {
		if r.BuildID == buildID {
			history[jobName][i].Status = status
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