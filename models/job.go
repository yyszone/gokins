package models

// JobStatus 定义任务运行时的状态（存放在内存中）
type JobStatus struct {
	IsRunning bool   `json:"is_running"`
	LastRun   string `json:"last_run"`
	LastError string `json:"last_error"`
	LogFile   string `json:"log_file"`
}

// JobView 用于 API 返回给前端的组合视图
type JobView struct {
	Job
	Status *JobStatus `json:"status"`
}

// Parameter 任务参数
type Parameter struct {
	Type         string   `json:"type"`          // "String" 或 "Choice"
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	DefaultValue string   `json:"default_value"`
	Choices      []string `json:"choices"`       // 当 Type 为 Choice 时使用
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
	Status    string `json:"status"` // RUNNING, SUCCESS, FAILED, ABORTED
	LogFile   string `json:"log_file"`
}