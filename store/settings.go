// ── store/settings.go ───────────────────────────────────────
package store

import (
	"encoding/json"
	"gokins/models"
	"os"
	"strings"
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
		StaticReports:    []models.StaticReport{},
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
	if settings.StaticReports == nil {
		settings.StaticReports = []models.StaticReport{}
	}
}

func GetSettings() models.Settings {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	// 深拷贝，避免外部并发读写导致 Panic
	cp := models.Settings{
		GlobalMaxHistory: settings.GlobalMaxHistory,
		GlobalTimeout:    settings.GlobalTimeout, // 新增
		ServerURL:        settings.ServerURL,
		MaxHistoryPerJob: make(map[string]int, len(settings.MaxHistoryPerJob)),
		TimeoutPerJob:    make(map[string]int, len(settings.TimeoutPerJob)), // 新增
		StaticReports:    append([]models.StaticReport(nil), settings.StaticReports...),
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
	if s.StaticReports == nil {
		s.StaticReports = []models.StaticReport{}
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

// GetStaticReport 按访问标识读取单条配置，不复制整份配置列表。
func GetStaticReport(slug string) (models.StaticReport, bool) {
	settingsMu.RLock()
	defer settingsMu.RUnlock()
	for _, report := range settings.StaticReports {
		if report.Enabled && strings.EqualFold(report.Slug, slug) {
			return report, true
		}
	}
	return models.StaticReport{}, false
}
