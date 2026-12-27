package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
)

// 从本地 session.key 文件读取 Token，不存在则生成并写入，保证服务重启后 Token 不变
var sessionToken = getOrGenSessionToken()

func getOrGenSessionToken() string {
	tokenFile := "session.key"
	// 1. 尝试从本地文件读取已有的 Token
	if data, err := os.ReadFile(tokenFile); err == nil && len(data) == 32 {
		return string(data)
	}

	// 2. 如果文件不存在或格式不正确，重新生成并写入本地保存
	b := make([]byte, 16)
	rand.Read(b)
	token := hex.EncodeToString(b)
	_ = os.WriteFile(tokenFile, []byte(token), 0600)
	return token
}

func BasicAuth(next http.Handler) http.Handler {
	user := getEnv("GOKINS_USER", "yys")
	pass := getEnv("GOKINS_PASS", "123456")

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. 放行白名单：Webhook、登录页、静态资源
		if strings.HasPrefix(r.URL.Path, "/api/webhook") ||
			r.URL.Path == "/login" ||
			strings.HasPrefix(r.URL.Path, "/assets/") {
			next.ServeHTTP(w, r)
			return
		}
		// 维护 API 使用独立 Token，不需要暴露 Basic Auth 密码给更新器。
		// 具体维护操作仍会在 maintenance.go 中再次校验 Token。
		if strings.HasPrefix(r.URL.Path, "/api/maintenance/") &&
			validUpdateToken(r) {
			next.ServeHTTP(w, r)
			return
		}
		// 2. 检查 Session Cookie (浏览器访问)
		if cookie, err := r.Cookie("gokins_session"); err == nil && cookie.Value == sessionToken {
			next.ServeHTTP(w, r)
			return
		}

		// 3. 检查 HTTP Basic Auth (API 请求或初次登录)
		u, p, ok := r.BasicAuth()
		if ok && u == user && p == pass {
			// 认证通过 -> 写永久 Cookie 并放行
			http.SetCookie(w, &http.Cookie{
				Name:     "gokins_session",
				Value:    sessionToken,
				Path:     "/",
				MaxAge:   86400 * 365 * 10, // ★ 设置为 10 年（相当于永久登录）
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			next.ServeHTTP(w, r)
			return
		}

		// 4. 如果未认证：所有非 API 请求重定向到 "/login"
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}

		// 如果是 API 请求，返回 401
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte("Unauthorized"))
	})
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}