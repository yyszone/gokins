package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"gokins/models"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// QueueItem 是前端可见的排队信息。
type QueueItem struct {
	ID          string `json:"id"`
	JobName     string `json:"job_name"`
	CreatedAt   int64  `json:"created_at"`
	ScheduledAt int64  `json:"scheduled_at"`
	Position    int    `json:"position"`
}

type queuedBuild struct {
	QueueItem
	job       models.Job
	params    map[string]string
	runAt     time.Time
	createdAt time.Time
}

// ActiveTask 是当前正在执行的任务。
type ActiveTask struct {
	ID        string `json:"id"`
	JobName   string `json:"job_name"`
	StartedAt int64  `json:"started_at"`
}

type jobBuildQueue struct {
	items  []*queuedBuild
	wake   chan struct{}
	worker bool
}

var buildQueueManager = struct {
	sync.Mutex
	queues         map[string]*jobBuildQueue
	byID           map[string]string
	seq            uint64
	maintenance    bool
	snapshotReady  bool
	restorePending bool
	active         int
	activeTasks    map[string]ActiveTask
}{
	queues:      make(map[string]*jobBuildQueue),
	byID:        make(map[string]string),
	activeTasks: make(map[string]ActiveTask),
}

// MaintenanceStatus 是升级排空状态。
type MaintenanceStatus struct {
	Maintenance  bool `json:"maintenance"`
	Active       int  `json:"active"`
	Queued       int  `json:"queued"`
	DueQueued    int  `json:"due_queued"`
	FutureQueued int  `json:"future_queued"`
	Ready        bool `json:"ready"`
}

const (
	queueSnapshotFile    = "queue.json"
	queueSnapshotVersion = 1
)

var queueSnapshotPath = queueSnapshotFile
var errQueueNotDrained = errors.New("队列尚未排空")

// queueSnapshot 是磁盘上的队列快照。
type queueSnapshot struct {
	Version int                 `json:"version"`
	SavedAt int64               `json:"saved_at"`
	Seq     uint64              `json:"seq"`
	Items   []queueSnapshotItem `json:"items"`
}

// queueSnapshotItem 保存一个完整的待执行任务。
type queueSnapshotItem struct {
	QueueItem QueueItem         `json:"queue_item"`
	Job       models.Job        `json:"job"`
	Params    map[string]string `json:"params"`
	RunAt     int64             `json:"run_at"`
	CreatedAt int64             `json:"created_at"`
}

// wakeAllQueuesLocked 唤醒全部 worker。
// 调用时必须持有 buildQueueManager 锁。
func wakeAllQueuesLocked() {
	for _, queue := range buildQueueManager.queues {
		wakeQueue(queue)
	}
}

// BeginMaintenance 开始维护：拒绝新任务，但继续执行已经入队的任务。
// BeginMaintenance 开始维护：拒绝新任务，但继续执行已经入队的到期任务。
// 第一次快照成功前，允许 worker 继续排空到期任务。
func BeginMaintenance() {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	if buildQueueManager.maintenance {
		return
	}

	buildQueueManager.maintenance = true
	buildQueueManager.snapshotReady = false

	wakeAllQueuesLocked()

	fmt.Println("[Maintenance] 已进入维护模式，停止接收新任务，开始排空队列")
}

// EndMaintenance 取消维护，恢复队列消费。
func EndMaintenance() {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	if !buildQueueManager.maintenance {
		return
	}

	buildQueueManager.maintenance = false
	wakeAllQueuesLocked()

	fmt.Println("[Maintenance] 维护模式已取消，恢复队列消费")
}

// IsMaintenance 判断是否处于维护模式。
func IsMaintenance() bool {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()
	return buildQueueManager.maintenance
}

// GetMaintenanceStatus 获取维护排空状态。
func GetMaintenanceStatus() MaintenanceStatus {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	now := time.Now()
	queued := 0
	dueQueued := 0
	futureQueued := 0

	for _, queue := range buildQueueManager.queues {
		for _, item := range queue.items {
			queued++

			if !item.runAt.After(now) {
				dueQueued++
			} else {
				futureQueued++
			}
		}
	}

	// 第一次快照成功后，worker 已经被冻结。
	// 此时到期任务也可以安全保留在队列中，不再阻止维护就绪。
	ready := buildQueueManager.maintenance &&
		buildQueueManager.active == 0 &&
		(buildQueueManager.snapshotReady || dueQueued == 0)

	return MaintenanceStatus{
		Maintenance:  buildQueueManager.maintenance,
		Active:       buildQueueManager.active,
		Queued:       queued,
		DueQueued:    dueQueued,
		FutureQueued: futureQueued,
		Ready:        ready,
	}
}

