package updater

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const testBinaryContent = "test-gokins-binary-v1"

type testPackage struct {
	manifest Manifest
	archive  []byte
	binary   []byte
}

func makeTestPackage(t *testing.T, platform string) testPackage {
	t.Helper()

	binaryName, err := expectedBinary(platform)
	if err != nil {
		t.Fatal(err)
	}

	binary := []byte(testBinaryContent)

	hash := sha256.Sum256(binary)
	binaryHash := hex.EncodeToString(hash[:])

	var archiveData []byte
	archivePath := filepath.Join(t.TempDir(), "test.zip")

	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}

	writer := zip.NewWriter(file)

	entry, err := writer.Create(binaryName)
	if err != nil {
		t.Fatal(err)
	}

	if _, err := entry.Write(binary); err != nil {
		t.Fatal(err)
	}

	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	archiveData, err = os.ReadFile(archivePath)
	if err != nil {
		t.Fatal(err)
	}

	archiveHash := sha256.Sum256(archiveData)

	manifest := Manifest{
		SchemaVersion: manifestSchemaVersion,
		Platform:      platform,
		File:          "gokins-" + platform + ".zip",
		Binary:        binaryName,
		ArchiveSHA256: hex.EncodeToString(archiveHash[:]),
		BinarySHA256:  binaryHash,
		ArchiveSize:   int64(len(archiveData)),
		BinarySize:    int64(len(binary)),
		Version:       "test-version",
		UpdatedAt:     "2026-12-28T00:00:00Z",
	}

	return testPackage{
		manifest: manifest,
		archive:  archiveData,
		binary:   binary,
	}
}

func newTestUpdateServer(
	t *testing.T,
	pkg testPackage,
) *httptest.Server {
	t.Helper()

	mux := http.NewServeMux()

	mux.HandleFunc("/linux-amd64/manifest.json", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		_ = json.NewEncoder(w).Encode(pkg.manifest)
	})

	mux.HandleFunc("/linux-amd64/gokins-linux-amd64.zip", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		_, _ = w.Write(pkg.archive)
	})

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	return server
}

func testConfig(server *httptest.Server, target string) Config {
	return Config{
		BaseURL:    server.URL,
		TargetPath: target,
		Platform:   "linux-amd64",
		HTTPClient: server.Client(),
	}
}

func writeOldBinary(t *testing.T, target string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(target, []byte("old-gokins-binary"), 0755); err != nil {
		t.Fatal(err)
	}
}

func readBinary(t *testing.T, target string) string {
	t.Helper()

	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

func TestPreparePackageDoesNotModifyTarget(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")
	server := newTestUpdateServer(t, pkg)

	target := filepath.Join(t.TempDir(), "gokins")
	writeOldBinary(t, target)

	prepared, err := PreparePackage(
		context.Background(),
		testConfig(server, target),
	)
	if err != nil {
		t.Fatalf("PreparePackage 失败: %v", err)
	}
	defer prepared.Cleanup()

	if got := readBinary(t, target); got != "old-gokins-binary" {
		t.Fatalf("准备阶段修改了正式程序: %q", got)
	}

	if prepared.stagePath == "" {
		t.Fatal("准备文件路径为空")
	}

	if _, err := os.Stat(prepared.stagePath); err != nil {
		t.Fatalf("准备文件不存在: %v", err)
	}

	if prepared.manifest.Version != "test-version" {
		t.Fatalf(
			"版本不匹配: got=%s",
			prepared.manifest.Version,
		)
	}
}

func TestInstallPreparedPackage(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")
	server := newTestUpdateServer(t, pkg)

	target := filepath.Join(t.TempDir(), "gokins")
	writeOldBinary(t, target)

	cfg := testConfig(server, target)

	prepared, err := PreparePackage(context.Background(), cfg)
	if err != nil {
		t.Fatalf("PreparePackage 失败: %v", err)
	}

	tempDir := prepared.tempDir

	result, err := InstallPreparedPackage(prepared, cfg)
	if err != nil {
		t.Fatalf("InstallPreparedPackage 失败: %v", err)
	}

	if result == nil {
		t.Fatal("安装结果为空")
	}

	if !result.Updated {
		t.Fatal("Updated 应为 true")
	}

	if result.Version != "test-version" {
		t.Fatalf("版本不匹配: %s", result.Version)
	}

	if got := readBinary(t, target); got != testBinaryContent {
		t.Fatalf("安装结果不正确: %q", got)
	}

	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("安装成功后临时目录未清理: %v", err)
	}

	if prepared.tempDir != "" {
		t.Fatal("Cleanup 后 tempDir 应为空")
	}
}

