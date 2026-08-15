package api

import (
    "encoding/json"
    "gokins/notify"
    "gokins/store"
    "net/http"
    "strconv"
	"log"
)

func handleNotifyMeta(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(map[string]interface{}{
        "channel_types": []map[string]string{
            {"value": "dingtalk", "label": "钉钉机器人"},
            {"value": "email",    "label": "邮箱 (QQ/163/企业)"},
            {"value": "wecom",    "label": "企业微信机器人"},
            {"value": "webhook",  "label": "Webhook (飞书/自定义)"},
            {"value": "form_api", "label": "Form API (notify.yysresume)"},
        },
        "events": []map[string]string{
            {"value": "start",            "label": "🚀 任务开始"},
            {"value": "success",          "label": "✅ 执行成功"},
            {"value": "failure",          "label": "❌ 执行失败"},
            {"value": "abort",            "label": "⛔ 手动终止"},
            {"value": "timeout",          "label": "⏰ 执行超时"},
            {"value": "recovered",        "label": "🔄 故障恢复（上次失败→本次成功）"},
            {"value": "consecutive_fail", "label": "🔥 连续失败 N 次"},
            {"value": "long_running",     "label": "⚠️ 运行时间超过阈值"},
        },
    })
}

func handleNotifyChannels(w http.ResponseWriter, r *http.Request) {
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(store.GetNotifyChannels())
}

func handleNotifyChannelSave(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        http.Error(w, "Method Not Allowed", 405); return
    }
    var c store.NotifyChannel
    if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
        http.Error(w, "invalid json", 400); return
    }
    store.SaveNotifyChannel(&c)
    w.Header().Set("Content-Type", "application/json")
    json.NewEncoder(w).Encode(c)
}

func handleNotifyChannelDelete(w http.ResponseWriter, r *http.Request) {
    id, _ := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
    if id == 0 { http.Error(w, "invalid id", 400); return }
    store.DeleteNotifyChannel(id)
    w.WriteHeader(http.StatusNoContent)
}

func handleNotifyChannelTest(w http.ResponseWriter, r *http.Request) {
    if r.Method != http.MethodPost {
        http.Error(w, "Method Not Allowed", 405); return
    }
    var c store.NotifyChannel
    if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
        http.Error(w, "invalid json", 400); return
    }
    if err := notify.TestChannel(c); err != nil {
        http.Error(w, err.Error(), 400); return
    }
    w.Write([]byte(`{"ok":true}`))
}

func handleNotifyRule(w http.ResponseWriter, r *http.Request) {
    jobName := r.URL.Query().Get("job")
    if jobName == "" { http.Error(w, "missing job", 400); return }

    switch r.Method {
    case http.MethodGet:
        rule := store.GetTaskNotifyRule(jobName)
        if rule == nil {
            rule = &store.TaskNotifyRule{
                JobName: jobName, ChannelIDs: []int64{}, Events: []string{},
            }
        }
        w.Header().Set("Content-Type", "application/json")
        json.NewEncoder(w).Encode(rule)
    case http.MethodPost:
        var rule store.TaskNotifyRule
		if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
			log.Printf("[notify-error] JSON解析失败: %v", err)
			http.Error(w, "invalid json", 400); return
		}
		rule.JobName = jobName
		store.SaveTaskNotifyRule(rule)
		w.Write([]byte(`{"ok":true}`))
    default:
        http.Error(w, "Method Not Allowed", 405)
    }
}