// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"os"
	"runtime/debug"
	"strconv"
	"strings"
)

// memoryLimits are where a container's own memory limit is: cgroup v2, then v1.
var memoryLimits = []string{"/sys/fs/cgroup/memory.max", "/sys/fs/cgroup/memory/memory.limit_in_bytes"}

// LimitMemory has Go free memory it's finished with well before a
// container's limit, which it doesn't know about: over the limit, the kernel
// ends the program, and the monitor with it (#141). A GOMEMLIMIT of the
// person's own wins.
func LimitMemory() {
	if os.Getenv("GOMEMLIMIT") != "" {
		return
	}
	if n := goMemoryLimit(memoryLimits); n > 0 {
		debug.SetMemoryLimit(n)
	}
}

// goMemoryLimit is 40% of the container's limit (0 for none): the monitor
// and a command run beside it with docker exec each have their own, and Go's
// limit doesn't cover everything the kernel counts.
func goMemoryLimit(files []string) int64 {
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
		if err != nil || n <= 0 || n >= 1<<50 { // "max", or v1's huge number for none
			return 0
		}
		return n / 10 * 4
	}
	return 0
}