func TestInstallPreparedPackageRejectsTamperedBinary(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")
	server := newTestUpdateServer(t, pkg)

	target := filepath.Join(t.TempDir(), "gokins")
	writeOldBinary(t, target)

	cfg := testConfig(server, target)

	prepared, err := PreparePackage(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Cleanup()

	// 模拟准备文件被篡改。
	if err := os.WriteFile(
		prepared.stagePath,
		[]byte("tampered-binary"),
		0755,
	); err != nil {
		t.Fatal(err)
	}

	_, err = InstallPreparedPackage(prepared, cfg)
	if err == nil {
		t.Fatal("篡改文件应该校验失败")
	}

	if got := readBinary(t, target); got != "old-gokins-binary" {
		t.Fatalf("校验失败后旧程序被修改: %q", got)
	}
}

func TestInstallPreparedPackageRejectsDifferentTarget(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")
	server := newTestUpdateServer(t, pkg)

	target := filepath.Join(t.TempDir(), "gokins")
	otherTarget := filepath.Join(t.TempDir(), "other-gokins")

	writeOldBinary(t, target)
	writeOldBinary(t, otherTarget)

	cfg := testConfig(server, target)

	prepared, err := PreparePackage(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer prepared.Cleanup()

	otherConfig := testConfig(server, otherTarget)

	_, err = InstallPreparedPackage(prepared, otherConfig)
	if err == nil {
		t.Fatal("不应该允许安装到不同目标")
	}

	if got := readBinary(t, target); got != "old-gokins-binary" {
		t.Fatalf("原目标被意外修改: %q", got)
	}

	if got := readBinary(t, otherTarget); got != "old-gokins-binary" {
		t.Fatalf("其他目标被意外修改: %q", got)
	}
}

func TestApplyPackageCompatibility(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")
	server := newTestUpdateServer(t, pkg)

	target := filepath.Join(t.TempDir(), "gokins")
	writeOldBinary(t, target)

	result, err := ApplyPackage(
		context.Background(),
		testConfig(server, target),
	)
	if err != nil {
		t.Fatalf("ApplyPackage 失败: %v", err)
	}

	if result == nil || !result.Updated {
		t.Fatal("ApplyPackage 更新结果不正确")
	}

	if got := readBinary(t, target); got != testBinaryContent {
		t.Fatalf("旧接口安装结果不正确: %q", got)
	}
}

func TestPreparePackageRejectsInvalidManifest(t *testing.T) {
	mux := http.NewServeMux()

	mux.HandleFunc("/linux-amd64/manifest.json", func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		manifest := Manifest{
			SchemaVersion: 999,
			Platform:      "linux-amd64",
		}
		_ = json.NewEncoder(w).Encode(manifest)
	})

	server := httptest.NewServer(mux)
	defer server.Close()

	target := filepath.Join(t.TempDir(), "gokins")
	writeOldBinary(t, target)

	_, err := PreparePackage(
		context.Background(),
		testConfig(server, target),
	)
	if err == nil {
		t.Fatal("错误 Manifest 应该被拒绝")
	}

	if got := readBinary(t, target); got != "old-gokins-binary" {
		t.Fatalf("Manifest 校验失败后旧程序被修改: %q", got)
	}
}

func TestInstallPreparedPackageRejectsNil(t *testing.T) {
	_, err := InstallPreparedPackage(nil, Config{})
	if err == nil {
		t.Fatal("nil PreparedPackage 应该返回错误")
	}
}

func TestPreparedPackageCleanup(t *testing.T) {
	dir := t.TempDir()
	tempDir := filepath.Join(dir, "prepared")

	if err := os.MkdirAll(tempDir, 0700); err != nil {
		t.Fatal(err)
	}

	stage := filepath.Join(tempDir, "gokins")
	if err := os.WriteFile(stage, []byte("test"), 0700); err != nil {
		t.Fatal(err)
	}

	prepared := &PreparedPackage{
		tempDir:   tempDir,
		stagePath: stage,
	}

	if err := prepared.Cleanup(); err != nil {
		t.Fatal(err)
	}

	if prepared.tempDir != "" || prepared.stagePath != "" {
		t.Fatal("清理后路径字段应为空")
	}

	if _, err := os.Stat(tempDir); !os.IsNotExist(err) {
		t.Fatalf("临时目录仍然存在: %v", err)
	}
}

func TestResolveConfigRejectsUnsupportedPlatform(t *testing.T) {
	_, _, err := resolveConfig(Config{
		BaseURL:    "https://example.com",
		TargetPath: filepath.Join(t.TempDir(), "gokins"),
		Platform:   "unsupported-platform",
	})

	if err == nil {
		t.Fatal("不支持的平台应该返回错误")
	}
}

func TestTestPackageManifestSize(t *testing.T) {
	pkg := makeTestPackage(t, "linux-amd64")

	if pkg.manifest.ArchiveSize != int64(len(pkg.archive)) {
		t.Fatal("测试 ZIP 大小不匹配")
	}

	if pkg.manifest.BinarySize != int64(len(pkg.binary)) {
		t.Fatal("测试二进制大小不匹配")
	}

	if pkg.manifest.Version == "" {
		t.Fatal("测试版本不能为空")
	}

	_ = fmt.Sprintf("%s", pkg.manifest.Version)
}
