//go:build windows

package runner

import (
	"fmt"
	"os"
	"os/exec"
)

// Windows 不支持 Unix 的 Setpgid，进程树由 taskkill /T 管理。
func configureProcessGroup(cmd *exec.Cmd) {
	// Windows 无需设置 Unix 进程组属性。
}

// killProcessTree 终止目标进程及其全部子进程。
func killProcessTree(process *os.Process) {
	if process == nil {
		return
	}
	_ = exec.Command("taskkill", "/T", "/F", "/PID", fmt.Sprint(process.Pid)).Run()
}
