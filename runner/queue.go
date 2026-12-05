package runner

import (
	"fmt"
	"sort"
	"sync"
	"time"

	"gokins/models"
)

// QueueItem 是前端可见的排队信息。队列只保存待执行任务，不提前创建构建历史。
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
	queues map[string]*jobBuildQueue
	byID   map[string]string
	seq    uint64
}{
	queues: make(map[string]*jobBuildQueue),
	byID:   make(map[string]string),
}

// Enqueue 将任务放入对应 Job 的 FIFO/定时队列。
// 不同 Job 使用独立 worker，因此不会互相阻塞。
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

		// 队列可能已被清空或替换。
		if buildQueueManager.queues[jobName] != queue {
			buildQueueManager.Unlock()
			return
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
			queue.items = queue.items[1:]
			delete(buildQueueManager.byID, next.ID)
			buildQueueManager.Unlock()

			// executeNow 是原 Execute 的同步执行主体；一个 Job 同时只会有一个 worker。
			executeNow(next.job, next.params)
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

// GetQueue 返回指定任务当前等待中的队列，运行中的构建仍通过构建历史展示。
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

// CancelQueued 只取消等待中的任务，不会影响已经开始执行的构建。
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
