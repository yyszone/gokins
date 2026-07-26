// ── store/settings.go ───────────────────────────────────────
package store

import (
	"encoding/json"
	"gokins/models"
	"os"
	"sync"
)

const settingsFile = "settings.json"

var (
	settingsMu sync.RWMutex
	settings   models.Settings
)

func InitSettings() {
	settingsMu.Lock()
	defer settingsMu.Unlock()
	settings = models.Settings{
		MaxHistoryPerJob: map[string]int{},
		TimeoutPerJob:    map[string]int{}, // 初始化新增字段
	}
	data, err := os.ReadFile(settingsFile)
	if err != nil {
		return
	}
	json.Unmarshal(data, &settings)
	if settings.MaxHistoryPerJob == nil {
		settings.MaxHistoryPerJob = map[string]int{}
	}
	if settings.TimeoutPerJob == nil { // 容错检查
		settings.TimeoutPerJob = map[string]int{}
	}
}

func GetSettings() models.Settings {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	// 深拷贝，避免外部并发读写导致 Panic
	cp := models.Settings{
		GlobalMaxHistory: settings.GlobalMaxHistory,
		GlobalTimeout:    settings.GlobalTimeout, // 新增
		MaxHistoryPerJob: make(map[string]int, len(settings.MaxHistoryPerJob)),
		TimeoutPerJob:    make(map[string]int, len(settings.TimeoutPerJob)), // 新增
	}
	for k, v := range settings.MaxHistoryPerJob {
		cp.MaxHistoryPerJob[k] = v
	}
	for k, v := range settings.TimeoutPerJob {
		cp.TimeoutPerJob[k] = v
	}
	return cp
}

func SaveSettings(s models.Settings) {
	settingsMu.Lock()
	if s.MaxHistoryPerJob == nil {
		s.MaxHistoryPerJob = map[string]int{}
	}
	if s.TimeoutPerJob == nil {
		s.TimeoutPerJob = map[string]int{}
	}
	settings = s
	data, _ := json.MarshalIndent(s, "", "  ")
	os.WriteFile(settingsFile, data, 0644)
	settingsMu.Unlock() 

	EnforceAllHistoryLimits()
}

// GetMaxHistory 返回某个 Job 实际生效的最大历史条数，0 = 不限
func GetMaxHistory(jobName string) int {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	if v, ok := settings.MaxHistoryPerJob[jobName]; ok && v > 0 {
		return v
	}
	return settings.GlobalMaxHistory 
}

// 新增：GetJobTimeout 返回某个 Job 实际生效的超时时间（分钟），0 = 不限
func GetJobTimeout(jobName string) int {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	if v, ok := settings.TimeoutPerJob[jobName]; ok && v > 0 {
		return v
	}
	return settings.GlobalTimeout // 0 = 不限
}