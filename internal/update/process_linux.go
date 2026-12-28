package update

import (
	"os"
	"os/exec"
	"syscall"
)

func childAttributes(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

func executableVolume(root string) bool {
	const mountNoExec = 8 // Linux ST_NOEXEC
	var st syscall.Statfs_t
	if syscall.Statfs(root, &st) != nil || st.Flags&mountNoExec != 0 {
		return false
	}
	f, e := os.CreateTemp(root, ".probe-")
	if e != nil {
		return false
	}
	f.Close()
	return os.Remove(f.Name()) == nil
}
