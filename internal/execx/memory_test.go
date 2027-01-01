package execx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMemoryKills(t *testing.T) {
	defer func(a, b string) { cgroups, ownCgroup = a, b }(cgroups, ownCgroup)
	dir := t.TempDir()
	cgroups, ownCgroup = dir, filepath.Join(dir, "self")
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := MemoryKills(); ok {
		t.Error("counted without /proc")
	}
	write("self", "4:memory:/old\n") // version 1
	if _, ok := MemoryKills(); ok {
		t.Error("counted with version 1")
	}
	write("self", "0::/job\n")
	if _, ok := MemoryKills(); ok {
		t.Error("counted without memory.events")
	}
	if err := os.Mkdir(filepath.Join(dir, "job"), 0o700); err != nil {
		t.Fatal(err)
	}
	write("job/memory.events", "low 0\nhigh 0\nmax 12\noom 3\noom_kill 2\noom_group_kill 1\n")
	if n, ok := MemoryKills(); n != 2 || !ok {
		t.Errorf("MemoryKills = %d, %v", n, ok)
	}
	write("job/memory.events", "low 0\n")
	if _, ok := MemoryKills(); ok {
		t.Error("counted without oom_kill")
	}
}
