# 🚀 Gokins - 微型自动化构建系统

**Gokins** 是一个基于 Go 语言编写的轻量级、跨平台、无数据库依赖的 Jenkins 替代方案。它拥有极简的部署方式、现代化的 Butterfly 风格 UI，以及对 Python 等脚本实时流式输出的完美支持。

## ✨ 核心特性

- 📦 **纯文件存储 & 零依赖**：无需安装 MySQL 或 Redis，数据全量保存在本地 `jobs.json` 和 `history.json` 中。支持将 Vue3 前端界面与 Go 后端一起编译为单个二进制文件，即插即用。
- 🎨 **现代化 Butterfly UI**：采用 TailwindCSS + Vue3 构建了具有毛玻璃、沉浸式卡片和 Mac 终端风格控制台的精美前端。
- 🔄 **智能兼容 Jenkins**：
  - 自动将 Jenkins 的 `H * * * *` 轮询语法转译为标准 Cron。
  - 导入支持自动修复未格式化的 Python 字典数据（如单引号、`None`、`True` 转换）。
- ⚙️ **跨平台执行引擎**：在 Linux 上自动使用 `bash`，在 Windows 上自动生成 `.bat` 并运行。
- 💡 **强悍的实时日志**：彻底解决 Python 等脚本的“块缓冲”问题。底层强行注入 `PYTHONUNBUFFERED=1` 环境变量，结合 I/O 管道流与 `fsync`，实现真正毫秒级的日志实时上屏。
- 🔧 **参数化构建**：全面支持 `String` (文本) 和 `Choice` (下拉框) 动态传参。
- 🕹️ **生命周期控制**：支持手动触发、强制中断(Kill 进程树)、暂停/恢复定时器。

---

## 🛠️ 快速开始

### 1. 环境要求
- Go 1.18 或以上版本

### 2. 本地运行
```bash
# 1. 克隆代码或下载项目包后进入目录
cd gokins

# 2. 下载依赖
go mod tidy

# 3. 运行服务
go run main.go
```
启动后，浏览器访问：`http://localhost:8080`

### 3. 编译部署 (单文件)
Gokins 会通过 `//go:embed` 将前端 HTML 和 CSS 直接打包到程序内部，实现极致的单文件部署。

```bash
# 编译为 Linux 运行程序
GOOS=linux GOARCH=amd64 go build -o gokins main.go

# 编译为 Windows 运行程序
GOOS=windows GOARCH=amd64 go build -o gokins.exe main.go
```
将打包好的 `gokins` 丢到任意服务器，执行 `./gokins` 即可运行。

---

## 📡 API 调用文档

Gokins 提供了完整的 RESTful API，你可以通过脚本、其它系统、甚至是手机快捷指令轻松调用和控制任务。

### 1. 触发任务构建 (带参数)
- **接口**: `POST /api/run`
- **说明**: 立即执行某个任务，支持动态传入所需参数。
- **Body 参数 (JSON)**:
  - `job_name` (string, 必填): 任务名称。
  - `params` (object, 可选): 键值对形式的参数。
- **调用示例**:
  ```bash
  curl -X POST http://localhost:8080/api/run \
       -H "Content-Type: application/json" \
       -d '{"job_name": "充电", "params": {"charge_times": "40", "index": "mi13"}}'
  ```

### 2. 获取任务列表与状态
- **接口**: `GET /api/jobs`
- **说明**: 获取当前系统中所有的任务列表及它们当前的运行状态（是否正在运行、最后运行时间等）。
- **调用示例**:
  ```bash
  curl http://localhost:8080/api/jobs
  ```

### 3. 获取单任务详情与历史
- **接口**: `GET /api/job/detail?name={job_name}`
- **说明**: 获取任务的具体配置以及最近 50 次的构建历史 (`Build History`)。
- **调用示例**:
  ```bash
  curl "http://localhost:8080/api/job/detail?name=8点任务"
  ```

### 4. 获取实时/历史构建日志
- **接口**: `GET /api/logs?name={job_name}&build_id={build_id}`
- **说明**: 读取某个任务某次构建的日志。支持在运行中持续调用来获取最新输出。
- **调用示例**:
  ```bash
  curl "http://localhost:8080/api/logs?name=测试任务&build_id=15"
  ```

### 5. 强制中断运行中的任务
- **接口**: `GET /api/stop?name={job_name}`
- **说明**: 向目标任务发送 Cancel 信号，强制杀死正在执行的 Shell/Bat 进程。
- **调用示例**:
  ```bash
  curl "http://localhost:8080/api/stop?name=超时任务"
  ```

### 6. 暂停/恢复定时器
- **接口**: `GET /api/pause?name={job_name}`
- **说明**: 切换任务的定时器状态。如果当前为暂停，则恢复调度；如果正在调度，则暂停调度。
- **调用示例**:
  ```bash
  curl "http://localhost:8080/api/pause?name=凌晨同步"
  ```

### 7. 导出全量任务配置
- **接口**: `GET /api/export`
- **说明**: 获取系统内所有任务的配置文件（纯配置不含历史），常用于备份。前端调用时会触发浏览器直接下载 `gokins_jobs.json` 文件。
- **调用示例**:
  ```bash
  curl -o backup_jobs.json http://localhost:8080/api/export
  ```

### 8. 通过 API 导入任务配置
- **接口**: `POST /api/import`
- **说明**: 批量导入任务，会直接覆盖现有的配置并重新加载 Cron 引擎。
- **Body 参数**: 标准的 Gokins JSON 数组。
- **调用示例**:
  ```bash
  curl -X POST http://localhost:8080/api/import \
       -H "Content-Type: application/json" \
       -d '[{"job_name": "新任务", "execute_shell": ["echo 1"]}]'
  ```

---

## 📁 目录架构

```text
gokins/
├── main.go               # 引导启动入口
├── models/
│   └── job.go            # 核心数据模型 (Job, Parameter, BuildRecord)
├── store/
│   └── store.go          # 持久化层 (读写 jobs.json 与 history.json)
├── scheduler/
│   └── cron.go           # Cron 定时任务解析与调度引擎
├── runner/
│   └── runner.go         # 进程执行器，负责环境变量注入与实时日志落盘
├── api/
│   └── router.go         # RESTful HTTP API 路由处理器
└── ui/
    ├── ui.go             # go:embed 静态资源打包入口
    ├── index.html        # Vue3 SPA 单页应用视图
    └── assets/
        └── style.css     # Butterfly UI 全局样式表
```

## 📝 常见问题 (FAQ)

**Q: 为什么在 Windows 上运行包含 `cd /home/...` 的命令会失败？**  
A: Gokins 不会改变脚本本身的内容。如果你是从 Jenkins(Linux) 导出的数据，但将其跑在 Windows 上，路径找不到自然会报错。请确保 Gokins 运行在符合脚本上下文的操作系统中。

**Q: 日志文件存放在哪里？会无限增大吗？**  
A: 日志存放在 Gokins 同目录下的 `logs/` 文件夹中。系统目前保留最近 50 次的构建历史 (`history.json`)，你可以通过外部 Shell 定期清理更早的 `.log` 物理文件以释放空间。前端读取日志时默认限制拉取最后 `100KB`，以防游览器卡死。