package api

import (
	"encoding/json"
	"net/http"
)

// handleHealthz 提供不需要认证的本机健康检查。
//
// 只返回最基本的状态，不暴露版本、配置和内部运行信息。
func handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)

	_ = json.NewEncoder(w).Encode(map[string]string{
		"status": "ok",
	})
}
