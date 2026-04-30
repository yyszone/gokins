package api

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
)

var sessionToken = mustGenToken()

func mustGenToken() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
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

		// 2. 检查 Session Cookie (浏览器访问)
		if cookie, err := r.Cookie("gokins_session"); err == nil && cookie.Value == sessionToken {
			next.ServeHTTP(w, r)
			return
		}

		// 3. 检查 HTTP Basic Auth (API 请求或初次登录)
		u, p, ok := r.BasicAuth()
		if ok && u == user && p == pass {
			// 认证通过 -> 写 Cookie 并放行
			http.SetCookie(w, &http.Cookie{
				Name:     "gokins_session",
				Value:    sessionToken,
				Path:     "/",
				MaxAge:   86400,
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
			})
			next.ServeHTTP(w, r)
			return
		}

		// 4. 重点：如果没有认证
		// 如果访问的是根路径 "/"，直接重定向到 "/login"
		if r.URL.Path == "/" {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}

		// 如果是其他 API 请求，返回 401 (不带 WWW-Authenticate Header)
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