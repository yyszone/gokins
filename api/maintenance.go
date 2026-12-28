package api

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"time"

	"gokins/runner"
	"gokins/scheduler"
)

const updateTokenHeader = "X-Gokins-Update-Token"

var maintenanceOpMu sync.Mutex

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

	maintenanceOpMu.Lock()
	defer maintenanceOpMu.Unlock()

	// 不依赖 HTTP 客户端连接状态，避免客户端断开导致维护等待提前取消。
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 先暂停 Cron，并等待正在执行的回调结束。
	if err := scheduler.PauseForMaintenanceAndWait(ctx); err != nil {
		maintenanceJSON(w, http.StatusServiceUnavailable, map[string]interface{}{
			"error":       "等待 Cron 回调结束超时，Cron 保持暂停；可以重试开始维护，或调用取消接口",
			"detail":      err.Error(),
			"maintenance": runner.GetMaintenanceStatus(),
		})
		return
	}

	// Cron 回调全部结束后，冻结任务入口。
	runner.BeginMaintenance()

	// 等待运行任务和已经到期的任务排空。
	if err := runner.WaitForMaintenance(ctx); err != nil {
		maintenanceJSON(w, http.StatusServiceUnavailable, map[string]interface{}{
			"error":       "任务队列尚未完全排空，维护状态保持开启；可以稍后重试或取消",
			"detail":      err.Error(),
			"maintenance": runner.GetMaintenanceStatus(),
		})
		return
	}

	// 只有快照成功落盘，才允许更新器替换程序。
	if err := runner.SaveQueueSnapshot(); err != nil {
		maintenanceJSON(w, http.StatusServiceUnavailable, map[string]interface{}{
			"error":       "队列快照保存失败，禁止更新；维护状态保持开启，可以检查磁盘后重试或取消",
			"detail":      err.Error(),
			"maintenance": runner.GetMaintenanceStatus(),
		})
		return
	}

	maintenanceJSON(w, http.StatusOK, map[string]interface{}{
		"success":        true,
		"snapshot_saved": true,
		"maintenance":    runner.GetMaintenanceStatus(),
	})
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

	maintenanceOpMu.Lock()
	defer maintenanceOpMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 先确认旧 Cron 回调已经结束。
	// 等待超时则保持维护状态，不删除快照、不恢复调度。
	if err := scheduler.PauseForMaintenanceAndWait(ctx); err != nil {
		maintenanceJSON(w, http.StatusServiceUnavailable, map[string]interface{}{
			"error":  "仍有 Cron 回调未结束，暂不能取消维护",
			"detail": err.Error(),
		})
		return
	}

	// 仅删除本次维护成功生成的快照。
	// 如果本次保存失败，原有快照不会被误删。
	if err := runner.DiscardQueueSnapshot(); err != nil {
		maintenanceJSON(w, http.StatusInternalServerError, map[string]interface{}{
			"error":  "删除本次维护快照失败，维护状态未解除",
			"detail": err.Error(),
		})
		return
	}

	// 快照清理成功后恢复任务入口。
	runner.EndMaintenance()

	// 恢复 Cron。这里仍然等待停止信号，防止旧回调和新调度重叠。
	if err := scheduler.ResumeAfterMaintenance(ctx); err != nil {
		maintenanceJSON(w, http.StatusServiceUnavailable, map[string]interface{}{
			"error":  "队列入口已恢复，但 Cron 恢复等待超时；可以重试取消维护",
			"detail": err.Error(),
		})
		return
	}

	maintenanceJSON(w, http.StatusOK, map[string]interface{}{
		"success":     true,
		"maintenance": runner.GetMaintenanceStatus(),
	})
}
