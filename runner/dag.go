package runner

import (
	"context"
	"fmt"
	"gokins/models"
	"sync"
)

// executeDAG 核心 DAG 执行逻辑
func executeDAG(ctx context.Context, tasks[]models.DagTask, executeFn func(ctx context.Context, task models.DagTask) error) error {
	if len(tasks) == 0 {
		return nil
	}

	adj := make(map[string][]string) // 邻接表：被依赖者 -> 依赖者们
	inDegree := make(map[string]int) // 入度表：任务名 -> 还需要等待几个前置任务
	taskMap := make(map[string]models.DagTask)

	// 初始化图
	for _, t := range tasks {
		inDegree[t.Name] = 0
		taskMap[t.Name] = t
	}
	for _, t := range tasks {
		for _, need := range t.Needs {
			if _, ok := inDegree[need]; !ok {
				return fmt.Errorf("任务 [%s] 依赖了不存在的任务 [%s]", t.Name, need)
			}
			adj[need] = append(adj[need], t.Name)
			inDegree[t.Name]++
		}
	}

	// 环路检测 (拓扑排序校验)
	if err := checkCycle(inDegree, adj, len(tasks)); err != nil {
		return err
	}

	readyCh := make(chan models.DagTask, len(tasks))
	doneCh := make(chan string, len(tasks))
	errCh := make(chan error, 1) // 只要有一个报错，立即熔断

	// 把所有入度为0的初始任务推入就绪队列
	for name, deg := range inDegree {
		if deg == 0 {
			readyCh <- taskMap[name]
		}
	}

	var mu sync.Mutex
	completedCount := 0
	runningCount := 0

	for completedCount < len(tasks) {
		select {
		case <-ctx.Done(): // 接收到外部的中断信号
			return fmt.Errorf("DAG 任务被手动终止")
			
		case err := <-errCh:
			return err // 某个子任务执行失败，直接退出 DAG
			
		case task := <-readyCh:
			runningCount++
			go func(t models.DagTask) {
				if err := executeFn(ctx, t); err != nil {
					errCh <- fmt.Errorf("子任务 [%s] 执行失败: %v", t.Name, err)
				} else {
					doneCh <- t.Name
				}
			}(task)
			
		case name := <-doneCh:
			runningCount--
			completedCount++
			
			// 解锁下游依赖
			mu.Lock()
			for _, dep := range adj[name] {
				inDegree[dep]--
				if inDegree[dep] == 0 {
					readyCh <- taskMap[dep]
				}
			}
			mu.Unlock()
		}
	}

	return nil
}

// checkCycle 使用 Kahn 算法提前检测 DAG 是否存在死循环
func checkCycle(inDegree map[string]int, adj map[string][]string, total int) error {
	deg := make(map[string]int)
	for k, v := range inDegree { deg[k] = v }
	
	var queue[]string
	for k, v := range deg {
		if v == 0 { queue = append(queue, k) }
	}
	
	count := 0
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		count++
		for _, dep := range adj[node] {
			deg[dep]--
			if deg[dep] == 0 { queue = append(queue, dep) }
		}
	}
	if count != total {
		return fmt.Errorf("依赖图中存在循环依赖 (Cycle Detected)")
	}
	return nil
}