package api

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"os"

	"gokins/runner"
	"gokins/scheduler"
)

const updateTokenHeader = "X-Gokins-Update-Token"

func validUpdateToken(r *http.Request) bool {
	expected := os.Getenv("GOKINS_UPDATE_TOKEN")
	provided := r.Header.Get(updateTokenHeader)

	if expected == "" || provided == "" {
		return false
	}

	return subtle.ConstantTimeCompare(
		[]byte(expected),
		[]byte(provided),
	) == 1
}

func maintenanceJSON(w http.ResponseWriter, status int, value interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func handleMaintenanceBegin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !validUpdateToken(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// 先冻结任务入口和队列消费，再暂停 Cron。
	runner.BeginMaintenance()
	scheduler.PauseForMaintenance()

	maintenanceJSON(w, http.StatusOK, runner.GetMaintenanceStatus())
}

func handleMaintenanceStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !validUpdateToken(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	maintenanceJSON(w, http.StatusOK, runner.GetMaintenanceStatus())
}

func handleMaintenanceCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	if !validUpdateToken(r) {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return
	}

	// 先恢复 Cron，再解除队列闸门，避免恢复瞬间漏掉定时任务。
	runner.EndMaintenance()
	scheduler.ResumeAfterMaintenance()

	maintenanceJSON(w, http.StatusOK, runner.GetMaintenanceStatus())
}