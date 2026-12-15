//go:build windows

package ssh

import (
	"os/exec"
	"strconv"
)

func configureProxyProcessGroup(_ *exec.Cmd) {}

func killProxyProcessGroup(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if pid := cmd.Process.Pid; pid > 0 {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run()
	}
	_ = cmd.Process.Kill()
}
