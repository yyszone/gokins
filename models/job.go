package models

// Parameter 任务参数
type Parameter struct {
	Type         string   `json:"type"`          // "String" 或 "Choice"
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	DefaultValue string   `json:"default_value"`
	Choices      []string `json:"choices"`
}

// Job 任务实体
type Job struct {
	JobName           string      `json:"job_name"`
	JobDescription    string      `json:"job_description"`
	BuildPeriodically []string    `json:"build_periodically"`
	ExecuteShell      []string    `json:"execute_shell"`
	Parameters        []Parameter `json:"parameters"`
	Paused            bool        `json:"paused"`
}

// BuildRecord 构建历史记录
type BuildRecord struct {
	BuildID   int    `json:"build_id"`
	JobName   string `json:"job_name"`
	StartTime string `json:"start_time"`
	EndTime   string `json:"end_time"` // 新增：记录结束时间
	Status    string `json:"status"`   // RUNNING, SUCCESS, FAILED, ABORTED
	LogFile   string `json:"log_file"`
}