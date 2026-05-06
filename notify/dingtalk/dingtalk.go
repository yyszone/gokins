package dingtalk

import (
    "bytes"
    "crypto/hmac"
    "crypto/sha256"
    "encoding/base64"
    "encoding/json"
    "fmt"
    "gokins/notify/ntypes"
    "net/http"
    "net/url"
    "time"
)

type Config struct {
    Webhook string `json:"webhook"`
    Secret  string `json:"secret"`
}

type Notifier struct{ Cfg Config }

func (d *Notifier) Send(msg ntypes.Message) error {
    if d.Cfg.Webhook == "" {
        return fmt.Errorf("钉钉 Webhook 未配置")
    }
    addr := d.Cfg.Webhook
    if d.Cfg.Secret != "" {
        ts := time.Now().UnixNano() / 1e6
        str := fmt.Sprintf("%d\n%s", ts, d.Cfg.Secret)
        mac := hmac.New(sha256.New, []byte(d.Cfg.Secret))
        mac.Write([]byte(str))
        sign := url.QueryEscape(base64.StdEncoding.EncodeToString(mac.Sum(nil)))
        addr = fmt.Sprintf("%s&timestamp=%d&sign=%s", addr, ts, sign)
    }

    text := "### " + msg.Title + "\n\n" + msg.Content
    for _, m := range msg.AtMobiles {
        text += fmt.Sprintf("\n@%s", m)
    }

    payload := map[string]interface{}{
        "msgtype": "markdown",
        "markdown": map[string]string{
            "title": msg.Title,
            "text":  text,
        },
        "at": map[string]interface{}{
            "atMobiles": msg.AtMobiles,
            "isAtAll":   false,
        },
    }
    body, _ := json.Marshal(payload)
    req, err := http.NewRequest("POST", addr, bytes.NewBuffer(body))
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