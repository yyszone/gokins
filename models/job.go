package models

// Parameter 任务参数
type Parameter struct {
	Type         string   `json:"type"` // "String" 或 "Choice"
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	DefaultValue string   `json:"default_value"`
	Choices      []string `json:"choices"`
	TagMode      string   `json:"tag_mode,omitempty"`
	TagTemplate  string   `json:"tag_template,omitempty"`
	TagPattern   string   `json:"tag_pattern,omitempty"`
}

// Job 任务实体
type Job struct {
	JobName           string      `json:"job_name"`
	JobDescription    string      `json:"job_description"`
	BuildPeriodically []string    `json:"build_periodically"`
	ExecuteShell      []string    `json:"execute_shell"`
	Parameters        []Parameter `json:"parameters"`
	Paused            bool        `json:"paused"`
	// WebhookToken 用于 Git Webhook 身份验证
	// 留空则跳过验证（仅限内网可信环境）
	// GitHub 使用 HMAC-SHA256，GitLab / 通用使用明文 token 对比
	WebhookToken string `json:"webhook_token,omitempty"`
	// ★ 新增：如果配置了 DagTasks，则优先按 DAG 模式并发执行
	DagTasks []DagTask `json:"dag_tasks,omitempty"`
}

// BuildRecord 构建历史记录
type BuildRecord struct {
	BuildID     int    `json:"build_id"`
	JobName     string `json:"job_name"`
	StartTime   int64  `json:"start_time"` // 改为 int64 秒
	EndTime     int64  `json:"end_time"`   // 改为 int64 秒
	Status      string `json:"status"`     // RUNNING, SUCCESS, FAILED, ABORTED
	LogFile     string `json:"log_file"`
	DisplayName string `json:"display_name,omitempty"` // ★ 自定义标题

}

// DagTask DAG中的单个子任务
type DagTask struct {
	Name   string   `json:"name"`   // 任务名，必须唯一
	Script []string `json:"script"` // 要执行的 shell 脚本
	Needs  []string `json:"needs"`  // 依赖的前置任务 Name 列表
}
