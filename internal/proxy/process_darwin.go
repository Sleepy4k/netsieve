//go:build darwin

package proxy

import (
	"fmt"

	"golang.org/x/sys/unix"
)

// processStartIdentity returns the process start time from the kernel process
// table. macOS has no /proc, so the earlier shared implementation always
// returned an empty identity here and PID reuse could make recovery refuse to
// restore DNS.
func processStartIdentity(pid int) string {
	if pid <= 0 {
		return ""
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil {
		return ""
	}
	started := info.Proc.P_starttime
	if started.Sec == 0 && started.Usec == 0 {
		return ""
	}
	return fmt.Sprintf("%d.%06d", started.Sec, started.Usec)
}
