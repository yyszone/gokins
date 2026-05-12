# 变量
DATE    := $(shell date +%Y%m%d)
COUNT   := $(shell git rev-list --count HEAD 2>/dev/null || echo 0)
MSG     := $(shell git log -1 --pretty=%s 2>/dev/null || echo dev)
FLAGS   := -X gokins/version.BuildDate=$(DATE) \
           -X gokins/version.CommitCount=$(COUNT) \
           -X 'gokins/version.GitMessage=$(MSG)'

# 默认目标：直接 make 就行
.PHONY: build
build:
	go build -ldflags "$(FLAGS)" -o gokins .

# 新增：同时编译 本机架构 + arm64 架构
.PHONY: build-all
build-all: build build-arm64

# 新增：单独编译 Linux arm64 版本（给你的服务器用）
.PHONY: build-arm64
build-arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -ldflags "$(FLAGS)" -o gokins-arm64 .


# 顺便加个快速运行
.PHONY: run
run: build
	./gokins


