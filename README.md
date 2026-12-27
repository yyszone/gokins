# Gokins

> 一个用 Go 编写的轻量级自动化构建系统，零依赖、单文件部署，可作为个人或小团队的 Jenkins 替代方案。

---

## 特性一览

| 特性 | 说明 |
|------|------|
| 零数据库依赖 | 数据全量存于本地 `jobs.json` / `history.json`，无需 MySQL / Redis |
| 单文件部署 | 通过 `go:embed` 将前端打包进二进制，丢到服务器直接运行 |
| 跨平台执行 | Linux/macOS 使用 Shell，Windows 使用 `.bat`；进程组管理按操作系统分别实现 |
| 实时日志 | 强制注入 `PYTHONUNBUFFERED=1`，结合 I/O 管道实现毫秒级日志上屏 |
| Jenkins 兼容 | 自动转译 `H * * * *` 轮询语法，修复 Python dict 格式问题 |
| 参数化构建 | 支持 `String`（文本）、`Choice`（下拉框）、`Environment`（多行环境变量）和 `Tag`（构建历史标签） |
| 生命周期控制 | 手动触发、强制中断（Kill 进程树）、暂停 / 恢复定时器 |
| 崩溃自愈 | 服务重启时自动将滞留的 `RUNNING` 构建标记为 `ABORTED`，终止空跑计时 |
| 无感部署 | Graceful Shutdown + 部署脚本，等待当前构建完成后再切换，零中断 |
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

**跨平台编译**

项目 Makefile 提供统一构建入口：

```bash
# Windows amd64
make build-windows-amd64

# 项目支持的全部平台
make build-all
```

如需手动编译：

```bash
# Linux amd64
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o gokins .

# Windows amd64
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -o gokins.exe .
```

将对应平台的二进制文件部署到目标系统即可。Windows 进程树终止使用系统自带的 `taskkill`；Linux/macOS 保留原生进程组管理。

## 构建历史 Tag

在任务编辑页面的「参数配置」中新增参数，并将类型选择为 `Tag`。Tag 只用于构建历史标题展示，不会作为参数或环境变量传入 Shell，也不会影响构建执行。一个任务可以配置多个 Tag，按参数配置顺序组合显示，默认使用 ` · ` 分隔；空值或未匹配的 Tag 会自动跳过。

支持三种模式：

| 模式 | 配置 | 示例 |
|------|------|------|
| 固定文本 | 直接填写显示内容 | `正式发布` |
| 变量模板 | 使用 `${变量名}`，可与普通文本混合 | `版本-${VERSION}-${PLATFORM}` |
| 日志正则匹配 | 填写 Go 正则表达式，再用模板选择要显示的捕获内容 | 正则：`新版本已替换：(?P<version>v[0-9.]+)`；模板：`${version}` |

模板支持任务参数、`Environment` 中解析出的变量，以及以下系统变量：

- `${BUILD_ID}`：本次构建编号
- `${JOB_NAME}`：任务名称
- `${BUILD_STATUS}`：最终状态（`SUCCESS`、`FAILED`、`ABORTED`、`TIMEOUT`）
- `${BUILD_DATE}`：构建结束日期（`YYYY-MM-DD`）

正则模式使用 Go `regexp` 语法（RE2），支持命名捕获组 `(?P<version>...)` 和数字捕获组。模板中使用 `${version}` 或 `${1}` 引用捕获值。例如只显示日志中匹配到的版本号，而不显示整段日志。若模板留空，则显示完整匹配内容。每条正则默认取首次匹配。

Tag 在构建结束后计算；只有配置了正则模式时才会读取构建日志，并且同一次构建最多读取一次。正则无效、日志无匹配或变量不存在时，该 Tag 留空，不会导致构建失败。旧任务无需修改，旧构建记录也保持兼容。

---

## 参数值双向同步

`String`、`Choice`、`Environment` 的参数值在编辑页面和立即构建页面之间采用以下同步规则：

