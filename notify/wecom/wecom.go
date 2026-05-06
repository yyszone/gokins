package wecom

import (
    "bytes"
    "encoding/json"
    "fmt"
    "gokins/notify/ntypes"
    "net/http"
)

type Config struct {
    Webhook string `json:"webhook"`
}

type Notifier struct{ Cfg Config }

func (w *Notifier) Send(msg ntypes.Message) error {
    if w.Cfg.Webhook == "" {
        return fmt.Errorf("企业微信 Webhook 未配置")
    }
    payload := map[string]interface{}{
        "msgtype": "markdown",
        "markdown": map[string]string{
            "content": "## " + msg.Title + "\n" + msg.Content,
        },
    }
    body, _ := json.Marshal(payload)
    req, err := http.NewRequest("POST", w.Cfg.Webhook, bytes.NewBuffer(body))
    if err != nil {
        return err
    }
    req.Header.Set("Content-Type", "application/json")
    resp, err := http.DefaultClient.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    return nil
}