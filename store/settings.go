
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
    }
    data, err := os.ReadFile(settingsFile)
    if err != nil {
        return
    }
    json.Unmarshal(data, &settings)
    if settings.MaxHistoryPerJob == nil {
        settings.MaxHistoryPerJob = map[string]int{}
    }
}

func GetSettings() models.Settings {
    settingsMu.RLock()
    defer settingsMu.RUnlock()
    // 深拷贝 map，避免外部修改
    cp := models.Settings{
        GlobalMaxHistory: settings.GlobalMaxHistory,
        MaxHistoryPerJob: make(map[string]int, len(settings.MaxHistoryPerJob)),
    }
    for k, v := range settings.MaxHistoryPerJob {
        cp.MaxHistoryPerJob[k] = v
    }
    return cp
}

func SaveSettings(s models.Settings) {
	settingsMu.Lock()
	if s.MaxHistoryPerJob == nil {
		s.MaxHistoryPerJob = map[string]int{}
	}
	settings = s
	data, _ := json.MarshalIndent(s, "", "  ")
	os.WriteFile(settingsFile, data, 0644)
	settingsMu.Unlock() // ★ 必须在这里先解锁，否则下面的 EnforceAllHistoryLimits 会造成互相死锁

	// ★ 主动触发一次全量清理，物理删除多余的 log 文件，让页面保存设置后立即生效！
	EnforceAllHistoryLimits()
}
// GetMaxHistory 返回某个 Job 实际生效的最大历史条数，0 = 不限
func GetMaxHistory(jobName string) int {
    settingsMu.RLock()
    defer settingsMu.RUnlock()
    if v, ok := settings.MaxHistoryPerJob[jobName]; ok && v > 0 {
        return v
    }
    return settings.GlobalMaxHistory // 0 = 不限
}
