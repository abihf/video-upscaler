package activities

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func getCacheFile(tmpDir string) string {
	return filepath.Join(tmpDir, "cache")
}

func prepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

// Linux ties Pdeathsig to the creating OS thread. Keep it alive until Wait.
func pinSpawner() func() {
	runtime.LockOSThread()
	return runtime.UnlockOSThread
}
