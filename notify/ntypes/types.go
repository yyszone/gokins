package ntypes

// 事件常量
const (
    EventStart           = "start"
    EventSuccess         = "success"
    EventFailure         = "failure"
    EventAbort           = "abort"
    EventTimeout         = "timeout"
    EventRecovered       = "recovered"
    EventConsecutiveFail = "consecutive_fail"
    EventLongRunning     = "long_running"
)

// Message 通知消息体
type Message struct {
    Title     string
    Content   string
    Event     string
    JobName   string
    BuildID   int
    AtMobiles []string // 钉钉 @ 手机号
}

// Notifier 通知渠道接口
type Notifier interface {
    Send(msg Message) error
}