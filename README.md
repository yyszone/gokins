# Gokins

> 一个用 Go 编写的轻量级自动化构建系统，零依赖、单文件部署，可作为个人或小团队的 Jenkins 替代方案。

---

## 特性一览

| 特性 | 说明 |
|------|------|
| 零数据库依赖 | 数据全量存于本地 `jobs.json` / `history.json`，无需 MySQL / Redis |
| 单文件部署 | 通过 `go:embed` 将前端打包进二进制，丢到服务器直接运行 |
| 跨平台执行 | Linux 自动使用 `bash`，Windows 自动生成 `.bat` 运行 |
| 实时日志 | 强制注入 `PYTHONUNBUFFERED=1`，结合 I/O 管道实现毫秒级日志上屏 |
| Jenkins 兼容 | 自动转译 `H * * * *` 轮询语法，修复 Python dict 格式问题 |
| 参数化构建 | 支持 `String`（文本）和 `Choice`（下拉框）动态传参 |
| 生命周期控制 | 手动触发、强制中断（Kill 进程树）、暂停 / 恢复定时器 |
| 现代化 UI | TailwindCSS + Vue3，毛玻璃卡片 + Mac 终端风格控制台 |

---

## 快速开始

**环境要求**：Go 1.18+

```bash
# 克隆项目
git clone https://github.com/yourname/gokins && cd gokins

# 安装依赖
go mod tidy

# 启动（访问 http://localhost:8080）
go run main.go
```

**编译为单一二进制**

```bash
# Linux
GOOS=linux GOARCH=amd64 go build -o gokins main.go

# Windows
GOOS=windows GOARCH=amd64 go build -o gokins.exe main.go
```

将 `gokins` 文件上传到服务器，执行 `./gokins` 即可，无需任何额外依赖。

---

## 认证

Gokins 支持账号密码认证。所有 API 请求需在 Header 中携带认证信息。

**Basic Auth 方式（推荐用于脚本调用）**

```bash
curl -u "admin:yourpassword" http://localhost:8080/api/jobs
```

**Token 方式（推荐用于前端 / 长期集成）**

```bash
# 第一步：登录，获取 Token
curl -X POST http://localhost:8080/api/login \
     -H "Content-Type: application/json" \
     -d '{"username": "admin", "password": "yourpassword"}'
# 返回：{"token": "eyJ..."}

# 第二步：后续请求携带 Token
curl http://localhost:8080/api/jobs \
     -H "Authorization: Bearer eyJ..."
```

**前端 fetch 写法（Token 示例）**

```js
const token = localStorage.getItem('gokins_token')

const res = await fetch('/api/jobs', {
  headers: { 'Authorization': `Bearer ${token}` }
})
```

---

## API 文档

所有接口均需携带认证 Header（见上方认证章节）。

### 触发任务

```
POST /api/run
```

```json
// Body
{
  "job_name": "充电",
  "params": {
    "charge_times": "40",
    "index": "mi13"
  }
}
```

```bash
curl -X POST http://localhost:8080/api/run \
     -u "admin:yourpassword" \
     -H "Content-Type: application/json" \
     -d '{"job_name": "充电", "params": {"charge_times": "40"}}'
```

---

### 获取任务列表

```
GET /api/jobs
```

返回所有任务的名称、运行状态、上次执行时间。

```bash
curl -u "admin:yourpassword" http://localhost:8080/api/jobs
```

---

### 获取任务详情与历史

```
GET /api/job/detail?name={job_name}
```

返回任务配置及最近 50 次构建记录。

```bash
curl -u "admin:yourpassword" "http://localhost:8080/api/job/detail?name=8点任务"
```

---

### 查看构建日志

```
GET /api/logs?name={job_name}&build_id={build_id}
```

支持任务运行中反复调用以轮询最新输出（前端默认限制拉取最后 100KB）。

```bash
curl -u "admin:yourpassword" "http://localhost:8080/api/logs?name=测试任务&build_id=15"
```

---

### 强制中断任务

```
GET /api/stop?name={job_name}
```

向目标进程树发送 Cancel 信号，立即终止执行。

```bash
curl -u "admin:yourpassword" "http://localhost:8080/api/stop?name=超时任务"
```

---

### 暂停 / 恢复定时器

```
GET /api/pause?name={job_name}
```

切换任务调度状态：暂停中 → 恢复，运行中 → 暂停。

```bash
curl -u "admin:yourpassword" "http://localhost:8080/api/pause?name=凌晨同步"
```

---

### 导出全量配置

```
GET /api/export
```

导出所有任务配置（不含历史记录），用于备份或迁移。

```bash
curl -u "admin:yourpassword" -o backup_jobs.json http://localhost:8080/api/export
```

---

### 批量导入配置

```
POST /api/import
```

覆盖现有配置并重新加载 Cron 引擎。Body 为标准 Gokins JSON 数组。

```bash
curl -X POST http://localhost:8080/api/import \
     -u "admin:yourpassword" \
     -H "Content-Type: application/json" \
     -d '[{"job_name": "新任务", "execute_shell": ["echo hello"]}]'
```

---

## 目录结构

```
gokins/
├── main.go               # 启动入口
├── models/
│   └── job.go            # 数据模型（Job、Parameter、BuildRecord）
├── store/
│   └── store.go          # 持久化层（读写 jobs.json / history.json）
├── scheduler/
│   └── cron.go           # Cron 解析与调度引擎
├── runner/
│   └── runner.go         # 进程执行器（环境变量注入 + 实时日志落盘）
├── api/
│   └── router.go         # RESTful HTTP 路由处理器
└── ui/
    ├── ui.go             # go:embed 静态资源打包入口
    ├── index.html        # Vue3 SPA 单页应用
    └── assets/
        └── style.css     # Butterfly UI 全局样式
```

---

## 常见问题

**Q：Windows 上运行 `cd /home/...` 路径报错？**

Gokins 不修改脚本内容本身。从 Jenkins（Linux）导出的脚本在 Windows 上运行时，Linux 路径会失效。请确保脚本与运行环境的操作系统匹配。

**Q：日志会无限增大吗？**

日志文件存放在 `logs/` 目录下，构建历史仅保留最近 50 条记录（`history.json`）。更早的 `.log` 物理文件可通过外部 Shell 脚本定期清理。

**Q：从 Jenkins 迁移需要注意什么？**

Gokins 会自动处理以下格式问题：`H * * * *` Cron 语法转标准格式、Python dict 中的单引号 / `None` / `True` 等非标准值。其余内容请在导入后通过 UI 或 API 验证。