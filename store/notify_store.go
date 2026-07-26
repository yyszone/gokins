// store/notify_store.go
package store

import (
	"encoding/json"
	"log"
	"os"
	"sync"
	"time"
)

// ─────────────── 数据结构 ───────────────

// NotifyChannel 通知渠道（钉钉 / 邮件 / 企业微信 / Webhook）
type NotifyChannel struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`    // 显示名，如"研发群钉钉"
	Type    string `json:"type"`    // dingtalk / email / wecom / webhook
	Config  string `json:"config"`  // JSON 字符串，各渠道参数
	Enabled bool   `json:"enabled"`
}

// TaskNotifyRule 单个 Job 的通知规则
type TaskNotifyRule struct {
	JobName           string   `json:"job_name"`
	ChannelIDs        []int64  `json:"channel_ids"`
	Events            []string `json:"events"`
	ConsecutiveCount  int      `json:"consecutive_count"`   // 连续失败 N 次触发，0=每次都触发
	LongRunningMinute int      `json:"long_running_minute"` // 超过 N 分钟告警，0=不检测
	AtMobiles         string   `json:"at_mobiles"`          // 钉钉@手机号，逗号分隔
}

// ─────────────── 存储文件 + 内存 ───────────────

const (
	notifyChannelsFile = "notify_channels.json"
	notifyRulesFile    = "notify_rules.json"
)

var (
	notifyMu       sync.RWMutex
	notifyChannels []NotifyChannel
	notifyRules    map[string]TaskNotifyRule // key = job_name
	notifyIDSeq    int64
)

// InitNotify 在 main.go 的 store.InitNotify() 处调用
func InitNotify() {
	notifyMu.Lock()
	defer notifyMu.Unlock()

	// 加载渠道列表
	notifyChannels = []NotifyChannel{}
	if data, err := os.ReadFile(notifyChannelsFile); err == nil {
		json.Unmarshal(data, &notifyChannels)
	}
	// 续号：找已有最大 ID
	for _, c := range notifyChannels {
		if c.ID > notifyIDSeq {
			notifyIDSeq = c.ID
		}
	}

	// 加载任务规则
	notifyRules = map[string]TaskNotifyRule{}
	if data, err := os.ReadFile(notifyRulesFile); err == nil {
		json.Unmarshal(data, &notifyRules)
	}
}

// ─────────────── 渠道 CRUD ───────────────

func GetNotifyChannels() []NotifyChannel {
	notifyMu.RLock()
	defer notifyMu.RUnlock()
	out := make([]NotifyChannel, len(notifyChannels))
	copy(out, notifyChannels)
	return out
}

// SaveNotifyChannel 新增（ID=0）或更新（ID>0）
func SaveNotifyChannel(c *NotifyChannel) {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	if c.ID == 0 {
		notifyIDSeq++
		c.ID = notifyIDSeq
		notifyChannels = append(notifyChannels, *c)
	} else {
		for i, ch := range notifyChannels {
			if ch.ID == c.ID {
				notifyChannels[i] = *c
				break
			}
		}
	}
	saveNotifyChannels()
}

func DeleteNotifyChannel(id int64) {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	dst := notifyChannels[:0]
	for _, c := range notifyChannels {
		if c.ID != id {
			dst = append(dst, c)
		}
	}
	notifyChannels = dst
	saveNotifyChannels()
}

// ─────────────── 任务规则 CRUD ───────────────

func GetTaskNotifyRule(jobName string) *TaskNotifyRule {
	notifyMu.RLock()
	defer notifyMu.RUnlock()
	if r, ok := notifyRules[jobName]; ok {
		cp := r
		return &cp
	}
	return nil
}

func SaveTaskNotifyRule(r TaskNotifyRule) {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	notifyRules[r.JobName] = r
	saveNotifyRules()
}

func DeleteTaskNotifyRule(jobName string) {
	notifyMu.Lock()
	defer notifyMu.Unlock()
	delete(notifyRules, jobName)
	saveNotifyRules()
}

// ─────────────── 内部写盘 ───────────────

func saveNotifyChannels() {
	data, _ := json.MarshalIndent(notifyChannels, "", "  ")
	if err := os.WriteFile(notifyChannelsFile, data, 0644); err != nil {
		log.Println("[store] 保存通知渠道失败:", err)
	}
}

func saveNotifyRules() {
	data, _ := json.MarshalIndent(notifyRules, "", "  ")
	if err := os.WriteFile(notifyRulesFile, data, 0644); err != nil {
		log.Println("[store] 保存通知规则失败:", err)
	}
}

// ─────────────── 任务状态记忆（内存，重启归零） ───────────────
// 用于衍生事件：连续失败 / 故障恢复 / 长时间运行

var (
	taskStateMu     sync.Mutex
	consecutiveFail = map[string]int{}     // jobName -> 连续失败次数
	lastBuildResult = map[string]string{}  // jobName -> "success" | "failure"
	taskStartTime   = map[string]time.Time{}
)

// RecordBuildStart 记录任务开始时间（用于长时间运行检测）
func RecordBuildStart(jobName string) {
	taskStateMu.Lock()
	defer taskStateMu.Unlock()
	taskStartTime[jobName] = time.Now()
}

// CheckDerivedEvents 根据本次结果推导衍生事件
// baseEvent 传 "success" / "failure" / "abort" / "timeout"
// 返回额外需要触发的事件列表（可能为空）
func CheckDerivedEvents(jobName, baseEvent string, rule *TaskNotifyRule) []string {
	taskStateMu.Lock()
	defer taskStateMu.Unlock()

	var extra []string
	last := lastBuildResult[jobName]

	switch baseEvent {
	case "success":
		consecutiveFail[jobName] = 0
		// 上次失败，本次成功 → 故障恢复
		if last == "failure" {
			extra = append(extra, "recovered")
		}

	case "failure":
		consecutiveFail[jobName]++
		// 连续失败达到阈值
		if rule != nil && rule.ConsecutiveCount > 0 &&
			consecutiveFail[jobName] >= rule.ConsecutiveCount {
			extra = append(extra, "consecutive_fail")
		}
	}

	// 长时间运行检测（任何结束状态都检测）
	if rule != nil && rule.LongRunningMinute > 0 {
		if start, ok := taskStartTime[jobName]; ok {
			if time.Since(start).Minutes() >= float64(rule.LongRunningMinute) {
				extra = append(extra, "long_running")
			}
		}
	}

	// 更新上次结果（只记录成功/失败，终止和超时不覆盖）
	if baseEvent == "success" || baseEvent == "failure" {
		lastBuildResult[jobName] = baseEvent
	}

	return extra
}

// GetNotifyRules 返回所有通知规则副本
func GetNotifyRules() map[string]TaskNotifyRule {
	notifyMu.RLock()
	defer notifyMu.RUnlock()
	cp := make(map[string]TaskNotifyRule, len(notifyRules))
	for k, v := range notifyRules {
		cp[k] = v
	}
	return cp
}

// ImportNotifyData 覆盖式导入通知渠道与规则，并持久化写入文件
func ImportNotifyData(channels []NotifyChannel, rules map[string]TaskNotifyRule) {
	notifyMu.Lock()
	defer notifyMu.Unlock()

	// 导入渠道并重新计算自增 ID 序列
	notifyChannels = make([]NotifyChannel, len(channels))
	copy(notifyChannels, channels)
	notifyIDSeq = 0
	for _, c := range notifyChannels {
		if c.ID > notifyIDSeq {
			notifyIDSeq = c.ID
		}
	}
	saveNotifyChannels()

	// 导入任务通知规则
	notifyRules = make(map[string]TaskNotifyRule)
	for k, v := range rules {
		notifyRules[k] = v
	}
	saveNotifyRules()
}