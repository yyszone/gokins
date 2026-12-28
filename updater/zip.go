
package updater

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	manifestSchemaVersion = 2
	maxManifestSize       = 64 * 1024
	maxArchiveSize        = 512 << 20 // 512 MiB
	maxBinarySize         = 256 << 20 // 256 MiB
)

// Manifest 与 Gouia ZIP 包格式保持一致。
type Manifest struct {
	SchemaVersion int    `json:"schema_version"`
	Platform      string `json:"platform"`
	File          string `json:"file"`
	Binary        string `json:"binary"`
	ArchiveSHA256 string `json:"archive_sha256"`
	BinarySHA256  string `json:"binary_sha256"`
	ArchiveSize   int64  `json:"archive_size"`
	BinarySize    int64  `json:"binary_size"`
	Version       string `json:"version,omitempty"`
	UpdatedAt     string `json:"updated_at"`
}

// Config 是更新所需的配置。
//
// BaseURL 示例：
// https://example.com/file/my-bucket/备份/components/gokins
//
// 最终访问：
// <BaseURL>/<platform>/manifest.json
// <BaseURL>/<platform>/<manifest.File>
type Config struct {
	BaseURL    string
	TargetPath string
	Platform   string
	HTTPClient *http.Client
}

// Result 是更新结果。
type Result struct {
	Updated  bool
	Version  string
	Platform string
	Binary   string
}

// CurrentPlatform 获取 GoKins 发布平台名称。
func CurrentPlatform() (string, error) {
	switch runtime.GOOS + "/" + runtime.GOARCH {
	case "linux/amd64":
		return "linux-amd64", nil
	case "linux/arm64":
		return "linux-arm64", nil
	case "linux/arm":
		return "linux-arm", nil
	case "windows/amd64":
		return "windows-amd64", nil
	case "windows/arm64":
		return "windows-arm64", nil
	default:
		return "", fmt.Errorf(
			"不支持的更新平台: %s/%s",
			runtime.GOOS,
			runtime.GOARCH,
		)
	}
}

func expectedBinary(platform string) (string, error) {
	switch platform {
	case "linux-amd64", "linux-arm64", "linux-arm":
		return "gokins", nil
	case "windows-amd64", "windows-arm64":
		return "gokins.exe", nil
	default:
		return "", fmt.Errorf("不支持的平台: %s", platform)
	}
}

func newHTTPClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}

	return &http.Client{
		Timeout: 10 * time.Minute,
	}
}

func getURL(baseURL string, platform string, filename string) string {
	return strings.TrimRight(baseURL, "/") +
		"/" + platform +
		"/" + path.Base(filename)
}

func sha256File(filename string) (string, int64, error) {
	file, err := os.Open(filename)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()

	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return "", 0, err
	}

	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func validSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}

	_, err := hex.DecodeString(value)
	return err == nil
}

func downloadFile(
	ctx context.Context,
	client *http.Client,
	url string,
	target string,
	maxSize int64,
) (string, int64, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		url,
		nil,
	)
	if err != nil {
		return "", 0, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", 0, fmt.Errorf(
			"下载返回 HTTP %d: %s",
			resp.StatusCode,
			resp.Status,
		)
	}

	if resp.ContentLength > maxSize {
		return "", 0, fmt.Errorf(
			"下载文件超过限制: %d > %d",
			resp.ContentLength,
			maxSize,
		)
	}

	file, err := os.OpenFile(
		target,
		os.O_CREATE|os.O_EXCL|os.O_WRONLY,
		0600,
	)
	if err != nil {
		return "", 0, err
	}

	hash := sha256.New()
	writer := io.MultiWriter(file, hash)

	size, copyErr := io.Copy(
		writer,
		io.LimitReader(resp.Body, maxSize+1),
	)

	syncErr := file.Sync()
	closeErr := file.Close()

	if copyErr != nil {
		return "", 0, copyErr
	}
	if syncErr != nil {
		return "", 0, syncErr
	}
	if closeErr != nil {
		return "", 0, closeErr
	}
	if size > maxSize {
		return "", 0, fmt.Errorf("下载文件超过大小限制")
	}

	return hex.EncodeToString(hash.Sum(nil)), size, nil
}

