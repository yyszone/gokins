package api

import (
	"encoding/json"
	"fmt"
	"gokins/runner"
	"net/http"
	"strconv"
	"time"
)

// handleLogsStream 通过 SSE 增量推送日志，替代前端 1s 轮询
//
// 协议：
//   - 每 300ms 读取日志文件新增内容，以 SSE data 事件发送（JSON 字符串，安全处理换行）
//   - 任务结束后发送 event: done 并关闭连接
//   - 客户端断开时服务端自动退出（ctx.Done）
//
// 兼容 Nginx：发送 X-Accel-Buffering: no 禁止上游缓冲
func handleLogsStream(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	buildID, _ := strconv.Atoi(r.URL.Query().Get("build_id"))

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE not supported by this server", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // 禁止 Nginx / 反向代理缓冲

	var offset int64
	ticker := time.NewTicker(300 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done(): // 客户端主动关闭（切换 build / 离开页面）
			return

		case <-ticker.C:
			// 读取新增内容
			chunk, newOffset := runner.ReadLogFrom(name, buildID, offset)
			if chunk != "" {
				sendData(w, flusher, chunk)
				offset = newOffset
			}

			// 任务已结束：drain 剩余输出，再发 done 事件
			if !runner.IsRunning(name) {
				for {
					tail, newOff := runner.ReadLogFrom(name, buildID, offset)
					if tail == "" {
						break
					}
					sendData(w, flusher, tail)
					offset = newOff
				}
				fmt.Fprintf(w, "event: done\ndata: {}\n\n")
				flusher.Flush()
				return
			}
		}
	}
}

// sendData 将日志块编码为 JSON 字符串后以 SSE data 帧发送
// JSON 编码可安全处理换行符、特殊字符，前端直接 JSON.parse 即可
func sendData(w http.ResponseWriter, flusher http.Flusher, content string) {
	encoded, _ := json.Marshal(content)
	fmt.Fprintf(w, "data: %s\n\n", encoded)
	flusher.Flush()
}