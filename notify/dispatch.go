package notify

import (
    "encoding/json"
    "fmt"
    "gokins/notify/ntypes"
    "gokins/notify/dingtalk"
    "gokins/notify/email"
    "gokins/notify/wecom"
    "gokins/notify/webhook"
    "gokins/notify/form_api" 
    "gokins/store"
    "log"
    "strings"
    "sync"
    "time"
)

// 对外暴露事件常量（runner 直接用 notify.EventXxx）
const (
    EventStart           = ntypes.EventStart
    EventSuccess         = ntypes.EventSuccess
    EventFailure         = ntypes.EventFailure
    EventAbort           = ntypes.EventAbort
    EventTimeout         = ntypes.EventTimeout
    EventRecovered       = ntypes.EventRecovered
    EventConsecutiveFail = ntypes.EventConsecutiveFail
    EventLongRunning     = ntypes.EventLongRunning
)

// Dispatch 异步发送，不阻塞构建流程
func Dispatch(jobName string, buildID int, event, detail string) {
    go func() {
        if err := dispatch(jobName, buildID, event, detail); err != nil {
            log.Printf("[notify] job=%s event=%s err=%v", jobName, event, err)
        }
    }()
}

func dispatch(jobName string, buildID int, event, detail string) error {
    rule := store.GetTaskNotifyRule(jobName)
    if rule == nil || len(rule.Events) == 0 {
        return nil
    }

    extra := store.CheckDerivedEvents(jobName, event, rule)
    allEvents := append([]string{event}, extra...)

    var toSend []string
    for _, e := range allEvents {
        if containsStr(rule.Events, e) {
            toSend = append(toSend, e)
        }
    }
    if len(toSend) == 0 {
        return nil
    }

    channels := loadEnabledChannels(rule.ChannelIDs)
    if len(channels) == 0 {
        return nil
    }

    var wg sync.WaitGroup
    for _, ch := range channels {
        n, err := buildNotifier(ch)
        if err != nil {
            log.Printf("[notify] buildNotifier id=%d err=%v", ch.ID, err)
            continue
        }
        for _, ev := range toSend {
            wg.Add(1)
            go func(notifier ntypes.Notifier, e string) {
                defer wg.Done()
                msg := buildMessage(jobName, buildID, e, detail, rule)
                if sendErr := notifier.Send(msg); sendErr != nil {
                    log.Printf("[notify] send id=%d event=%s err=%v", ch.ID, e, sendErr)
                }
            }(n, ev)
        }
    }
    wg.Wait()
    return nil
}

// TestChannel 供 notify_handler 调用，发一条测试消息
func TestChannel(ch store.NotifyChannel) error {
    n, err := buildNotifier(ch)
    if err != nil {
        return err
    }
    return n.Send(ntypes.Message{
        Title:   "✅ Gokins 通知测试",
        Content: "渠道配置正确，消息发送成功！\n时间: " + time.Now().Format("2006-01-02 15:04:05"),
        Event:   ntypes.EventSuccess,
        JobName: "测试任务",
    })
}

// buildNotifier 工厂：根据渠道类型构造实现
func buildNotifier(ch store.NotifyChannel) (ntypes.Notifier, error) {
    switch ch.Type {
    case "dingtalk":
        var c dingtalk.Config
        json.Unmarshal([]byte(ch.Config), &c)
        return &dingtalk.Notifier{Cfg: c}, nil
    case "email":
        var c email.Config
        json.Unmarshal([]byte(ch.Config), &c)
        return &email.Notifier{Cfg: c}, nil
    case "wecom":
        var c wecom.Config
        json.Unmarshal([]byte(ch.Config), &c)
        return &wecom.Notifier{Cfg: c}, nil
    case "webhook":
        var c webhook.Config
        json.Unmarshal([]byte(ch.Config), &c)
        return &webhook.Notifier{Cfg: c}, nil
    
    case "form_api": // ★ 2. 补上 form_api 的分支
        var c form_api.Config
        json.Unmarshal([]byte(ch.Config), &c)
        return &form_api.Notifier{Cfg: c}, nil
    }

    return nil, fmt.Errorf("unknown channel type: %s", ch.Type)
}

func buildMessage(jobName string, buildID int, event, detail string, rule *store.TaskNotifyRule) ntypes.Message {
    labels := map[string]string{
        ntypes.EventStart:           "🚀 任务开始",
        ntypes.EventSuccess:         "✅ 执行成功",
        ntypes.EventFailure:         "❌ 执行失败",
        ntypes.EventAbort:           "⛔ 手动终止",
        ntypes.EventTimeout:         "⏰ 执行超时",
        ntypes.EventRecovered:       "🔄 故障已恢复",
        ntypes.EventConsecutiveFail: "🔥 连续失败",
        ntypes.EventLongRunning:     "⚠️ 运行时间过长",
    }
    label := labels[event]
    if label == "" {
        label = event
    }
    lines := []string{
        fmt.Sprintf("**任务**: %s", jobName),
        fmt.Sprintf("**构建**: #%d", buildID),
        fmt.Sprintf("**状态**: %s", label),
        fmt.Sprintf("**时间**: %s", time.Now().Format("2006-01-02 15:04:05")),
    }
    if event == ntypes.EventConsecutiveFail && rule != nil {
        lines = append(lines, fmt.Sprintf("**已连续失败**: %d 次", rule.ConsecutiveCount))
    }
    if detail != "" {
        lines = append(lines, "**详情**: "+detail)
    }
    msg := ntypes.Message{
        Title:   fmt.Sprintf("[Gokins] %s - %s", jobName, label),
        Content: strings.Join(lines, "\n"),
        Event:   event,
        JobName: jobName,
        BuildID: buildID,
    }
    if rule != nil && rule.AtMobiles != "" {
        for _, m := range strings.Split(rule.AtMobiles, ",") {
            if m = strings.TrimSpace(m); m != "" {
                msg.AtMobiles = append(msg.AtMobiles, m)
            }
        }
    }
    return msg
}

func loadEnabledChannels(ids []int64) []store.NotifyChannel {
    all := store.GetNotifyChannels()
    idSet := make(map[int64]bool, len(ids))
    for _, id := range ids {
        idSet[id] = true
    }
    var out []store.NotifyChannel
    for _, c := range all {
        if idSet[c.ID] && c.Enabled {
            out = append(out, c)
        }
    }
    return out
}

func containsStr(arr []string, s string) bool {
    for _, v := range arr {
        if v == s {
            return true
        }
    }
    return false
}