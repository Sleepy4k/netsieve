//go:build linux

package proxy

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
)

// processStartIdentity returns the process start time from /proc, which stays
// stable for the life of a process and therefore distinguishes a live owner
// from a recycled PID.
func processStartIdentity(pid int) string {
	if pid <= 0 {
		return ""
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return ""
	}
	// The command name is parenthesized and may itself contain spaces, so field
	// splitting starts after the final ')'.
	closeIndex := bytes.LastIndexByte(data, ')')
	if closeIndex < 0 || closeIndex+2 >= len(data) {
		return ""
	}
	fields := bytes.Fields(data[closeIndex+2:])
	// /proc/<pid>/stat field 22 is starttime. fields[0] is field 3 because pid
	// and command precede the suffix parsed above.
	const startTimeIndex = 19
	if len(fields) <= startTimeIndex {
		return ""
	}
	if _, err := strconv.ParseUint(string(fields[startTimeIndex]), 10, 64); err != nil {
		return ""
	}
	return string(fields[startTimeIndex])
}
