SHELL := /bin/bash
.SHELLFLAGS := -eu -o pipefail -c

DATE := $(shell date +%Y%m%d)
COUNT := $(shell git rev-list --count HEAD 2>/dev/null || echo 0)
MSG := $(shell git log -1 --pretty=%s 2>/dev/null || echo dev)

VERSION := $(DATE)-$(COUNT)

FLAGS := -X gokins/version.BuildDate=$(DATE) \
         -X gokins/version.CommitCount=$(COUNT) \
         -X 'gokins/version.GitMessage=$(MSG)'

GO ?= go

GOUIA_DIR ?= $(HOME)/gouia
UPLOADER ?= $(GOUIA_DIR)/bin/component-upload

STORAGE_ENV ?= $(if $(wildcard $(GOUIA_DIR)/.env.storage),$(GOUIA_DIR)/.env.storage,$(CURDIR)/.env.storage)

DIST_DIR := dist
UPLOAD_KIND := zip

.PHONY: all build build-all build-all-platforms
.PHONY: build-linux-amd64 build-arm64 build-armv7
.PHONY: build-windows-amd64 build-windows-arm64
.PHONY: build-updater build-updater-linux-amd64
.PHONY: build-updater-linux-arm64 build-updater-linux-armv7
.PHONY: build-updater-all
.PHONY: package-linux-amd64 package-linux-arm64 package-linux-armv7
.PHONY: package-windows-amd64 package-windows-arm64 package-all
.PHONY: run clean build-uploader upload
.PHONY: upload-linux-amd64 upload-linux-arm64 upload-linux-arm
.PHONY: upload-windows-amd64 upload-windows-arm64 upload-all

.DEFAULT_GOAL := build

# --------------------------------------------------
# 本机编译
# --------------------------------------------------

build:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins" .

# --------------------------------------------------
# Linux 主程序编译
# --------------------------------------------------

build-linux-amd64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins-linux-amd64" .

build-arm64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins-arm64" .

build-armv7:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins-armv7" .

# --------------------------------------------------
# Windows 主程序编译
# --------------------------------------------------

build-windows-amd64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins-windows-amd64.exe" .

build-windows-arm64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 $(GO) build -trimpath -ldflags "$(FLAGS)" -o "$(DIST_DIR)/gokins-windows-arm64.exe" .

# --------------------------------------------------
# Linux 自动升级器编译
# 独立程序，不影响 Gokins 主程序
# --------------------------------------------------

build-updater: build-updater-linux-amd64

build-updater-linux-amd64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -o "$(DIST_DIR)/gokins-updater-linux-amd64" ./cmd/updater

build-updater-linux-arm64:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -o "$(DIST_DIR)/gokins-updater-linux-arm64" ./cmd/updater

build-updater-linux-armv7:
	@mkdir -p "$(DIST_DIR)"
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 $(GO) build -trimpath -o "$(DIST_DIR)/gokins-updater-linux-armv7" ./cmd/updater

build-updater-all: build-updater-linux-amd64 build-updater-linux-arm64 build-updater-linux-armv7

# --------------------------------------------------
# 全平台主程序编译
# --------------------------------------------------

build-all: build-linux-amd64 build-arm64 build-armv7

build-all-platforms: build-linux-amd64 build-arm64 build-armv7 build-windows-amd64 build-windows-arm64

# --------------------------------------------------
# ZIP 打包
# 打包前自动编译对应架构 updater
# Linux 内部文件名：gokins
# Windows 内部文件名：gokins.exe
# --------------------------------------------------

package-linux-amd64: build-updater-linux-amd64 build-linux-amd64
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp "$(DIST_DIR)/gokins-linux-amd64" "$$tmp/gokins"; \
	rm -f "$(DIST_DIR)/gokins-linux-amd64.zip"; \
	zip -q -j "$(abspath $(DIST_DIR)/gokins-linux-amd64.zip)" "$$tmp/gokins"; \
	zip -T "$(DIST_DIR)/gokins-linux-amd64.zip"

package-linux-arm64: build-updater-linux-arm64 build-arm64
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp "$(DIST_DIR)/gokins-arm64" "$$tmp/gokins"; \
	rm -f "$(DIST_DIR)/gokins-linux-arm64.zip"; \
	zip -q -j "$(abspath $(DIST_DIR)/gokins-linux-arm64.zip)" "$$tmp/gokins"; \
	zip -T "$(DIST_DIR)/gokins-linux-arm64.zip"

package-linux-armv7: build-updater-linux-armv7 build-armv7
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp "$(DIST_DIR)/gokins-armv7" "$$tmp/gokins"; \
	rm -f "$(DIST_DIR)/gokins-linux-arm.zip"; \
	zip -q -j "$(abspath $(DIST_DIR)/gokins-linux-arm.zip)" "$$tmp/gokins"; \
	zip -T "$(DIST_DIR)/gokins-linux-arm.zip"

