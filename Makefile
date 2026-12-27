
# GoKins build and release
SHELL := /bin/bash

DATE    := $(shell date +%Y%m%d)
COUNT   := $(shell git rev-list --count HEAD 2>/dev/null || echo 0)
MSG     := $(shell git log -1 --pretty=%s 2>/dev/null || echo dev)
VERSION := $(DATE)-$(COUNT)

FLAGS := -X gokins/version.BuildDate=$(DATE) \
         -X gokins/version.CommitCount=$(COUNT) \
         -X 'gokins/version.GitMessage=$(MSG)'

GO          ?= go
GOUIA_DIR   ?= $(HOME)/gouia
UPLOADER    ?= $(GOUIA_DIR)/bin/component-upload
STORAGE_ENV ?= $(if $(wildcard $(GOUIA_DIR)/.env.storage),$(GOUIA_DIR)/.env.storage,$(CURDIR)/.env.storage)
UPLOAD_KIND ?= binary

.PHONY: build build-linux-amd64 build-arm64 build-armv7 \
        build-windows-amd64 build-windows-arm64 \
        build-all build-all-platforms run \
        build-uploader upload upload-linux-amd64 \
        upload-linux-arm64 upload-linux-armv7 \
        upload-windows-amd64 upload-windows-arm64 upload-all

# 默认编译当前机器架构
build:
	$(GO) build -ldflags "$(FLAGS)" -o gokins .

# Linux amd64
build-linux-amd64:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -ldflags "$(FLAGS)" -o gokins-linux-amd64 .

# Linux arm64
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -ldflags "$(FLAGS)" -o gokins-arm64 .

# Linux ARMv7，上传平台名统一为 linux-arm
build-armv7:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 $(GO) build -ldflags "$(FLAGS)" -o gokins-armv7 .

# Windows amd64
build-windows-amd64:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 $(GO) build -ldflags "$(FLAGS)" -o gokins-windows-amd64.exe .

# Windows arm64
build-windows-arm64:
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 $(GO) build -ldflags "$(FLAGS)" -o gokins-windows-arm64.exe .

# 保留原有目标
build-all: build build-arm64

# 全平台编译
build-all-platforms: build-linux-amd64 build-arm64 build-armv7 build-windows-amd64 build-windows-arm64

run: build
	./gokins

# 编译 Gouia 共享组件上传器
build-uploader:
	@test -d "$(GOUIA_DIR)" || { echo "找不到 Gouia 目录：$(GOUIA_DIR)"; exit 1; }
	cd "$(GOUIA_DIR)" && $(GO) build -trimpath -o "$(UPLOADER)" ./tools/component-upload

# 通用上传入口
# 示例：make upload UPLOAD_PLATFORM=linux-amd64 UPLOAD_FILE=gokins-linux-amd64
upload: build-uploader
	@test -f "$(STORAGE_ENV)" || { echo "找不到 B2 配置：$(STORAGE_ENV)"; exit 1; }
	@test -n "$(UPLOAD_PLATFORM)" || { echo "请指定 UPLOAD_PLATFORM"; exit 1; }
	@test -n "$(UPLOAD_FILE)" || { echo "请指定 UPLOAD_FILE"; exit 1; }
	@test -f "$(UPLOAD_FILE)" || { echo "文件不存在：$(UPLOAD_FILE)"; exit 1; }
	"$(UPLOADER)" --env "$(STORAGE_ENV)" --component gokins --platform "$(UPLOAD_PLATFORM)" --kind "$(UPLOAD_KIND)" --file "$(UPLOAD_FILE)" --version "$(VERSION)"

# Linux amd64
upload-linux-amd64: build-linux-amd64
	$(MAKE) upload UPLOAD_PLATFORM=linux-amd64 UPLOAD_FILE=gokins-linux-amd64

# Linux arm64
upload-linux-arm64: build-arm64
	$(MAKE) upload UPLOAD_PLATFORM=linux-arm64 UPLOAD_FILE=gokins-arm64

# Linux ARMv7
upload-linux-armv7: build-armv7
	$(MAKE) upload UPLOAD_PLATFORM=linux-arm UPLOAD_FILE=gokins-armv7

# Windows amd64
upload-windows-amd64: build-windows-amd64
	$(MAKE) upload UPLOAD_PLATFORM=windows-amd64 UPLOAD_FILE=gokins-windows-amd64.exe

# Windows arm64
upload-windows-arm64: build-windows-arm64
	$(MAKE) upload UPLOAD_PLATFORM=windows-arm64 UPLOAD_FILE=gokins-windows-arm64.exe

# 全平台编译并上传
upload-all: upload-linux-amd64 upload-linux-arm64 upload-linux-armv7 upload-windows-amd64 upload-windows-arm64