1. 立即构建页面只在服务端成功接收构建或定时任务后，保存本次提交的参数值；提交失败或时间校验失败不会覆盖上次值。
2. 打开编辑页面时，会把上次成功提交的运行值载入对应参数，作为本次编辑的起点；取消编辑不会修改任务配置或运行值缓存。
3. 编辑页面保存成功后，编辑值会同时写入任务默认值和浏览器运行值缓存，下一次立即构建直接使用新值。
4. `Choice` 会保留用户指定的默认选项；如果历史值已不在当前选项列表中，则自动回退到有效默认值。
5. 删除参数或修改参数名并保存后，运行值缓存会按当前参数列表重建，旧参数名不会继续覆盖新配置。
6. `Tag` 仅用于构建历史展示，不参与运行参数同步。

因此，编辑页面和立即构建页面可以相互覆盖参数值：最近一次成功提交的构建值会进入编辑页；最近一次成功保存的编辑值会覆盖运行缓存。浏览器本地缓存按任务名称隔离，不会改变其他任务的参数。

---

## 认证

Gokins 支持账号密码认证，凭据通过环境变量配置。

| 环境变量 | 默认值 | 说明 |
|----------|--------|------|
| `GOKINS_USER` | `admin` | 登录用户名 |
| `GOKINS_PASS` | `123456` | 登录密码 |

**Basic Auth 方式（推荐用于脚本调用）**

```bash
curl -u "admin:yourpassword" http://localhost:8080/api/jobs
```

**前端 fetch 写法**

```js
const token = localStorage.getItem('gokins_auth')
const res = await fetch('/api/jobs', {
  headers: { 'Authorization': `Basic ${token}` }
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

### 获取任务列表

```
GET /api/jobs
```

返回所有任务的名称、运行状态、上次执行时间。
### 新建一个任务
```
GET /api/job/save 
```
### 获取任务详情与历史

```
GET /api/job/detail?name={job_name}
```
#### 获取任务运行状态例子
```
curl -s -u "yys:123456" -X POST "http://192.168.31.166:8080/api/job/detail?name=全任务" | grep -o '"is_running":[^,]*' | cut -d: -f2
```
返回任务配置及最近构建记录。

### 查看构建日志

```
GET /api/logs?name={job_name}&build_id={build_id}
```

### 实时日志流（SSE）

```
GET /api/logs/stream?name={job_name}&build_id={build_id}
```

前端通过 `EventSource` 订阅，300ms 增量推送，任务结束后自动发送 `event: done` 关闭连接。

### 强制中断任务

```
GET /api/stop?name={job_name}
```

向目标进程树发送 `SIGTERM`，3 秒后强制 `SIGKILL`。

### 暂停 / 恢复定时器

```
GET /api/pause?name={job_name}
```

### 导出全量配置

```
GET /api/export
```

### 批量导入配置

```
POST /api/import
```

---

## 目录结构

```
gokins/
├── main.go               # 启动入口（含 Graceful Shutdown）
├── models/
│   └── job.go            # 数据模型（Job、Parameter、BuildRecord）
├── store/
│   └── store.go          # 持久化层（读写 jobs.json / history.json）
├── scheduler/
│   └── cron.go           # Cron 解析与调度引擎
├── runner/
│   ├── runner.go         # 进程执行器（环境变量注入 + 实时日志落盘）
│   └── recover.go        # 重启自愈：清理滞留 RUNNING 构建
├── api/
│   ├── router.go         # RESTful HTTP 路由
│   ├── sse.go            # SSE 实时日志推送
│   ├── webhook.go        # Git Webhook 触发
│   └── auth.go           # Basic Auth 中间件
└── ui/
    ├── ui.go             # go:embed 静态资源入口
    ├── index.html        # Vue3 SPA
    └── assets/
        ├── style.css
        └── auth.js
