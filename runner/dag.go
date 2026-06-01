package runner

import (
	"context"
	"fmt"
	"gokins/models"
	"sync"
)

// executeDAG 核心 DAG 执行逻辑 (修复多重依赖剪枝 Bug 的终极高容错版)
func executeDAG(ctx context.Context, tasks []models.DagTask, executeFn func(ctx context.Context, task models.DagTask) error) error {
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
	failedCh := make(chan string, len(tasks)) // 用于承载单泳道故障信号

	// 把所有入度为0的初始任务推入就绪队列
	for name, deg := range inDegree {
		if deg == 0 {
			readyCh <- taskMap[name]
		}
	}

	var mu sync.Mutex
	completedCount := 0
	failedTasks := make(map[string]bool) // 记忆发生故障的任务白名单

	for completedCount < len(tasks) {
		select {
		case <-ctx.Done(): // 接收到外部的中断信号
			return fmt.Errorf("DAG 任务被手动终止")

		case task := <-readyCh:
			go func(t models.DagTask) {
				if err := executeFn(ctx, t); err != nil {
					fmt.Printf("[DAG-WARN] 子任务 [%s] 执行失败: %v\n", t.Name, err)
					failedCh <- t.Name
				} else {
					doneCh <- t.Name
				}
			}(task)

		case name := <-doneCh:
			completedCount++
			// 成功执行，安全解锁下游依赖
			mu.Lock()
			for _, dep := range adj[name] {
				inDegree[dep]--
				// 🚨 关键修复：只有当入度为 0 且 该任务未曾被其他前置分支“剪枝/跳过”时，才推入准备队列执行
				if inDegree[dep] == 0 && !failedTasks[dep] {
					readyCh <- taskMap[dep]
				}
			}
			mu.Unlock()

		case name := <-failedCh:
			completedCount++
			mu.Lock()
			failedTasks[name] = true

			// 🚨 核心自愈：前置失败时，仅递归剪枝受影响的下游任务，使其自动标记完成/跳过，其余不相干的协程全速照常运行！
			var prune func(string)
			prune = func(node string) {
				for _, dep := range adj[node] {
					if !failedTasks[dep] {
						failedTasks[dep] = true
						completedCount++
						fmt.Printf("[DAG-SKIP] 由于前置节点失败，自动跳过下游任务: [%s]\n", dep)
						prune(dep) // 递归向下剪枝
					}
				}
			}
			prune(name)
			mu.Unlock()
		}
	}

	// 如果有任务发生了失败/跳过，最后统一对外汇总报告
	if len(failedTasks) > 0 {
		var failedList []string
		for k := range failedTasks {
			failedList = append(failedList, k)
		}
		return fmt.Errorf("工作流运行完毕，但存在失败/被跳过的任务: %v", failedList)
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