func downloadManifest(
	ctx context.Context,
	client *http.Client,
	url string,
) (*Manifest, error) {
	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		url,
		nil,
	)
	if err != nil {
		return nil, err
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取 Manifest 失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"Manifest 返回 HTTP %d",
			resp.StatusCode,
		)
	}

	data, err := io.ReadAll(
		io.LimitReader(resp.Body, maxManifestSize+1),
	)
	if err != nil {
		return nil, err
	}
	if len(data) > maxManifestSize {
		return nil, fmt.Errorf("Manifest 文件过大")
	}

	var manifest Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("Manifest 格式错误: %w", err)
	}

	return &manifest, nil
}

func validateManifest(m *Manifest, platform string) error {
	if m.SchemaVersion != manifestSchemaVersion {
		return fmt.Errorf(
			"不支持的 Manifest 版本: %d",
			m.SchemaVersion,
		)
	}

	if m.Platform != platform {
		return fmt.Errorf(
			"平台不匹配: manifest=%s current=%s",
			m.Platform,
			platform,
		)
	}

	binary, err := expectedBinary(platform)
	if err != nil {
		return err
	}

	if m.Binary != binary {
		return fmt.Errorf(
			"二进制文件名不匹配: %s",
			m.Binary,
		)
	}

	if m.File != "gokins-"+platform+".zip" {
		return fmt.Errorf("ZIP 文件名不合法: %s", m.File)
	}

	if m.ArchiveSize <= 0 || m.ArchiveSize > maxArchiveSize {
		return fmt.Errorf("ZIP 文件大小不合法: %d", m.ArchiveSize)
	}

	if m.BinarySize <= 0 || m.BinarySize > maxBinarySize {
		return fmt.Errorf("二进制文件大小不合法: %d", m.BinarySize)
	}

	if !validSHA256(m.ArchiveSHA256) {
		return fmt.Errorf("ZIP SHA256 不合法")
	}

	if !validSHA256(m.BinarySHA256) {
		return fmt.Errorf("二进制 SHA256 不合法")
	}

	return nil
}

// extractBinary 只允许 ZIP 中存在一个指定名称的普通文件。
func extractBinary(
	archivePath string,
	targetPath string,
	manifest *Manifest,
) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("打开 ZIP 失败: %w", err)
	}
	defer reader.Close()

	if len(reader.File) != 1 {
		return fmt.Errorf(
			"ZIP 内容数量异常: 期望 1 个文件，实际 %d 个",
			len(reader.File),
		)
	}

	entry := reader.File[0]

	if entry.Name != manifest.Binary {
		return fmt.Errorf(
			"ZIP 内文件名不匹配: %s",
			entry.Name,
		)
	}

	if !entry.Mode().IsRegular() {
		return fmt.Errorf("ZIP 内不是普通文件")
	}

	if entry.UncompressedSize64 != uint64(manifest.BinarySize) {
		return fmt.Errorf(
			"ZIP 内文件大小不匹配: %d != %d",
			entry.UncompressedSize64,
			manifest.BinarySize,
		)
	}

	if entry.UncompressedSize64 > maxBinarySize {
		return fmt.Errorf("解压文件超过大小限制")
	}

	src, err := entry.Open()
	if err != nil {
		return err
	}
	defer src.Close()

	dst, err := os.OpenFile(
		targetPath,
		os.O_CREATE|os.O_EXCL|os.O_WRONLY,
		0700,
	)
	if err != nil {
		return err
	}

	hash := sha256.New()
	writer := io.MultiWriter(dst, hash)

	size, copyErr := io.Copy(
		writer,
		io.LimitReader(src, maxBinarySize+1),
	)

	syncErr := dst.Sync()
	closeErr := dst.Close()

	if copyErr != nil {
		return copyErr
	}
	if syncErr != nil {
		return syncErr
	}
	if closeErr != nil {
		return closeErr
	}

	if size != manifest.BinarySize {
		return fmt.Errorf(
			"解压后大小不匹配: %d != %d",
			size,
			manifest.BinarySize,
		)
	}

	actualHash := hex.EncodeToString(hash.Sum(nil))
	if !strings.EqualFold(actualHash, manifest.BinarySHA256) {
		return fmt.Errorf("解压后二进制 SHA256 校验失败")
	}

	return os.Chmod(targetPath, 0755)
}

