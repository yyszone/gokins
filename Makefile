# 变量
DATE    := $(shell date +%Y%m%d)
COUNT   := $(shell git rev-list --count HEAD 2>/dev/null || echo 0)
MSG     := $(shell git log -1 --pretty=%s 2>/dev/null || echo dev)
FLAGS   := -X gokins/version.BuildDate=$(DATE) \
           -X gokins/version.CommitCount=$(COUNT) \
           -X 'gokins/version.GitMessage=$(MSG)'

# 默认目标：直接 make 编译本机架构
.PHONY: build
build:
	go build -ldflags "$(FLAGS)" -o gokins .

# 编译：本机架构 + Linux arm64
.PHONY: build-all
build-all: build build-arm64

# 单独编译 Linux arm64 版本（服务器用）
.PHONY: build-arm64
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(FLAGS)" -o gokins-arm64 .

# 新增：编译 Linux arm32 (ARMv7, 如玩客云 S805 / 树莓派 32 位)
.PHONY: build-armv7
build-armv7:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -ldflags "$(FLAGS)" -o gokins-armv7 .


# 新增：编译 Windows amd64 (x86_64) 版本
.PHONY: build-windows-amd64
build-windows-amd64:
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -ldflags "$(FLAGS)" -o gokins-windows-amd64.exe .

# 新增：编译 Windows arm64 版本
.PHONY: build-windows-arm64
build-windows-arm64:
	CGO_ENABLED=0 GOOS=windows GOARCH=arm64 go build -ldflags "$(FLAGS)" -o gokins-windows-arm64.exe .

# 新增：一键全平台交叉编译（Linux 本机/arm64 + Windows amd64/arm64）
.PHONY: build-all-platforms
build-all-platforms: build build-arm64 build-armv7 build-windows-amd64 build-windows-arm64

# 快速运行
.PHONY: run
run: build
	./gokins

