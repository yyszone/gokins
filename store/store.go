package store

import (
	"encoding/json"
	"fmt"
	"gokins/models"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const jobsFile = "jobs.json"
const historyFile = "history.json"

var (
	jobs    []models.Job
	history map[string][]models.BuildRecord
	mutex   sync.RWMutex

	historyTimer *time.Timer
	saveMutex    sync.Mutex

	// 保证异步保存和同步 Flush 不会同时写 history.json。
	historyWriteMu sync.Mutex
)

func Init() {
	history = make(map[string][]models.BuildRecord)
	LoadAll()
}

// ImportJobs 安全导入，跳过已存在的任务，返回 新增数 和 跳过数
func ImportJobs(imported []models.Job) (added int, skipped int) {
	mutex.Lock()
	defer mutex.Unlock()

	// 建立一个快速查找的 map
	existingMap := make(map[string]bool)
	for _, j := range jobs {
		existingMap[j.JobName] = true
	}

	for _, newJob := range imported {
		if existingMap[newJob.JobName] {
			skipped++
		} else {
			jobs = append(jobs, newJob)
			existingMap[newJob.JobName] = true
			added++
		}
	}

	if added > 0 {
		SaveJobs()
	}
	return added, skipped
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

// saveHistoryToDisk 将当前历史记录同步写入 history.json。
// 调用时由 historyWriteMu 保证只有一个写入者。
func saveHistoryToDisk() error {
	mutex.RLock()
	data, err := json.MarshalIndent(history, "", "  ")
	mutex.RUnlock()

	if err != nil {
		return fmt.Errorf("序列化构建历史失败: %w", err)
	}

	if err := os.WriteFile(historyFile, data, 0644); err != nil {
		return fmt.Errorf("写入构建历史失败: %w", err)
	}

	return nil
}

// SaveHistory 采用 Debounce（防抖）异步写入。
// 日常高频调用只更新定时器，不阻塞构建任务。
func SaveHistory() {
	saveMutex.Lock()
	defer saveMutex.Unlock()

	if historyTimer != nil {
		historyTimer.Stop()
	}

	historyTimer = time.AfterFunc(time.Second, func() {
		historyWriteMu.Lock()
		defer historyWriteMu.Unlock()

		if err := saveHistoryToDisk(); err != nil {
			fmt.Printf("[Store] 异步保存构建历史失败: %v\n", err)
		}
	})
}

// FlushHistory 停止尚未触发的防抖保存，并同步写入最新历史。
// 用于程序退出、升级维护等必须确保历史落盘的场景。
func FlushHistory() error {
	saveMutex.Lock()

	if historyTimer != nil {
		historyTimer.Stop()
		historyTimer = nil
	}

	saveMutex.Unlock()

	historyWriteMu.Lock()
	defer historyWriteMu.Unlock()

	if err := saveHistoryToDisk(); err != nil {
		return err
	}

	return nil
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

func SaveJobWithRename(job models.Job, oldName string) error {
	mutex.Lock()
	defer mutex.Unlock()

	// 如果涉及改名 (且新旧名字不同)
	if oldName != "" && oldName != job.JobName {
		// 1. 检查新名字是否已经存在，防止覆盖别人的任务
		for _, j := range jobs {
			if j.JobName == job.JobName {
				return fmt.Errorf("任务名 [%s] 已被占用", job.JobName)
			}
		}

		// 2. 修改 Jobs 数组
		for i, j := range jobs {
			if j.JobName == oldName {
				jobs[i] = job
				break
			}
		}

		// 3. 迁移构建历史 (History)
		if h, ok := history[oldName]; ok {
			for i := range h {
				h[i].JobName = job.JobName // 更新记录里的冗余字段
			}
			history[job.JobName] = h
			delete(history, oldName)
			SaveHistory()
		}

		// 4. 重命名物理日志文件夹
		os.Rename(filepath.Join("logs", oldName), filepath.Join("logs", job.JobName))
		// 👈 插入以下代码：迁移通知规则
		if rule := GetTaskNotifyRule(oldName); rule != nil {
			rule.JobName = job.JobName
			SaveTaskNotifyRule(*rule)
			DeleteTaskNotifyRule(oldName)
		}

	} else {
		// 常规保存或新建 (没有改名)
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
	}

	SaveJobs()
	return nil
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

	max := GetMaxHistory(record.JobName)
	if max <= 0 {
		max = 1000 // 安全兜底，防止无限增长
	}

	// 1. 截断内存中的历史记录
	if len(history[record.JobName]) > max {
		history[record.JobName] = history[record.JobName][:max]
	}
	SaveHistory()

	// 2. 深拷贝一份当前有效的记录名单
	validRecords := make([]models.BuildRecord, len(history[record.JobName]))
	copy(validRecords, history[record.JobName])

	// 3. 异步扫描并删除无用的物理文件
	go cleanPhysicalLogs(record.JobName, validRecords)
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

// EnforceAllHistoryLimits 供保存设置时全局调用
func EnforceAllHistoryLimits() {
	mutex.Lock()
	defer mutex.Unlock()

	changed := false
	for _, job := range jobs {
		max := GetMaxHistory(job.JobName)
		if max <= 0 {
			max = 1000
		}

		records := history[job.JobName]
		if len(records) > max {
			history[job.JobName] = records[:max]
			changed = true
		}

		// 深拷贝有效名单进行异步物理清理
		validRecords := make([]models.BuildRecord, len(history[job.JobName]))
		copy(validRecords, history[job.JobName])
		go cleanPhysicalLogs(job.JobName, validRecords)
	}

	if changed {
		SaveHistory()
	}
}

// ★ 新增：核心扫盘清理逻辑
// 扫描物理日志目录，找出所有不在 validRecords 里的孤儿日志文件并删除
func cleanPhysicalLogs(jobName string, validRecords []models.BuildRecord) {
	// 1. 把所有合法的日志文件名提取出来作为白名单
	validFiles := make(map[string]bool)
	for _, r := range validRecords {
		if r.LogFile != "" {
			validFiles[filepath.Base(r.LogFile)] = true // filepath.Base 提取纯文件名，如 "21.log"
		}
	}

	// 2. 找到该任务的物理日志目录
	logDir := filepath.Join("logs", jobName)
	entries, err := os.ReadDir(logDir)
	if err != nil {
		return // 如果文件夹不存在或无法读取则跳过
	}

	// 3. 遍历文件夹里的所有文件
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		// 如果真实存在的文件不在白名单里，格杀勿论！
		if !validFiles[entry.Name()] {
			deadFile := filepath.Join(logDir, entry.Name())
			os.Remove(deadFile)
			fmt.Printf("[Clean] 🗑 已自动删除过期/孤儿日志: %s\n", deadFile)
		}
	}
}
