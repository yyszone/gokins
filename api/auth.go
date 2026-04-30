package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
)

// sessionToken 在进程启动时随机生成，进程重启后自动失效
var sessionToken = mustGenToken()

func mustGenToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// BasicAuth 中间件
// 认证顺序：
//  1. /api/webhook 路径 —— 有独立 token，跳过此中间件
//  2. Cookie gokins_session —— 浏览器已认证过（供 EventSource 使用）
//  3. HTTP Basic Auth   —— 首次认证，成功后写 cookie
//
// 凭据通过环境变量配置：
//
//	GOKINS_USER（默认 admin）
//	GOKINS_PASS（默认 gokins123）
func BasicAuth(next http.Handler) http.Handler {
	user := getEnv("GOKINS_USER", "admin")
	pass := getEnv("GOKINS_PASS", "gokins123")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. Webhook 走自己的 token 校验，不经过这里
		if strings.HasPrefix(r.URL.Path, "/api/webhook") {
			next.ServeHTTP(w, r)
			return
		}

		// 2. 检查 session cookie（EventSource 会自动携带 cookie）
		if cookie, err := r.Cookie("gokins_session"); err == nil && cookie.Value == sessionToken {
			next.ServeHTTP(w, r)
			return
		}

		// 3. Basic Auth 验证
		u, p, ok := r.BasicAuth()
		if !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="Gokins"`)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// 认证通过 → 写 session cookie，有效期 24h
		// HttpOnly + SameSite=Lax 防 XSS / CSRF
		http.SetCookie(w, &http.Cookie{
			Name:     "gokins_session",
			Value:    sessionToken,
			Path:     "/",
			MaxAge:   86400,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
		})

		next.ServeHTTP(w, r)
	})
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}