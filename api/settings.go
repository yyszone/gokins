// ── api/settings.go ─────────────────────────────────────────
package api

import (
	"encoding/json"
	"gokins/models"
	"gokins/store"
	"net/http"
)

func handleGetSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(store.GetSettings())
}

func handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var s models.Settings
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	store.SaveSettings(s)
	w.WriteHeader(http.StatusOK)
}

// 新增：导出 settings 页面配置
func handleExportSettings(w http.ResponseWriter, r *http.Request) {
	s := store.GetSettings()
	w.Header().Set("Content-Disposition", "attachment; filename=gokins_settings.json")
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(s)
}

// 新增：导入 settings 页面配置
func handleImportSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var s models.Settings
	if err := json.NewDecoder(r.Body).Decode(&s); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	store.SaveSettings(s)
	w.WriteHeader(http.StatusOK)
}