// ApplyPackage 下载、校验并原子替换目标程序。
//
// 注意：此函数不会停止或重启 GoKins 服务。
// Linux 下运行中的进程继续使用旧 inode，替换后的文件供下次启动使用。
func ApplyPackage(ctx context.Context, cfg Config) (*Result, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("BaseURL 不能为空")
	}
	if cfg.TargetPath == "" {
		return nil, fmt.Errorf("TargetPath 不能为空")
	}

	platform := cfg.Platform
	if platform == "" {
		var err error
		platform, err = CurrentPlatform()
		if err != nil {
			return nil, err
		}
	}

	if _, err := expectedBinary(platform); err != nil {
		return nil, err
	}

	client := newHTTPClient(cfg.HTTPClient)

	target, err := filepath.Abs(cfg.TargetPath)
	if err != nil {
		return nil, err
	}

	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}

	// 不允许通过符号链接替换其他目标。
	if info, err := os.Lstat(target); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("目标不是普通文件: %s", target)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}

	// 同一目标同时只允许一个更新任务。
	lockPath := target + ".update.lock"
	lock, err := os.OpenFile(
		lockPath,
		os.O_CREATE|os.O_EXCL|os.O_WRONLY,
		0600,
	)
	if err != nil {
		if os.IsExist(err) {
			return nil, fmt.Errorf("已有更新任务正在执行")
		}
		return nil, err
	}
	_ = lock.Close()
	defer os.Remove(lockPath)

	manifestURL := getURL(cfg.BaseURL, platform, "manifest.json")

	manifest, err := downloadManifest(ctx, client, manifestURL)
	if err != nil {
		return nil, err
	}

	if err := validateManifest(manifest, platform); err != nil {
		return nil, err
	}

	// 下载和临时文件都放在目标目录，保证最终 rename 在同一文件系统。
	archivePath := filepath.Join(
		dir,
		".gokins-download-"+manifest.File,
	)
	stagePath := target + ".update"

	_ = os.Remove(archivePath)
	_ = os.Remove(stagePath)

	defer os.Remove(archivePath)
	defer os.Remove(stagePath)

	archiveURL := getURL(cfg.BaseURL, platform, manifest.File)

	archiveHash, archiveSize, err := downloadFile(
		ctx,
		client,
		archiveURL,
		archivePath,
		maxArchiveSize,
	)
	if err != nil {
		return nil, err
	}

	if archiveSize != manifest.ArchiveSize {
		return nil, fmt.Errorf(
			"ZIP 大小不匹配: %d != %d",
			archiveSize,
			manifest.ArchiveSize,
		)
	}

	if !strings.EqualFold(archiveHash, manifest.ArchiveSHA256) {
		return nil, fmt.Errorf("ZIP SHA256 校验失败")
	}

	if err := extractBinary(
		archivePath,
		stagePath,
		manifest,
	); err != nil {
		return nil, err
	}

	// 最后一步才替换正式文件。
	if err := os.Rename(stagePath, target); err != nil {
		return nil, fmt.Errorf("原子替换失败: %w", err)
	}

	// 尽可能确保目录项变更落盘。
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}

	return &Result{
		Updated:  true,
		Version:  manifest.Version,
		Platform: platform,
		Binary:   manifest.Binary,
	}, nil
}

