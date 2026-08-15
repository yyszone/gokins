package form_api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"gokins/notify/ntypes"
	"gokins/store"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Config struct {
	URL       string `json:"url"`
	Project   string `json:"project"`
	TTL       string `json:"ttl"`
	ServerURL string `json:"server_url"`
}

type Notifier struct {
	Cfg Config
}

func (n *Notifier) Send(msg ntypes.Message) error {
	if n.Cfg.URL == "" {
		return fmt.Errorf("API URL 不能为空")
	}

	// 优先取配置中的 ServerURL，若为空则取系统 Settings 中的设置
	serverBase := n.Cfg.ServerURL
	if serverBase == "" {
		s := store.GetSettings()
		serverBase = s.ServerURL
	}
	if serverBase == "" {
		serverBase = "http://192.168.31.166:8080" // 默认 fallback
	}

	// 对中文任务名进行 URL 编码（防止 Service Worker 报 Invalid URL 错误）
	escapedJobName := url.PathEscape(msg.JobName)
	jobDetailURL := fmt.Sprintf("%s/%s", strings.TrimRight(serverBase, "/"), escapedJobName)

	// 构造 actions JSON
	// ★ 关键修复：method 必须是 "GET"，浏览器收到后才会打开页签跳转网页！
	actions := []map[string]string{
		{
			"action": "open",
			"title":  "点击查看",
			"url":    jobDetailURL,
			"method": "GET", // 👈 这里改成 GET
		},
	}
	actionsBytes, _ := json.Marshal(actions)

	project := n.Cfg.Project
	if project == "" {
		project = "gokins"
	}
	ttl := n.Cfg.TTL
	if ttl == "" {
		ttl = "3600"
	}

	// 根据事件类型动态映射告警级别
	level := "info"
	switch msg.Event {
	case ntypes.EventFailure, ntypes.EventConsecutiveFail, ntypes.EventTimeout:
		level = "critical"
	case ntypes.EventAbort, ntypes.EventLongRunning:
		level = "warning"
	}

	// 构造 multipart/form-data 数据
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)

	writer.WriteField("title", msg.Title)
	writer.WriteField("message", msg.Content)
	writer.WriteField("level", level)
	writer.WriteField("project", project)
	writer.WriteField("ip", serverBase)
	writer.WriteField("ttl", ttl)
	writer.WriteField("actions", string(actionsBytes))

	writer.Close()

	req, err := http.NewRequest("POST", n.Cfg.URL, body)
	if err != nil {
		return err
	}

	req.Header.Set("Content-Type", writer.FormDataContentType())

	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return fmt.Errorf("推送接口返回错误状态码: %d", resp.StatusCode)
	}

	return nil
}