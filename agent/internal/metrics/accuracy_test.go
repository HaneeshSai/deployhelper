package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficThroughVirtualInterfacesIsNotCountedTwice(t *testing.T) {
	line := func(name, rx, tx string) string {
		return name + ": " + rx + " 0 0 0 0 0 0 0 " + tx + " 0 0 0 0 0 0 0\n"
	}
	dev := line("lo", "9", "9") + line("eth0", "100", "50") + line("br-0c5a", "70", "20") + line("tailscale0", "30", "10") + line("eth0.5", "1", "1")
	if rx, tx := parseNetDev(dev); rx != 100 || tx != 50 {
		t.Errorf("got %d/%d, want only eth0", rx, tx)
	}
	if rx, _ := parseNetDev(line("lo", "9", "9") + line("tun0", "30", "10")); rx != 30 {
		t.Errorf("with no real interface the others should count, got %d", rx)
	}
}

func TestUnitCPUIsSteady(t *testing.T) {
	t0 := time.Unix(1000, 0)
	p := cpuSince(unitCPU{}, false, 0, t0, minCPUWindow)
	p = cpuSince(p, true, 5e9, t0.Add(10*time.Second), minCPUWindow)
	if p.cpu != 50 {
		t.Fatalf("cpu = %v, want 50", p.cpu)
	}
	if q := cpuSince(p, true, 5e9+1, t0.Add(10*time.Second+time.Millisecond), minCPUWindow); q.cpu != 50 {
		t.Errorf("a second reader changed the figure: %v", q.cpu)
	}
	if q := cpuSince(p, true, 9e9, t0.Add(time.Hour), minCPUWindow); q.cpu != 0 {
		t.Errorf("an hour-old reading gave %v", q.cpu)
	}
	if q := cpuSince(p, true, 1, t0.Add(20*time.Second), minCPUWindow); q.cpu != 0 {
		t.Errorf("a restarted unit gave %v", q.cpu)
	}
}

func TestFileCacheIsReadFromTheCgroup(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "a"), 0o755)
	os.WriteFile(filepath.Join(root, "a", "memory.stat"), []byte("anon 50\ninactive_file 30\nactive_file 12\n"), 0o644)
	if n := fileCache(root, "/a"); n != 42 {
		t.Errorf("got %d, want 42", n)
	}
	if fileCache(root, "/missing") != 0 || fileCache(root, "") != 0 {
		t.Error("an unreadable cgroup should count as no cache")
	}
}