// WaitForMaintenance 等待正在执行和已经到期的任务排空。
// 未来预约任务不阻止维护就绪，后续必须通过队列快照保存。
func WaitForMaintenance(ctx context.Context) error {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for {
		status := GetMaintenanceStatus()

		if !status.Maintenance {
			return fmt.Errorf("当前未处于维护模式")
		}

		if status.Ready {
			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// PrepareMaintenance 等待任务排空并保存快照。
//
// WaitForMaintenance 和 SaveQueueSnapshot 分开执行时，可能出现竞态：
// 任务在 WaitForMaintenance 返回后、SaveQueueSnapshot 加锁前刚好到期。
//
// 这里遇到队列未排空的情况就重新等待，直到快照成功或上下文超时。
// 快照保存成功后，worker 会被 snapshotReady 冻结。
func PrepareMaintenance(ctx context.Context) error {
	for {
		if err := WaitForMaintenance(ctx); err != nil {
			return err
		}

		err := SaveQueueSnapshot()
		if err == nil {
			return nil
		}

		if errors.Is(err, errQueueNotDrained) {
			continue
		}

		return err
	}
}

// Enqueue 将任务放入对应 Job 的 FIFO/定时队列。
func Enqueue(job models.Job, params map[string]string, runAt time.Time) (QueueItem, error) {
	if job.JobName == "" {
		return QueueItem{}, fmt.Errorf("任务名称不能为空")
	}

	now := time.Now()
	if runAt.IsZero() || !runAt.After(now) {
		runAt = now
	}

	paramCopy := make(map[string]string, len(params))
	for key, value := range params {
		paramCopy[key] = value
	}

	buildQueueManager.Lock()

	if buildQueueManager.maintenance {
		buildQueueManager.Unlock()
		return QueueItem{}, fmt.Errorf("Gokins 正在维护升级，暂不接受新任务")
	}

	buildQueueManager.seq++
	id := fmt.Sprintf("%d-%d", now.UnixNano(), buildQueueManager.seq)

	queue := buildQueueManager.queues[job.JobName]
	if queue == nil {
		queue = &jobBuildQueue{
			wake: make(chan struct{}, 1),
		}
		buildQueueManager.queues[job.JobName] = queue
	}

	item := &queuedBuild{
		QueueItem: QueueItem{
			ID:          id,
			JobName:     job.JobName,
			CreatedAt:   now.Unix(),
			ScheduledAt: runAt.Unix(),
		},
		job:       job,
		params:    paramCopy,
		runAt:     runAt,
		createdAt: now,
	}

	queue.items = append(queue.items, item)
	sort.SliceStable(queue.items, func(i, j int) bool {
		if queue.items[i].runAt.Equal(queue.items[j].runAt) {
			return queue.items[i].createdAt.Before(queue.items[j].createdAt)
		}
		return queue.items[i].runAt.Before(queue.items[j].runAt)
	})

	buildQueueManager.byID[id] = job.JobName

	// 恢复暂存期间，只登记任务，不允许启动 worker。
	startWorker := !buildQueueManager.restorePending && !queue.worker
	wakeWorker := !buildQueueManager.restorePending && queue.worker

	if startWorker {
		queue.worker = true
	}

	result := item.QueueItem
	buildQueueManager.Unlock()

	if startWorker {
		go processJobBuildQueue(job.JobName, queue)
	} else if wakeWorker {
		wakeQueue(queue)
	}

	return result, nil
}

func wakeQueue(queue *jobBuildQueue) {
	select {
	case queue.wake <- struct{}{}:
	default:
	}
}

func processJobBuildQueue(jobName string, queue *jobBuildQueue) {
	for {
		buildQueueManager.Lock()

		if buildQueueManager.queues[jobName] != queue {
			buildQueueManager.Unlock()
			return
		}

		// 队列为空，正常退出 worker。
		if len(queue.items) == 0 {
			queue.worker = false
			delete(buildQueueManager.queues, jobName)
			buildQueueManager.Unlock()
			return
		}

		// 快照成功后冻结 worker。
		// 即使任务已经到期，也不能再启动执行。
		// EndMaintenance 会通过 wakeAllQueuesLocked 唤醒 worker。
		if buildQueueManager.maintenance && buildQueueManager.snapshotReady {
			buildQueueManager.Unlock()

			<-queue.wake
			continue
		}

		next := queue.items[0]
		wait := time.Until(next.runAt)

		if wait <= 0 {
			// 在持锁状态下先登记运行任务，再移出队列。
			// BeginMaintenance 无法插入这两个操作之间。
			queue.items = queue.items[1:]
			delete(buildQueueManager.byID, next.ID)
			buildQueueManager.active++

			if buildQueueManager.activeTasks == nil {
				buildQueueManager.activeTasks = make(map[string]ActiveTask)
			}
			buildQueueManager.activeTasks[next.ID] = ActiveTask{
				ID:        next.ID,
				JobName:   next.JobName,
				StartedAt: time.Now().Unix(),
			}

			buildQueueManager.Unlock()

			executeQueuedBuild(next)

			continue
		}

		buildQueueManager.Unlock()

		timer := time.NewTimer(wait)

		select {
		case <-timer.C:
		case <-queue.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
	}
}

// executeQueuedBuild 隔离单个任务的 panic，并保证 active 计数一定归还。
func executeQueuedBuild(next *queuedBuild) {
	executeQueuedBuildWith(next, executeNow)
}

// executeQueuedBuildWith 将执行器作为参数，便于测试 panic 和计数回收。
func executeQueuedBuildWith(
	next *queuedBuild,
	execute func(models.Job, map[string]string),
) {
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf(
				"[Queue] 任务执行发生 panic，Job=%s ID=%s: %v",
				next.JobName,
				next.ID,
				recovered,
			)
		}

		buildQueueManager.Lock()
		delete(buildQueueManager.activeTasks, next.ID)
		buildQueueManager.active--
		buildQueueManager.Unlock()
	}()

	execute(next.job, next.params)
}

// GetActiveTasks 返回当前运行任务的快照。
// 只复制运行任务索引，不读取构建历史或磁盘。
func GetActiveTasks() []ActiveTask {
	buildQueueManager.Lock()
	result := make([]ActiveTask, 0, len(buildQueueManager.activeTasks))
	for _, task := range buildQueueManager.activeTasks {
		result = append(result, task)
	}
	buildQueueManager.Unlock()

	sort.Slice(result, func(i, j int) bool {
		if result[i].StartedAt == result[j].StartedAt {
			return result[i].ID < result[j].ID
		}
		return result[i].StartedAt < result[j].StartedAt
	})
	return result
}

// GetQueue 返回指定任务当前等待中的队列。
func GetQueue(jobName string) []QueueItem {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	result := make([]QueueItem, 0)
	queue := buildQueueManager.queues[jobName]
	if queue == nil {
		return result
	}

	for index, item := range queue.items {
		view := item.QueueItem
		view.Position = index + 1
		result = append(result, view)
	}
	return result
}

// CancelQueued 只取消等待中的任务。
func CancelQueued(id string) bool {
	buildQueueManager.Lock()
	jobName, exists := buildQueueManager.byID[id]
	if !exists {
		buildQueueManager.Unlock()
		return false
	}

	queue := buildQueueManager.queues[jobName]
	if queue == nil {
		delete(buildQueueManager.byID, id)
		buildQueueManager.Unlock()
		return false
	}

	for index, item := range queue.items {
		if item.ID == id {
			queue.items = append(queue.items[:index], queue.items[index+1:]...)
			delete(buildQueueManager.byID, id)
			buildQueueManager.Unlock()
			wakeQueue(queue)
			return true
		}
	}

	delete(buildQueueManager.byID, id)
	buildQueueManager.Unlock()
	return false
}

// CancelAllQueued 在删除 Job 时清理它所有尚未开始的任务。
func CancelAllQueued(jobName string) {
	buildQueueManager.Lock()
	queue := buildQueueManager.queues[jobName]
	if queue == nil {
		buildQueueManager.Unlock()
		return
	}

	for _, item := range queue.items {
		delete(buildQueueManager.byID, item.ID)
	}
	queue.items = nil
	buildQueueManager.Unlock()

	wakeQueue(queue)
}

// SaveQueueSnapshot 将当前等待中的任务保存到 queue.json。
// 必须先进入维护模式，并确保没有正在执行的任务。
// 第一次保存前，必须确保所有到期任务已经排空。
// 第一次保存成功后，冻结 worker，之后允许保存已经到期但尚未执行的任务。
func SaveQueueSnapshot() error {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	if !buildQueueManager.maintenance {
		return fmt.Errorf("当前未处于维护模式，不能保存队列快照")
	}

	if buildQueueManager.active != 0 {
		return fmt.Errorf(
			"%w：仍有 %d 个任务正在执行",
			errQueueNotDrained,
			buildQueueManager.active,
		)
	}

	now := time.Now()

	snapshot := queueSnapshot{
		Version: queueSnapshotVersion,
		SavedAt: now.Unix(),
		Seq:     buildQueueManager.seq,
		Items:   make([]queueSnapshotItem, 0),
	}

	for _, queue := range buildQueueManager.queues {
		for _, item := range queue.items {
			// 第一次快照前，必须排空所有到期任务。
			// snapshotReady 成功后 worker 已被冻结，
			// 到期任务不会再被执行，因此允许继续保存。
			if !buildQueueManager.snapshotReady && !item.runAt.After(now) {
				return fmt.Errorf(
					"%w：任务 %s 已到期",
					errQueueNotDrained,
					item.ID,
				)
			}

			params := make(map[string]string, len(item.params))
			for key, value := range item.params {
				params[key] = value
			}

			snapshot.Items = append(snapshot.Items, queueSnapshotItem{
				QueueItem: item.QueueItem,
				Job:       item.job,
				Params:    params,
				RunAt:     item.runAt.UnixNano(),
				CreatedAt: item.createdAt.UnixNano(),
			})
		}
	}

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化队列快照失败: %w", err)
	}

	// 临时文件必须与正式文件位于同一个目录，确保 Rename 原子替换。
	dir := filepath.Dir(queueSnapshotPath)

	tmp, err := os.CreateTemp(dir, ".queue-*.tmp")
	if err != nil {
		return fmt.Errorf("创建队列快照临时文件失败: %w", err)
	}

	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("写入队列快照失败: %w", err)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("同步队列快照失败: %w", err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭队列快照临时文件失败: %w", err)
	}

	if err := os.Rename(tmpName, queueSnapshotPath); err != nil {
		return fmt.Errorf("替换正式队列快照失败: %w", err)
	}

	// 必须在原子替换成功后设置。
	// 此时仍然持有 buildQueueManager 锁，
	// worker 不可能在快照完成与冻结之间启动任务。
	buildQueueManager.snapshotReady = true

	log.Printf(
		"[Queue] 队列快照保存成功，待恢复任务数量: %d",
		len(snapshot.Items),
	)

	return nil
}

// RestoreQueue 在程序启动阶段恢复上次维护升级留下的队列快照。
// 必须在 scheduler.Init/Reload 之前调用。
// RestoreQueue 在程序启动阶段恢复上次维护升级留下的队列快照。
// 只装载到内存，不删除快照、不启动 worker。
// 必须在 scheduler.Init/Reload 之前调用。
func RestoreQueue() error {
	data, err := os.ReadFile(queueSnapshotPath)
	if err != nil {
		if os.IsNotExist(err) {
			log.Println("[Queue] 未发现待恢复的队列快照")
			return nil
		}
		return fmt.Errorf("读取队列快照失败: %w", err)
	}

	var snapshot queueSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("解析队列快照失败: %w", err)
	}

	if snapshot.Version != queueSnapshotVersion {
		return fmt.Errorf(
			"不支持的队列快照版本: %d，当前支持版本: %d",
			snapshot.Version,
			queueSnapshotVersion,
		)
	}

	queues := make(map[string]*jobBuildQueue)
	byID := make(map[string]string)

	for _, saved := range snapshot.Items {
		item := saved.QueueItem

		if item.ID == "" || item.JobName == "" || saved.Job.JobName != item.JobName {
			return fmt.Errorf(
				"队列快照包含无效任务: ID=%q JobName=%q",
				item.ID,
				item.JobName,
			)
		}

		if _, exists := byID[item.ID]; exists {
			return fmt.Errorf("队列快照包含重复任务 ID: %s", item.ID)
		}

		if saved.RunAt <= 0 || saved.CreatedAt <= 0 {
			return fmt.Errorf("任务 %s 的时间字段无效", item.ID)
		}

		params := make(map[string]string, len(saved.Params))
		for key, value := range saved.Params {
			params[key] = value
		}

		queue := queues[item.JobName]
		if queue == nil {
			queue = &jobBuildQueue{
				wake: make(chan struct{}, 1),
			}
			queues[item.JobName] = queue
		}

		restored := &queuedBuild{
			QueueItem: item,
			job:       saved.Job,
			params:    params,
			runAt:     time.Unix(0, saved.RunAt),
			createdAt: time.Unix(0, saved.CreatedAt),
		}

		queue.items = append(queue.items, restored)
		byID[item.ID] = item.JobName
	}

	for _, queue := range queues {
		sort.SliceStable(queue.items, func(i, j int) bool {
			if queue.items[i].runAt.Equal(queue.items[j].runAt) {
				return queue.items[i].createdAt.Before(queue.items[j].createdAt)
			}
			return queue.items[i].runAt.Before(queue.items[j].runAt)
		})
	}

	buildQueueManager.Lock()

	if buildQueueManager.active != 0 ||
		len(buildQueueManager.queues) != 0 ||
		buildQueueManager.maintenance ||
		buildQueueManager.restorePending {
		buildQueueManager.Unlock()
		return fmt.Errorf("队列管理器不是空闲初始状态，拒绝恢复快照")
	}

	buildQueueManager.queues = queues
	buildQueueManager.byID = byID
	buildQueueManager.seq = snapshot.Seq
	buildQueueManager.restorePending = true

	buildQueueManager.Unlock()

	log.Printf(
		"[Queue] 队列快照已暂存，任务数量: %d，等待启动提交",
		len(snapshot.Items),
	)

	return nil
}

