//go:build aix || darwin || dragonfly || freebsd || illumos || linux || netbsd || openbsd || solaris

package runner

import (
	"os"
	"os/exec"
	"syscall"
)

// configureProcessGroup 为命令创建独立进程组，保持 Unix 原有行为。
func configureProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// killProcessTree 终止整个 Unix 进程组。
func killProcessTree(process *os.Process) {
	if process == nil {
		return
	}
	_ = syscall.Kill(-process.Pid, syscall.SIGKILL)
}
