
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
