// ── api/settings.go ─────────────────────────────────────────
package api

import (
	"encoding/json"
	"fmt"
	"gokins/models"
	"gokins/store"
	"net/http"
	"regexp"
	"strings"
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
	if err := validateStaticReports(s.StaticReports); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	store.SaveSettings(s)
	w.WriteHeader(http.StatusOK)
}

// 导出系统配置（包含基本设置、通知渠道、通知规则）
func handleExportSettings(w http.ResponseWriter, r *http.Request) {
	payload := struct {
		Settings       models.Settings                 `json:"settings"`
		NotifyChannels []store.NotifyChannel           `json:"notify_channels"`
		NotifyRules    map[string]store.TaskNotifyRule `json:"notify_rules"`
	}{
		Settings:       store.GetSettings(),
		NotifyChannels: store.GetNotifyChannels(),
		NotifyRules:    store.GetNotifyRules(),
	}

	w.Header().Set("Content-Disposition", "attachment; filename=gokins_settings.json")
	w.Header().Set("Content-Type", "application/json")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	encoder.Encode(payload)
}

// 导入系统配置（覆盖基本设置与通知数据）
func handleImportSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Settings       models.Settings                 `json:"settings"`
		NotifyChannels []store.NotifyChannel           `json:"notify_channels"`
		NotifyRules    map[string]store.TaskNotifyRule `json:"notify_rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}

	// 保存基本设置
	if err := validateStaticReports(req.Settings.StaticReports); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	store.SaveSettings(req.Settings)

	// 导入通知配置（若 JSON 中包含此配置段）
	if req.NotifyChannels != nil || req.NotifyRules != nil {
		store.ImportNotifyData(req.NotifyChannels, req.NotifyRules)
	}

	w.WriteHeader(http.StatusOK)
}

var reportSlugPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func validateStaticReports(reports []models.StaticReport) error {
	seen := make(map[string]struct{}, len(reports))
	for i := range reports {
		r := &reports[i]
		r.Name = strings.TrimSpace(r.Name)
		r.Path = strings.TrimSpace(r.Path)
		r.Slug = strings.Trim(strings.TrimSpace(r.Slug), "/")
		if r.Name == "" || r.Path == "" || !reportSlugPattern.MatchString(r.Slug) {
			return fmt.Errorf("第 %d 个报告配置不完整：名称、目录和访问标识不能为空，标识仅允许字母、数字、下划线和短横线", i+1)
		}
		key := strings.ToLower(r.Slug)
		if _, ok := seen[key]; ok {
			return fmt.Errorf("报告访问标识重复：%s", r.Slug)
		}
		seen[key] = struct{}{}
	}
	return nil
}
