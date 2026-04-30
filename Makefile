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

# 顺便加个快速运行
.PHONY: run
run: build
	./gokins