```

---

## 重启自愈机制

服务因任何原因重启（崩溃、更新、手动重启），启动时会自动扫描 `history.json`，将所有状态为 `RUNNING` 的构建记录：

- 状态标记为 `ABORTED`，写入终止时间
- 在对应日志文件末尾追加终止说明，供前端展示

```
[Recover] Job=停止任务 Build=#4  RUNNING → ABORTED
[Recover] 共清理 1 个滞留构建
```

前端下次轮询后，#4 自动变为 🛑 状态，计时停止，终端显示终止原因。

**关键文件：`runner/recover.go`**

```go
func RecoverStaleBuilds() {
    jobs := store.GetJobs()
    now := time.Now().Unix()

    for _, job := range jobs {
        for _, record := range store.GetHistory(job.JobName) {
            if record.Status != "RUNNING" {
                continue
            }
            // 追加日志说明
            if f, err := os.OpenFile(record.LogFile, os.O_APPEND|os.O_WRONLY, 0644); err == nil {
                f.WriteString(fmt.Sprintf("\n\n=== ⚠️ 服务已重启，构建 #%d 被强制终止 (ABORTED) ===\n", record.BuildID))
                f.Close()
            }
            store.UpdateHistoryStatus(job.JobName, record.BuildID, "ABORTED", now)
        }
    }
}
```

**`main.go` 中的调用顺序（顺序严格不可换）：**

```go
runner.Init()
store.Init()                  // ← 必须先加载数据
runner.RecoverStaleBuilds()   // ← 再清理滞留构建
scheduler.Init()
scheduler.Reload()
```

---

## 无感部署

> 目标：上传新二进制 → 等待当前正在跑的构建全部完成 → 新进程接管，全程无中断。

### 原理

```
旧进程收到 SIGTERM
    └─ HTTP Server 停止接受新请求
    └─ 等待所有 in-flight HTTP 请求完成（最多 30s）
    └─ 等待所有正在运行的 Build 完成（最多 10min）
    └─ 进程退出

systemd 自动拉起新进程
    └─ RecoverStaleBuilds() 扫描（超时的 Build 会被 ABORTED）
    └─ 新进程开始服务
```

### 第一步：为 `main.go` 增加 Graceful Shutdown

替换原来的 `http.ListenAndServe` 为以下写法：

```go
import (
    "context"
    "net/http"
    "os"
    "os/signal"
    "syscall"
    "time"
)

func main() {
    // ... 初始化代码不变 ...

    srv := &http.Server{
        Addr:    ":" + port,
        Handler: authedHandler,
    }

    // 后台启动 HTTP Server
    go func() {
        log.Printf("Gokins 正在监听端口 :%s\n", port)
        if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
            log.Fatalf("服务器异常退出: %v", err)
        }
    }()

    // 监听系统信号
    quit := make(chan os.Signal, 1)
    signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
    sig := <-quit
    log.Printf("收到信号 %v，开始优雅退出...", sig)

    // 1. 停止接受新 HTTP 请求（30s 超时）
    ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
    defer cancel()
    if err := srv.Shutdown(ctx); err != nil {
        log.Printf("HTTP Server 强制关闭: %v", err)
    }

    // 2. 等待所有 Build 完成（最多 10 分钟）
    runner.WaitAllBuilds(10 * time.Minute)

    log.Println("Gokins 已安全退出")
}
```

### 第二步：在 `runner/runner.go` 中增加 `WaitAllBuilds`

```go
// WaitAllBuilds 等待所有正在运行的构建完成，最多等待 timeout
func WaitAllBuilds(timeout time.Duration) {
    deadline := time.Now().Add(timeout)
    for time.Now().Before(deadline) {
        mutex.RLock()
        count := len(cancelFunc)
        mutex.RUnlock()
        if count == 0 {
            return
        }
        log.Printf("[Shutdown] 等待 %d 个构建完成...", count)
        time.Sleep(3 * time.Second)
    }
    log.Println("[Shutdown] 超时，强制退出")
}
```

### 第三步：配置 systemd

`/etc/systemd/system/gokins.service`

```ini
[Unit]
Description=Gokins CI Service
After=network.target

[Service]
User=root
Group=root
WorkingDirectory=/root/gokins-app

# 简单直接运行，不再需要 bash -lc 或 mise
ExecStart=/root/gokins-app/gokins

Restart=always

# 只需要最基础的系统 PATH
Environment="PATH=/usr/local/sbin:/usr/local/bin:/usr/bin:/usr/bin/site_perl:/usr/bin/vendor_perl:/usr/bin/core_perl"
Environment=GOKINS_USER=yys
Environment=GOKINS_PASS=123456

[Install]
WantedBy=multi-user.target
```

```bash
systemctl daemon-reload
systemctl enable gokins
systemctl start gokins
```

### 第四步：一键部署脚本

在本地或 CI 机器上执行 `deploy.sh`：

```bash
#!/bin/bash
set -e

