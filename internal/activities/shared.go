package activities

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
)

func openEncodeLog(tmpDir string) (*os.File, error) {
	return os.OpenFile(filepath.Join(tmpDir, "ffmpeg.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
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
