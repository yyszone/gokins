package runner

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"gokins/models"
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

type jobBuildQueue struct {
	items  []*queuedBuild
	wake   chan struct{}
	worker bool
}

var buildQueueManager = struct {
	sync.Mutex
	queues      map[string]*jobBuildQueue
	byID        map[string]string
	seq         uint64
	maintenance bool
	active      int
}{
	queues: make(map[string]*jobBuildQueue),
	byID:   make(map[string]string),
}

// MaintenanceStatus 是升级排空状态。
type MaintenanceStatus struct {
	Maintenance bool `json:"maintenance"`
	Active      int  `json:"active"`
	Queued      int  `json:"queued"`
	Ready       bool `json:"ready"`
}

// wakeAllQueuesLocked 唤醒全部 worker。
// 调用时必须持有 buildQueueManager 锁。
func wakeAllQueuesLocked() {
	for _, queue := range buildQueueManager.queues {
		wakeQueue(queue)
	}
}

// BeginMaintenance 开始维护：冻结新任务和队列消费，但不取消已有任务。
func BeginMaintenance() {
	buildQueueManager.Lock()
	defer buildQueueManager.Unlock()

	if buildQueueManager.maintenance {
		return
	}

	buildQueueManager.maintenance = true
	wakeAllQueuesLocked()

	fmt.Println("[Maintenance] 已进入维护模式，停止接收和调度新任务")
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

	queued := 0
	for _, queue := range buildQueueManager.queues {
		queued += len(queue.items)
	}

	return MaintenanceStatus{
		Maintenance: buildQueueManager.maintenance,
		Active:      buildQueueManager.active,
		Queued:      queued,
		Ready:       buildQueueManager.maintenance && buildQueueManager.active == 0,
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

	// 与 worker 取任务使用同一把锁，避免进入维护模式时发生竞态。
	if buildQueueManager.maintenance {
		buildQueueManager.Unlock()
		return QueueItem{}, fmt.Errorf("Gokins 正在维护升级，暂不接受新任务")
	}

	buildQueueManager.seq++
	id := fmt.Sprintf("%d-%d", now.UnixNano(), buildQueueManager.seq)

	queue := buildQueueManager.queues[job.JobName]
	if queue == nil {
		queue = &jobBuildQueue{wake: make(chan struct{}, 1)}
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

	startWorker := !queue.worker
	if startWorker {
		queue.worker = true
	}

	result := item.QueueItem
	buildQueueManager.Unlock()

	if startWorker {
		go processJobBuildQueue(job.JobName, queue)
	} else {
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

		// 维护期间不取出任务，原队列完整保留。
		if buildQueueManager.maintenance {
			buildQueueManager.Unlock()
			<-queue.wake
			continue
		}

		if len(queue.items) == 0 {
			queue.worker = false
			delete(buildQueueManager.queues, jobName)
			buildQueueManager.Unlock()
			return
		}

		next := queue.items[0]
		wait := time.Until(next.runAt)

		if wait <= 0 {
			// 在持锁状态下先登记运行任务，再移出队列。
			// BeginMaintenance 无法插入这两个操作之间。
			queue.items = queue.items[1:]
			delete(buildQueueManager.byID, next.ID)
			buildQueueManager.active++

			buildQueueManager.Unlock()

			executeNow(next.job, next.params)

			buildQueueManager.Lock()
			buildQueueManager.active--
			buildQueueManager.Unlock()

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