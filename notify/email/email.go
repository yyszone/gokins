package email

import (
    "crypto/tls"
    "fmt"
    "gokins/notify/ntypes"
    "net/smtp"
    "strings"
)

type Config struct {
    Host     string `json:"host"`
    Port     string `json:"port"`
    User     string `json:"user"`
    Pass     string `json:"pass"`
    To       string `json:"to"`
    FromName string `json:"from_name"`
}

type Notifier struct{ Cfg Config }

func (e *Notifier) Send(msg ntypes.Message) error {
    c := e.Cfg
    if c.Host == "" || c.User == "" || c.To == "" {
        return fmt.Errorf("邮件配置不完整")
    }
    from := c.User
    if c.FromName != "" {
        from = fmt.Sprintf("%s <%s>", c.FromName, c.User)
    }
    raw := fmt.Sprintf(
        "From: %s\r\nTo: %s\r\nSubject: %s\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
        from, c.To, msg.Title, msg.Content,
    )
    addr := c.Host + ":" + c.Port
    auth := smtp.PlainAuth("", c.User, c.Pass, c.Host)
    toList := splitTrim(c.To)
    if c.Port == "465" {
        return sendTLS(addr, auth, c.User, toList, []byte(raw), c.Host)
    }
    return smtp.SendMail(addr, auth, c.User, toList, []byte(raw))
}

func sendTLS(addr string, auth smtp.Auth, from string, to []string, msg []byte, host string) error {
    conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, ServerName: host})
    if err != nil {
        return err
    }
    defer conn.Close()
    c, err := smtp.NewClient(conn, host)
    if err != nil {
        return err
    }
    defer c.Quit()
    if ok, _ := c.Extension("AUTH"); ok {
        if err = c.Auth(auth); err != nil {
            return fmt.Errorf("SMTP认证失败（请检查授权码）: %v", err)
        }
    }
    if err = c.Mail(from); err != nil { return err }
    for _, t := range to {
        if err = c.Rcpt(t); err != nil { return err }
    }
    w, err := c.Data()
    if err != nil { return err }
    w.Write(msg)
    return w.Close()
}

func splitTrim(s string) []string {
    parts := strings.Split(s, ",")
    for i := range parts {
        parts[i] = strings.TrimSpace(parts[i])
    }
    return parts
}