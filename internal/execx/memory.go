package execx

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// cgroups and ownCgroup are where Linux says what it did to a group of
// processes, and which group bh is in. Tests replace them.
var (
	cgroups   = "/sys/fs/cgroup"
	ownCgroup = "/proc/self/cgroup"
)

// MemoryKills is how many programs Linux has killed for lack of memory in bh's
// control group so far: in a container, those of the container. It counts kills
// both at the group's own limit and when the whole machine ran out. To know
// whether it happened to a command, compare it before and after. ok is false
// where that isn't counted: on other systems, and with version 1 of cgroups.
func MemoryKills() (n int, ok bool) {
	own, err := os.ReadFile(ownCgroup)
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(own), "\n") {
		group, v2 := strings.CutPrefix(line, "0::")
		if !v2 {
			continue
		}
		events, err := os.ReadFile(filepath.Join(cgroups, group, "memory.events"))
		if err != nil {
			return 0, false
		}
		for _, line := range strings.Split(string(events), "\n") {
			if count, found := strings.CutPrefix(line, "oom_kill "); found {
				n, err := strconv.Atoi(strings.TrimSpace(count))
				return n, err == nil
			}
		}
	}
	return 0, false
}
