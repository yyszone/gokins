
package main

import (

	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"runtime"
	"gokins/updater"
)

const (
	appDir     = "/root/gokins-app"
	binaryPath = appDir + "/gokins"
	service    = "gokins"
	envFile    = "/etc/gokins/gokins.env"
)

func command(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v: %w\n%s", name, args, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func request(method, url, token string) (*http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Gokins-Update-Token", token)
	return http.DefaultClient.Do(req)
}

func maintenanceBegin(api, token string) error {
	resp, err := request("POST", api+"/api/maintenance/begin", token)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	var result struct {
		Success       bool `json:"success"`
		SnapshotSaved bool `json:"snapshot_saved"`
		Error         string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || !result.Success || !result.SnapshotSaved {
		return fmt.Errorf("维护准备失败: HTTP %d, %s", resp.StatusCode, result.Error)
	}
	return nil
}

func waitHealth(api string) error {
	client := &http.Client{Timeout: 3 * time.Second}
	deadline := time.Now().Add(90 * time.Second)

	for time.Now().Before(deadline) {
		resp, err := client.Get(api + "/healthz")
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(2 * time.Second)
	}
	return fmt.Errorf("健康检查超时")
}

func copyFile(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, data, 0755); err != nil {
		return err
	}
	return os.Rename(tmp, dst)
}

func main() {
	baseURL := strings.TrimRight(os.Getenv("GOKINS_BASE_URL"), "/")
	api := strings.TrimRight(os.Getenv("GOKINS_API_URL"), "/")
	token := os.Getenv("GOKINS_UPDATE_TOKEN")

	if baseURL == "" || api == "" || token == "" {
		fmt.Fprintln(os.Stderr, "必须设置 GOKINS_BASE_URL、GOKINS_API_URL、GOKINS_UPDATE_TOKEN")
		os.Exit(1)
	}

	platform := ""
	switch {
	case runtime.GOOS == "linux" && runtime.GOARCH == "amd64":
		platform = "linux-amd64"
	case runtime.GOOS == "linux" && runtime.GOARCH == "arm64":
		platform = "linux-arm64"
	case runtime.GOOS == "linux" && runtime.GOARCH == "arm":
		platform = "linux-arm"
	default:
		fatal(fmt.Errorf("不支持的平台：%s/%s", runtime.GOOS, runtime.GOARCH))
	}
	cfg := updater.Config{
		BaseURL:    baseURL,
		TargetPath: binaryPath,
		Platform:   platform,
	}

	// 先下载并校验，整个过程不影响正在运行的 Gokins。
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	prepared, err := updater.PreparePackage(ctx, cfg)
	if err != nil {
		fatal(err)
	}
	defer prepared.Cleanup()

	// 只有维护 API 明确确认快照保存成功，才允许停服务。
	if err := maintenanceBegin(api, token); err != nil {
		fatal(err)
	}

	backup := binaryPath + ".bak"
	queueBackup := filepath.Join(appDir, "queue.json.updater-backup")

	if err := copyFile(binaryPath, backup); err != nil {
		cancelMaintenance(api, token)
		fatal(err)
	}

	// 保留一份快照副本，升级失败回滚时可恢复。
	if _, err := os.Stat(filepath.Join(appDir, "queue.json")); err == nil {
		if err := copyFile(filepath.Join(appDir, "queue.json"), queueBackup); err != nil {
			cancelMaintenance(api, token)
			fatal(err)
		}
	}

	if err := command("systemctl", "stop", service); err != nil {
		cancelMaintenance(api, token)
		fatal(err)
	}

	result, installErr := updater.InstallPreparedPackage(prepared, cfg)
	installed := result != nil && result.Updated
	if installErr != nil && !installed {
		rollback(backup, queueBackup)
		fatal(installErr)
	}

	if err := command("systemctl", "start", service); err != nil {
		rollback(backup, queueBackup)
		fatal(err)
	}

	if err := waitHealth(api); err != nil {
		_ = command("systemctl", "stop", service)
		rollback(backup, queueBackup)
		fatal(err)
	}

	_ = os.Remove(queueBackup)
	fmt.Printf("Gokins 更新成功：版本 %s，平台 %s\n", result.Version, result.Platform)
}

func cancelMaintenance(api, token string) {
	resp, err := request("POST", api+"/api/maintenance/cancel", token)
	if err == nil {
		resp.Body.Close()
	}
}

func rollback(backup, queueBackup string) {
	_ = command("systemctl", "stop", service)
	_ = copyFile(backup, binaryPath)

	// 如果新版本启动失败，恢复升级前的队列快照。
	if _, err := os.Stat(queueBackup); err == nil {
		_ = copyFile(queueBackup, filepath.Join(appDir, "queue.json"))
	}
	_ = command("systemctl", "start", service)
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "升级失败：", err)
	os.Exit(1)
}


