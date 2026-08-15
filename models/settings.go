// ── models/settings.go ──────────────────────────────────────
package models

type Settings struct {
	// 单独为某个 Job 设置最大历史条数，0 = 不限
	MaxHistoryPerJob map[string]int `json:"max_history_per_job"`
	// 全局默认最大条数，0 = 不限
	GlobalMaxHistory int `json:"global_max_history"`
	// 新增：单独为某个 Job 设置超时时间（分钟），0 = 不限
	TimeoutPerJob map[string]int `json:"timeout_per_job"`
	// 新增：全局默认超时时间（分钟），0 = 不限
	GlobalTimeout int `json:"global_timeout"`
	ServerURL        string         `json:"server_url"` // 新增：服务器外网/内网访问地址 (例如 http://192.168.31.166:8080)
	
}