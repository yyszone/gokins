package runner

import (
	"context"
	"encoding/json"
	"gokins/models"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// resetQueueTestState 重置队列全局状态。
// 这些测试不启动 worker，因此不会遗留后台 goroutine。
func resetQueueTestState(t *testing.T) {
	t.Helper()

	buildQueueManager.Lock()
	buildQueueManager.queues = make(map[string]*jobBuildQueue)
	buildQueueManager.byID = make(map[string]string)
	buildQueueManager.seq = 0
	buildQueueManager.maintenance = false
	buildQueueManager.active = 0
	buildQueueManager.Unlock()
	buildQueueManager.restorePending = false
	t.Cleanup(func() {
		buildQueueManager.Lock()
		buildQueueManager.queues = make(map[string]*jobBuildQueue)
		buildQueueManager.byID = make(map[string]string)
		buildQueueManager.seq = 0
		buildQueueManager.maintenance = false
		buildQueueManager.active = 0
		buildQueueManager.Unlock()
		buildQueueManager.restorePending = false
	})
}

// addQueueTestItem 直接构造队列数据，不启动 worker。
func addQueueTestItem(jobName, id string, runAt time.Time) {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	queue := buildQueueManager.queues[jobName]
	if queue == nil {
		queue = &jobBuildQueue{
			wake: make(chan struct{}, 1),
		}
		buildQueueManager.queues[jobName] = queue
	}

	item := &queuedBuild{
		QueueItem: QueueItem{
			ID:      id,
			JobName: jobName,
		},
		job:       models.Job{JobName: jobName},
		params:    map[string]string{},
		runAt:     runAt,
		createdAt: time.Now(),
	}

	queue.items = append(queue.items, item)
	buildQueueManager.byID[id] = jobName
}

func TestBeginMaintenanceRejectsNewTasks(t *testing.T) {
	resetQueueTestState(t)

	BeginMaintenance()

	if !IsMaintenance() {
		t.Fatal("expected maintenance mode to be enabled")
	}

	_, err := Enqueue(
		models.Job{JobName: "test"},
		nil,
		time.Time{},
	)
	if err == nil {
		t.Fatal("expected Enqueue to reject tasks during maintenance")
	}

	if !strings.Contains(err.Error(), "维护") {
		t.Fatalf("unexpected error: %v", err)
	}

	status := GetMaintenanceStatus()
	if status.Queued != 0 {
		t.Fatalf("expected no queued tasks, got %d", status.Queued)
	}
}

func TestMaintenanceStatusCountsDueAndFutureTasks(t *testing.T) {
	resetQueueTestState(t)

	BeginMaintenance()

	now := time.Now()

	addQueueTestItem("test", "due-1", now.Add(-time.Second))
	addQueueTestItem("test", "due-2", now)
	addQueueTestItem("test", "future-1", now.Add(time.Hour))
	addQueueTestItem("test", "future-2", now.Add(2*time.Hour))

	status := GetMaintenanceStatus()

	if !status.Maintenance {
		t.Fatal("expected maintenance mode")
	}
	if status.Queued != 4 {
		t.Fatalf("Queued = %d, want 4", status.Queued)
	}
	if status.DueQueued != 2 {
		t.Fatalf("DueQueued = %d, want 2", status.DueQueued)
	}
	if status.FutureQueued != 2 {
		t.Fatalf("FutureQueued = %d, want 2", status.FutureQueued)
	}
	if status.Ready {
		t.Fatal("expected Ready=false while tasks remain")
	}
}

func TestWaitForMaintenanceReturnsWhenReady(t *testing.T) {
	resetQueueTestState(t)

	BeginMaintenance()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := WaitForMaintenance(ctx); err != nil {
		t.Fatalf("WaitForMaintenance returned error: %v", err)
	}
}

func TestWaitForMaintenanceReturnsWithFutureTask(t *testing.T) {
	resetQueueTestState(t)

	BeginMaintenance()

	addQueueTestItem("test", "future-1", time.Now().Add(time.Hour))

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if err := WaitForMaintenance(ctx); err != nil {
		t.Fatalf("WaitForMaintenance returned error: %v", err)
	}

	status := GetMaintenanceStatus()

	if !status.Ready {
		t.Fatal("expected Ready=true with only future tasks")
	}

	if status.Active != 0 {
		t.Fatalf("Active = %d, want 0", status.Active)
	}

	if status.DueQueued != 0 {
		t.Fatalf("DueQueued = %d, want 0", status.DueQueued)
	}

	if status.Queued != 1 {
		t.Fatalf("Queued = %d, want 1", status.Queued)
	}

	if status.FutureQueued != 1 {
		t.Fatalf("FutureQueued = %d, want 1", status.FutureQueued)
	}
}

func TestWaitForMaintenanceRejectsWhenNotInMaintenance(t *testing.T) {
	resetQueueTestState(t)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err := WaitForMaintenance(ctx)
	if err == nil {
		t.Fatal("expected error when maintenance is not enabled")
	}

	if !strings.Contains(err.Error(), "未处于维护模式") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestEndMaintenanceReopensQueue(t *testing.T) {
	resetQueueTestState(t)

	BeginMaintenance()
	EndMaintenance()

	if IsMaintenance() {
		t.Fatal("expected maintenance mode to be disabled")
	}

	// 使用过去时间，但不真正启动 worker：
	// 维护模式检查发生在 Enqueue 创建队列之前。
	_, err := Enqueue(
		models.Job{JobName: ""},
		nil,
		time.Time{},
	)
	if err == nil {
		t.Fatal("expected empty job name to be rejected")
	}

	// 再检查维护闸门确实已经解除。
	buildQueueManager.Lock()
	maintenance := buildQueueManager.maintenance
	buildQueueManager.Unlock()

	if maintenance {
		t.Fatal("maintenance flag was not cleared")
	}
}

func TestExecuteQueuedBuildRecoversPanicAndDecrementsActive(t *testing.T) {
	resetQueueTestState(t)

	buildQueueManager.Lock()
	buildQueueManager.active = 1
	buildQueueManager.Unlock()

	next := &queuedBuild{
		QueueItem: QueueItem{
			ID:      "panic-test",
			JobName: "panic-job",
		},
		job:    models.Job{JobName: "panic-job"},
		params: map[string]string{},
	}

	// 模拟任务执行时发生 panic。
	executeQueuedBuildWith(
		next,
		func(models.Job, map[string]string) {
			panic("test panic")
		},
	)

	buildQueueManager.Lock()
	active := buildQueueManager.active
	buildQueueManager.Unlock()

	if active != 0 {
		t.Fatalf("active = %d, want 0 after panic recovery", active)
	}
}

// TestQueueSnapshotRoundTrip 验证多 Job 快照保存和恢复。

func TestQueueSnapshotRoundTrip(t *testing.T) {
	resetQueueTestState(t)

	oldPath := queueSnapshotPath
	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")
	t.Cleanup(func() {
		queueSnapshotPath = oldPath
	})

	BeginMaintenance()

	addQueueTestItem("job-a", "future-a", time.Now().Add(time.Hour))
	addQueueTestItem("job-b", "future-b", time.Now().Add(2*time.Hour))

	// 填充更完整的 Job 和参数，验证序列化不会丢字段。
	buildQueueManager.Lock()

	itemA := buildQueueManager.queues["job-a"].items[0]
	itemA.job = models.Job{
		JobName:        "job-a",
		JobDescription: "快照测试任务 A",
		ExecuteShell:   []string{"echo hello"},
		Paused:         false,
	}
	itemA.params = map[string]string{
		"branch": "main",
		"env":    "test",
	}

	itemB := buildQueueManager.queues["job-b"].items[0]
	itemB.job = models.Job{
		JobName:        "job-b",
		JobDescription: "快照测试任务 B",
		ExecuteShell:   []string{"echo world"},
	}
	itemB.params = map[string]string{
		"version": "1.0",
	}

	buildQueueManager.Unlock()

	// 保存队列快照。
	if err := SaveQueueSnapshot(); err != nil {
		t.Fatalf("SaveQueueSnapshot failed: %v", err)
	}

	if _, err := os.Stat(queueSnapshotPath); err != nil {
		t.Fatalf("snapshot file does not exist: %v", err)
	}

	// 模拟程序重启，清空原来的内存队列。
	buildQueueManager.Lock()
	buildQueueManager.queues = make(map[string]*jobBuildQueue)
	buildQueueManager.byID = make(map[string]string)
	buildQueueManager.maintenance = false
	buildQueueManager.active = 0
	buildQueueManager.restorePending = false
	buildQueueManager.Unlock()

	// 暂存恢复快照。
	if err := RestoreQueue(); err != nil {
		t.Fatalf("RestoreQueue failed: %v", err)
	}

	// 读取恢复结果。
	// 所有数据先在锁内复制出来，解锁后再执行测试断言，
	// 避免 Fatal 导致持锁退出。
	buildQueueManager.Lock()

	queueCount := len(buildQueueManager.queues)
	byIDCount := len(buildQueueManager.byID)
	pending := buildQueueManager.restorePending

	var (
		restoredA     *queuedBuild
		restoredB     *queuedBuild
		workerStarted bool
	)

	if queue := buildQueueManager.queues["job-a"]; queue != nil && len(queue.items) > 0 {
		restoredA = queue.items[0]
	}

	if queue := buildQueueManager.queues["job-b"]; queue != nil && len(queue.items) > 0 {
		restoredB = queue.items[0]
	}

	for jobName, queue := range buildQueueManager.queues {
		if queue.worker {
			workerStarted = true
			t.Logf("worker unexpectedly started for %s", jobName)
		}
	}

	buildQueueManager.Unlock()

	// 以下断言全部在锁外执行。
	if queueCount != 2 {
		t.Fatalf("restored queues = %d, want 2", queueCount)
	}

	if restoredA == nil {
		t.Fatal("job-a was not restored")
	}

	if restoredA.ID != "future-a" {
		t.Errorf("job-a ID = %q, want future-a", restoredA.ID)
	}

	if restoredA.job.JobDescription != "快照测试任务 A" {
		t.Errorf("job-a description lost: %q", restoredA.job.JobDescription)
	}

	if restoredA.params["branch"] != "main" || restoredA.params["env"] != "test" {
		t.Errorf("job-a params not restored: %#v", restoredA.params)
	}

	if restoredB == nil {
		t.Fatal("job-b was not restored")
	}

	if restoredB.ID != "future-b" {
		t.Errorf("job-b ID = %q, want future-b", restoredB.ID)
	}

	if len(restoredB.job.ExecuteShell) == 0 ||
		restoredB.job.ExecuteShell[0] != "echo world" {
		t.Errorf("job-b ExecuteShell not restored: %#v", restoredB.job.ExecuteShell)
	}

	if restoredB.params["version"] != "1.0" {
		t.Errorf("job-b params not restored: %#v", restoredB.params)
	}

	if byIDCount != 2 {
		t.Errorf("byID count = %d, want 2", byIDCount)
	}

	if !pending {
		t.Error("restorePending = false, want true")
	}

	if workerStarted {
		t.Error("worker started before CommitQueueRestore")
	}

	// 两阶段恢复：提交之前快照必须保留。
	if _, err := os.Stat(queueSnapshotPath); err != nil {
		t.Errorf("snapshot should remain before commit: %v", err)
	}
}

// TestRestoreQueueRejectsCorruptedSnapshot 验证损坏快照不会被静默忽略。
func TestRestoreQueueRejectsCorruptedSnapshot(t *testing.T) {
	resetQueueTestState(t)

	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")
	if err := os.WriteFile(queueSnapshotPath, []byte("{invalid json"), 0644); err != nil {
		t.Fatal(err)
	}

	err := RestoreQueue()
	if err == nil {
		t.Fatal("expected corrupted snapshot to be rejected")
	}

	buildQueueManager.Lock()
	queueCount := len(buildQueueManager.queues)
	buildQueueManager.Unlock()

	if queueCount != 0 {
		t.Fatalf("queue count = %d, want 0", queueCount)
	}

	if _, statErr := os.Stat(queueSnapshotPath); statErr != nil {
		t.Fatalf("corrupted snapshot should be preserved: %v", statErr)
	}
}

// TestSaveQueueSnapshotRejectsDueTask 验证到期任务不能被当作未来任务保存。
func TestSaveQueueSnapshotRejectsDueTask(t *testing.T) {
	resetQueueTestState(t)

	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")

	BeginMaintenance()
	addQueueTestItem("test", "due-task", time.Now().Add(-time.Second))

	if err := SaveQueueSnapshot(); err == nil {
		t.Fatal("expected snapshot to reject due task")
	}
}

// TestSaveQueueSnapshotRejectsActiveTask 验证运行中的任务不能被快照忽略。
func TestSaveQueueSnapshotRejectsActiveTask(t *testing.T) {
	resetQueueTestState(t)

	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")

	BeginMaintenance()

	buildQueueManager.Lock()
	buildQueueManager.active = 1
	buildQueueManager.Unlock()

	if err := SaveQueueSnapshot(); err == nil {
		t.Fatal("expected snapshot to reject active task")
	}
}

// TestSaveQueueSnapshotRequiresMaintenance 验证必须先进入维护模式。
func TestSaveQueueSnapshotRequiresMaintenance(t *testing.T) {
	resetQueueTestState(t)

	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")

	if err := SaveQueueSnapshot(); err == nil {
		t.Fatal("expected snapshot to require maintenance mode")
	}
}

func TestEnqueueDoesNotStartWorkerWhileRestorePending(t *testing.T) {
	resetQueueTestState(t)

	buildQueueManager.Lock()
	buildQueueManager.restorePending = true
	buildQueueManager.Unlock()

	item, err := Enqueue(
		models.Job{JobName: "pending-job"},
		map[string]string{"branch": "main"},
		time.Now().Add(time.Hour),
	)
	if err != nil {
		t.Fatalf("Enqueue failed: %v", err)
	}

	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	queue := buildQueueManager.queues["pending-job"]
	if queue == nil {
		t.Fatal("queue was not created")
	}

	if queue.worker {
		t.Fatal("worker started while restore was pending")
	}

	if len(queue.items) != 1 {
		t.Fatalf("queue items = %d, want 1", len(queue.items))
	}

	if buildQueueManager.byID[item.ID] != "pending-job" {
		t.Fatal("task ID was not registered")
	}
}

func TestCommitQueueRestoreRemovesSnapshot(t *testing.T) {
	resetQueueTestState(t)

	oldPath := queueSnapshotPath
	queueSnapshotPath = filepath.Join(t.TempDir(), "queue.json")
	t.Cleanup(func() {
		queueSnapshotPath = oldPath
	})

	snapshot := queueSnapshot{
		Version: queueSnapshotVersion,
		SavedAt: time.Now().Unix(),
		Seq:     12,
		Items:   []queueSnapshotItem{},
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(queueSnapshotPath, data, 0644); err != nil {
		t.Fatal(err)
	}

	if err := RestoreQueue(); err != nil {
		t.Fatalf("RestoreQueue failed: %v", err)
	}

	buildQueueManager.Lock()
	pending := buildQueueManager.restorePending
	seq := buildQueueManager.seq
	buildQueueManager.Unlock()

	if !pending {
		t.Fatal("restorePending = false, want true")
	}

	if seq != 12 {
		t.Fatalf("seq = %d, want 12", seq)
	}

	if err := CommitQueueRestore(); err != nil {
		t.Fatalf("CommitQueueRestore failed: %v", err)
	}

	buildQueueManager.Lock()
	pending = buildQueueManager.restorePending
	buildQueueManager.Unlock()

	if pending {
		t.Fatal("restorePending should be false after commit")
	}

	if _, err := os.Stat(queueSnapshotPath); !os.IsNotExist(err) {
		t.Fatalf("snapshot should be removed after commit, stat error = %v", err)
	}
}

func TestCommitQueueRestoreKeepsPendingWhenRemoveFails(t *testing.T) {
	resetQueueTestState(t)

	// 将快照路径设置为目录，os.Remove 会因目录非空而失败。
	dir := filepath.Join(t.TempDir(), "queue-dir")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	oldPath := queueSnapshotPath
	queueSnapshotPath = dir
	t.Cleanup(func() {
		queueSnapshotPath = oldPath
	})

	buildQueueManager.Lock()
	buildQueueManager.restorePending = true
	buildQueueManager.Unlock()

	if err := CommitQueueRestore(); err == nil {
		t.Fatal("expected CommitQueueRestore to fail")
	}

	buildQueueManager.Lock()
	pending := buildQueueManager.restorePending
	buildQueueManager.Unlock()

	if !pending {
		t.Fatal("restorePending should remain true after commit failure")
	}
}