REMOTE="yys@your-server"
REMOTE_DIR="/home/yys/gokins-app"
BINARY="gokins"

echo "📦 编译新版本..."
GOOS=linux GOARCH=amd64 go build -o $BINARY main.go

echo "🚀 上传到服务器..."
scp $BINARY $REMOTE:$REMOTE_DIR/gokins.new

echo "🔄 原子替换二进制..."
# mv 是原子操作，替换过程中旧进程仍使用旧文件（inode 不变）
ssh $REMOTE "mv $REMOTE_DIR/gokins.new $REMOTE_DIR/gokins"

echo "⏳ 通知旧进程优雅退出（等待构建完成）..."
# systemctl reload 发送 SIGHUP；如需完全重启用 restart
ssh $REMOTE "systemctl restart gokins"

echo "✅ 部署完成！"
```

> **为什么 `mv` 是安全的？** Linux 中 `mv` 替换文件只是改变目录项指向的 inode，正在运行的旧进程持有原 inode 的文件描述符，不受影响。新进程启动时才读取新 inode，两者互不干扰。

### 部署时序图

```
本地                          服务器（旧进程）          服务器（新进程）
 │                                  │                        │
 ├─ go build ──────────────────────►│                        │
 ├─ scp gokins.new ────────────────►│                        │
 ├─ mv gokins.new → gokins ────────►│（inode 替换，旧进程不感知）
 ├─ systemctl restart ─────────────►│                        │
 │                            收到 SIGTERM                   │
 │                            停止接受请求                   │
 │                            等待 Build 完成...             │
 │                            安全退出 ──────────────────────►│
 │                                                     systemd 拉起新进程
 │                                                     RecoverStaleBuilds()
 │                                                     开始服务 ✅
```

---

## 常见问题

**Q：Windows 上运行 `cd /home/...` 路径报错？**

Gokins 不修改脚本内容。从 Jenkins（Linux）导出的脚本在 Windows 上运行时，Linux 路径会失效，请确保脚本与运行环境匹配。

**Q：重启后某个构建一直显示 RUNNING 计时怎么办？**

检查 `main.go` 中的初始化顺序，必须是 `store.Init()` → `runner.RecoverStaleBuilds()`，顺序不能颠倒。

**Q：日志会无限增大吗？**

日志存放在 `logs/` 目录，构建历史保留最近 1000 条（`history.json`）。物理日志文件可通过以下命令定期清理：

```bash
# 删除 30 天前的日志
find /home/yys/gokins-app/logs -name "*.log" -mtime +30 -delete
```

**Q：从 Jenkins 迁移需要注意什么？**

Gokins 自动处理：`H * * * *` Cron 语法转标准格式、Python dict 中的单引号 / `None` / `True` 等非标准值。其余内容导入后通过 UI 验证即可。

**Q：部署期间正在运行的 Build 会被中断吗？**

不会。`systemctl restart` 会发送 `SIGTERM`，进程会等待所有 Build 完成后再退出（最多 10 分钟），超时才强制结束。超时被终止的 Build 下次启动时会被 `RecoverStaleBuilds` 标记为 `ABORTED`。

<!-- 替换版本 -->
systemctl stop gokins
chmod +x  /mnt/nas/share/backup/gokins/gokins
cp /mnt/nas/share/backup/gokins/gokins ~/gokins-app/
systemctl start gokins

<!-- 流程触发 -->
systemd-run --unit=gokins-updater /bin/bash -c "
  sleep 5; 
  systemctl stop gokins; 
  cp -f /mnt/nas/share/backup/gokins/gokins /root/gokins-app/gokins; 
  chmod +x /home/yys/gokins-app/gokins; 
  systemctl start gokins
"
<!-- 构建版本 -->

go build \
  -ldflags "-X gokins/version.BuildDate=$(date +%Y%m%d) \
            -X gokins/version.CommitCount=$(git rev-list --count HEAD) \
            -X 'gokins/version.GitMessage=$(git log -1 --pretty=%s)'" \
  -o gokins

<!-- gokins 服务 -->
```bash
/etc/systemd/system/gokins.service
```
```yaml
[Unit]
Description=Gokins CI Service
# 等待网络真正连通，并且等待系统时间同步完成再启动
Wants=network-online.target time-sync.target
After=network-online.target time-sync.target

