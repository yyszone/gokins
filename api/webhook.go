package api

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"gokins/runner"
	"gokins/store"
	"io"
	"net/http"
	"strings"
	"time"
)

// handleWebhook 接收 Git 平台 Push 事件，自动触发对应 Job 构建
//
// 请求格式：POST /api/webhook?job=<job_name>
//
// 认证方式（按优先级）：
//  1. GitHub：Header X-Hub-Signature-256: sha256=<hmac-sha256(body, token)>
//  2. GitLab：Header X-Gitlab-Token: <token>
//  3. 通用：  Query  ?token=<token>
//
// 当 Job.WebhookToken 为空时，跳过验证（仅限内网可信环境）
//
// 自动注入环境变量：BRANCH / GIT_REF / GIT_URL / GIT_REPO / COMMIT / COMMIT_SHORT
func handleWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	jobName := r.URL.Query().Get("job")
	if jobName == "" {
		http.Error(w, "Missing ?job= parameter", http.StatusBadRequest)
		return
	}

	job := store.GetJob(jobName)
	if job == nil {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}

	// 读取 body（限 1MB，防止 body 过大）
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "Failed to read body", http.StatusBadRequest)
		return
	}

	// Token 校验（仅当 Job 配置了 WebhookToken）
	if job.WebhookToken != "" {
		if !validateWebhookToken(r, body, job.WebhookToken) {
			http.Error(w, "Forbidden: invalid token", http.StatusForbidden)
			return
		}
	}
	// 解析 payload，提取 Git 变量
	params := extractGitParams(body)

	// 用 Job 参数默认值填充未传的参数
	for _, p := range job.Parameters {
		if _, exists := params[p.Name]; !exists {
			params[p.Name] = p.DefaultValue
		}
	}

	if _, err := runner.Enqueue(*job, params, time.Time{}); err != nil {
		if runner.IsMaintenance() {
			http.Error(w, "Gokins 正在维护升级，暂不接受 Webhook 任务", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "Webhook 任务入队失败: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status":"triggered"}`))
}

// validateWebhookToken 按平台类型校验签名 / token
func validateWebhookToken(r *http.Request, body []byte, secret string) bool {
	// GitHub: X-Hub-Signature-256: sha256=<hex>
	if sig := r.Header.Get("X-Hub-Signature-256"); sig != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		return hmac.Equal([]byte(sig), []byte(expected))
	}

	// GitLab: X-Gitlab-Token: <token>
	if tok := r.Header.Get("X-Gitlab-Token"); tok != "" {
		return tok == secret
	}

	// 通用: ?token=<token>
	return r.URL.Query().Get("token") == secret
}

// extractGitParams 从 GitHub / GitLab Push payload 中提取常用 CI 变量
func extractGitParams(body []byte) map[string]string {
	params := map[string]string{}

	var payload map[string]interface{}
	if err := json.NewDecoder(bytes.NewReader(body)).Decode(&payload); err != nil {
		return params // 非 JSON body（如 form post）直接返回空
	}

	// ref: "refs/heads/main" → BRANCH=main, GIT_REF=refs/heads/main
	if ref, ok := payload["ref"].(string); ok {
		params["GIT_REF"] = ref
		parts := strings.Split(ref, "/")
		params["BRANCH"] = parts[len(parts)-1]
	}

	// repository.clone_url / git_http_url / http_url → GIT_URL
	if repo, ok := payload["repository"].(map[string]interface{}); ok {
		for _, key := range []string{"clone_url", "git_http_url", "http_url"} {
			if url, ok := repo[key].(string); ok && url != "" {
				params["GIT_URL"] = url
				break
			}
		}
		if name, ok := repo["name"].(string); ok {
			params["GIT_REPO"] = name
		}
	}

	// commits[0].id → COMMIT / COMMIT_SHORT
	if commits, ok := payload["commits"].([]interface{}); ok && len(commits) > 0 {
		if commit, ok := commits[0].(map[string]interface{}); ok {
			if id, ok := commit["id"].(string); ok && id != "" {
				params["COMMIT"] = id
				if len(id) >= 8 {
					params["COMMIT_SHORT"] = id[:8]
				}
			}
		}
	}

	return params
}
