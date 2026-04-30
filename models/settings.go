// ── models/settings.go ──────────────────────────────────────
package models

type Settings struct {
    // 单独为某个 Job 设置最大历史条数，0 = 不限
    MaxHistoryPerJob map[string]int `json:"max_history_per_job"`
    // 全局默认最大条数，0 = 不限
    GlobalMaxHistory int `json:"global_max_history"`
}