[Service]
User=root
Group=root
WorkingDirectory=/root/gokins-app

# 简单直接运行，不再需要 bash -lc 或 mise
ExecStart=/root/gokins-app/gokins

Restart=always

# 只需要最基础的系统 PATH
Environment="PATH=/usr/local/sbin:/usr/local/bin:/usr/bin:/usr/bin/site_perl:/usr/bin/vendor_perl:/usr/bin/core_perl"
Environment=GOKINS_USER=yys
Environment=GOKINS_PASS=123456

[Install]
WantedBy=multi-user.target
```



# 编译x86和arm64
```bash
    make build-all
```


## 维护模式（在线升级）

维护模式用于升级前排空构建任务。

开启维护后：

- 拒绝新的构建提交。
- 暂停定时任务。
- 已排队任务保留，不会丢失。
- 正在运行的构建继续执行。
- 所有运行中的构建结束后，ready 变为 true。

### 配置维护令牌

服务端设置环境变量：

```bash
GOKINS_UPDATE_TOKEN=替换为足够长的随机令牌
```

请求时通过 `X-Gokins-Update-Token` Header 认证。

### 开启维护

```bash
curl -sS -X POST http://127.0.0.1:8080/api/maintenance/begin \
  -H "X-Gokins-Update-Token: $GOKINS_UPDATE_TOKEN"
```

### 查询维护状态

```bash
curl -sS http://127.0.0.1:8080/api/maintenance/status \
  -H "X-Gokins-Update-Token: $GOKINS_UPDATE_TOKEN"
```

返回字段：

| 字段 | 说明 |
|---|---|
| maintenance | 是否处于维护模式 |
| active | 正在执行的构建数量 |
| queued | 等待执行的构建数量 |
| ready | 是否已经排空运行中的构建 |

当 `maintenance=true` 且 `ready=true` 时，可以继续替换程序。

注意：`ready=true` 只表示运行中的构建已经结束，不代表程序已经替换或服务已经重启。

### 取消维护

```bash
curl -sS -X POST http://127.0.0.1:8080/api/maintenance/cancel \
  -H "X-Gokins-Update-Token: $GOKINS_UPDATE_TOKEN"
```

取消后恢复定时任务和新构建提交。

维护令牌不要提交到 Git，也不要直接写进 README。

## Backblaze B2 发布

GoKins 与 Gouia 共用 B2 S3 兼容配置和组件上传器，不单独维护上传程序。

### 配置文件

优先使用 `~/gouia/.env.storage`，不存在时使用 GoKins 项目根目录的 `.env.storage`。

配置沿用 Gouia：

```dotenv
GOUIA_STORAGE_PROVIDER=b2
GOUIA_STORAGE_ENDPOINT=
GOUIA_STORAGE_REGION=
GOUIA_STORAGE_BUCKET=
GOUIA_STORAGE_ACCESS_KEY=
GOUIA_STORAGE_SECRET_KEY=
GOUIA_STORAGE_PREFIX=
```

### 上传

```bash
# 编译全部平台
make build-all-platforms

# 上传全部平台
make upload-all

# 单独上传
make upload-linux-amd64
make upload-linux-arm64
make upload-linux-armv7
make upload-windows-amd64
make upload-windows-arm64
```

也可以指定文件上传：

```bash
make upload \
  UPLOAD_PLATFORM=linux-amd64 \
  UPLOAD_FILE=gokins-linux-amd64
```

### B2 存储结构

组件统一存放在：

```text
备份/components/gokins/
├── linux-amd64/
│   ├── gokins-linux-amd64
│   └── manifest.json
├── linux-arm64/
│   ├── gokins-arm64
│   └── manifest.json
├── linux-arm/
│   ├── gokins-armv7
│   └── manifest.json
├── windows-amd64/
│   ├── gokins-windows-amd64.exe
│   └── manifest.json
└── windows-arm64/
    ├── gokins-windows-arm64.exe
    └── manifest.json
```

上传器先上传程序文件，再更新 `manifest.json`。

同平台覆盖，不创建版本目录。Manifest 记录组件名、平台、文件类型、文件名、SHA256、文件大小、版本和更新时间。