package-windows-amd64: build-windows-amd64
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp "$(DIST_DIR)/gokins-windows-amd64.exe" "$$tmp/gokins.exe"; \
	rm -f "$(DIST_DIR)/gokins-windows-amd64.zip"; \
	zip -q -j "$(abspath $(DIST_DIR)/gokins-windows-amd64.zip)" "$$tmp/gokins.exe"; \
	zip -T "$(DIST_DIR)/gokins-windows-amd64.zip"

package-windows-arm64: build-windows-arm64
	@tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	cp "$(DIST_DIR)/gokins-windows-arm64.exe" "$$tmp/gokins.exe"; \
	rm -f "$(DIST_DIR)/gokins-windows-arm64.zip"; \
	zip -q -j "$(abspath $(DIST_DIR)/gokins-windows-arm64.zip)" "$$tmp/gokins.exe"; \
	zip -T "$(DIST_DIR)/gokins-windows-arm64.zip"

package-all: package-linux-amd64 package-linux-arm64 package-linux-armv7 package-windows-amd64 package-windows-arm64

# --------------------------------------------------
# 运行
# --------------------------------------------------

run: build
	./$(DIST_DIR)/gokins

# --------------------------------------------------
# 清理
# --------------------------------------------------

clean:
	rm -rf "$(DIST_DIR)"

# --------------------------------------------------
# 上传工具
# --------------------------------------------------

build-uploader:
	@test -d "$(GOUIA_DIR)" || { echo "错误：找不到 Gouia 目录 $(GOUIA_DIR)"; exit 1; }
	@mkdir -p "$(dir $(UPLOADER))"
	cd "$(GOUIA_DIR)" && $(GO) build -trimpath -o "$(UPLOADER)" ./tools/component-upload

# --------------------------------------------------
# 通用上传
# --------------------------------------------------

upload: build-uploader
	@test -f "$(STORAGE_ENV)" || { echo "错误：找不到存储配置 $(STORAGE_ENV)"; exit 1; }
	@test -n "$(UPLOAD_PLATFORM)" || { echo "错误：缺少 UPLOAD_PLATFORM"; exit 1; }
	@test -n "$(UPLOAD_FILE)" || { echo "错误：缺少 UPLOAD_FILE"; exit 1; }
	@test -f "$(UPLOAD_FILE)" || { echo "错误：上传文件不存在 $(UPLOAD_FILE)"; exit 1; }
	zip -T "$(UPLOAD_FILE)"
	"$(UPLOADER)" \
		--env "$(STORAGE_ENV)" \
		--component gokins \
		--platform "$(UPLOAD_PLATFORM)" \
		--kind "$(UPLOAD_KIND)" \
		--file "$(UPLOAD_FILE)" \
		--version "$(VERSION)"

# --------------------------------------------------
# 分平台上传
# 上传前自动编译 updater、主程序并打包 ZIP
# --------------------------------------------------

upload-linux-amd64: package-linux-amd64
	$(MAKE) upload UPLOAD_PLATFORM=linux-amd64 UPLOAD_FILE="$(DIST_DIR)/gokins-linux-amd64.zip"

upload-linux-arm64: package-linux-arm64
	$(MAKE) upload UPLOAD_PLATFORM=linux-arm64 UPLOAD_FILE="$(DIST_DIR)/gokins-linux-arm64.zip"

upload-linux-arm: package-linux-armv7
	$(MAKE) upload UPLOAD_PLATFORM=linux-arm UPLOAD_FILE="$(DIST_DIR)/gokins-linux-arm.zip"

upload-windows-amd64: package-windows-amd64
	$(MAKE) upload UPLOAD_PLATFORM=windows-amd64 UPLOAD_FILE="$(DIST_DIR)/gokins-windows-amd64.zip"

upload-windows-arm64: package-windows-arm64
	$(MAKE) upload UPLOAD_PLATFORM=windows-arm64 UPLOAD_FILE="$(DIST_DIR)/gokins-windows-arm64.zip"

# --------------------------------------------------
# 全平台上传
# --------------------------------------------------

upload-all: upload-linux-amd64 upload-linux-arm64 upload-linux-arm upload-windows-amd64 upload-windows-arm64
	@echo ""
	@echo "======================================"
	@echo " GoKins 五个平台 ZIP 上传完成"
	@echo " 版本：$(VERSION)"
	@echo "======================================"
	@echo "Linux updater 已生成在 dist/ 目录（不会随主程序 ZIP 上传）"