// CommitQueueRestore 正式提交队列恢复。
// 删除快照成功后才启动 worker，删除失败则保留暂存状态和快照。
func CommitQueueRestore() error {
	buildQueueManager.Lock()

	if !buildQueueManager.restorePending {
		buildQueueManager.Unlock()
		return nil
	}

	if buildQueueManager.active != 0 {
		buildQueueManager.Unlock()
		return fmt.Errorf("仍有 %d 个任务正在执行，不能提交队列恢复", buildQueueManager.active)
	}

	// 快照必须存在且成功删除，才允许启动 worker。
	if err := os.Remove(queueSnapshotPath); err != nil {
		buildQueueManager.Unlock()
		return fmt.Errorf("提交队列恢复时删除快照失败: %w", err)
	}

	buildQueueManager.restorePending = false

	// 在同一临界区内标记 worker，避免 Enqueue 并发重复启动。
	queuesToStart := make(map[string]*jobBuildQueue, len(buildQueueManager.queues))

	for jobName, queue := range buildQueueManager.queues {
		if len(queue.items) == 0 || queue.worker {
			continue
		}

		queue.worker = true
		queuesToStart[jobName] = queue
	}

	buildQueueManager.Unlock()

	for jobName, queue := range queuesToStart {
		go processJobBuildQueue(jobName, queue)
	}

	log.Printf(
		"[Queue] 队列恢复提交成功，启动 worker 数量: %d",
		len(queuesToStart),
	)

	return nil
}

// DiscardQueueSnapshot 取消维护时删除本次维护成功生成的快照。
// 如果本次维护尚未成功保存快照，则保留磁盘上原有的 queue.json。
func DiscardQueueSnapshot() error {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	if !buildQueueManager.snapshotReady {
		log.Println("[Queue] 本次维护没有成功生成快照，保留原有队列快照")
		return nil
	}

	if err := os.Remove(queueSnapshotPath); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("删除队列快照失败: %w", err)
	}

	buildQueueManager.snapshotReady = false

	log.Println("[Queue] 本次维护队列快照已清理")
	return nil
}
