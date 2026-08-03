//go:build linux || darwin

package proxy

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"syscall"
)

func processAlive(pid int, expectedStart string) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	if err != nil && !errors.Is(err, syscall.EPERM) {
		return false
	}
	actualStart := processStartIdentity(pid)
	if expectedStart == "" || actualStart == "" {
		return true
	}
	return actualStart == expectedStart
}

func processStartIdentity(pid int) string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	closeIndex := bytes.LastIndexByte(data, ')')
	if closeIndex < 0 || closeIndex+2 >= len(data) {
		return ""
	}
	fields := bytes.Fields(data[closeIndex+2:])
	// /proc/<pid>/stat field 22 is process starttime. fields[0] is field 3
	// because pid and command precede the suffix parsed above.
	const startTimeIndex = 19
	if len(fields) <= startTimeIndex {
		return ""
	}
	if _, err := strconv.ParseUint(string(fields[startTimeIndex]), 10, 64); err != nil {
		return ""
	}
	return string(fields[startTimeIndex])
}
