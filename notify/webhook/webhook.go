package webhook

import (
    "bytes"
    "encoding/json"
    "fmt"
    "gokins/notify/ntypes"
    "net/http"
    "strings"
    "text/template"
)

type Config struct {
    URL     string            `json:"url"`
    Method  string            `json:"method"`
    Headers map[string]string `json:"headers"`
    BodyTpl string            `json:"body_tpl"`
}

type Notifier struct{ Cfg Config }

func (w *Notifier) Send(msg ntypes.Message) error {
    if w.Cfg.URL == "" {
        return fmt.Errorf("Webhook URL 未配置")
    }
    method := w.Cfg.Method
    if method == "" {
        method = "POST"
    }
    req, err := http.NewRequest(method, w.Cfg.URL, strings.NewReader(w.renderBody(msg)))
    if err != nil {
        return err
    }
    req.Header.Set("Content-Type", "application/json")
    for k, v := range w.Cfg.Headers {
        req.Header.Set(k, v)
    }
    resp, err := http.DefaultClient.Do(req)
    if err != nil {
        return err
    }
    defer resp.Body.Close()
    return nil
}

func (w *Notifier) renderBody(msg ntypes.Message) string {
    if w.Cfg.BodyTpl == "" {
        b, _ := json.Marshal(map[string]interface{}{
            "msg_type": "text",
            "content":  map[string]string{"text": msg.Title + "\n" + msg.Content},
        })
        return string(b)
    }
    tpl, err := template.New("").Parse(w.Cfg.BodyTpl)
    if err != nil {
        return w.Cfg.BodyTpl
    }
    var buf bytes.Buffer
    tpl.Execute(&buf, msg)
    return buf.String()
}