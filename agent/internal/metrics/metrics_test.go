package metrics

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const stat1 = "cpu  1000 0 500 8000 500 0 0 0 0 0\ncpu0 500 0 250 4000 250 0 0 0 0 0\nintr 1\n"
const stat2 = "cpu  1300 0 700 8400 600 0 0 0 0 0\ncpu0 650 0 350 4200 300 0 0 0 0 0\nintr 2\n"

const meminfo = `MemTotal:        2048000 kB
MemFree:          100000 kB
MemAvailable:    1024000 kB
SwapTotal:        512000 kB
SwapFree:         256000 kB
`

const netdev = `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 9999999  100    0    0    0     0          0         0  9999999  100    0    0    0     0       0          0
  eth0: 1000000  500    0    0    0     0          0         0   400000  300    0    0    0     0       0          0
veth12: 5555555  100    0    0    0     0          0         0  5555555  100    0    0    0     0       0          0
`

func TestParsers(t *testing.T) {
	idle, total, err := parseCPU(stat1)
	if err != nil || idle != 8500 || total != 10000 {
		t.Errorf("cpu: idle=%d total=%d err=%v", idle, total, err)
	}
	if _, _, err := parseCPU("nothing here"); err == nil {
		t.Error("a missing cpu line must be an error")
	}
	mt, ma, st, sf := parseMeminfo(meminfo)
	if mt != 2048000*1024 || ma != 1024000*1024 || st != 512000*1024 || sf != 256000*1024 {
		t.Errorf("meminfo: %d %d %d %d", mt, ma, st, sf)
	}
	if a, b, c := parseLoadavg("0.52 0.40 0.30 1/200 999\n"); a != 0.52 || b != 0.40 || c != 0.30 {
		t.Errorf("loadavg: %v %v %v", a, b, c)
	}
	if u := parseUptime("12345.67 9999.0\n"); u != 12345.67 {
		t.Errorf("uptime: %v", u)
	}
	// Loopback and container bridges must not inflate the host's network numbers.
	if rx, tx := parseNetDev(netdev); rx != 1000000 || tx != 400000 {
		t.Errorf("net: rx=%d tx=%d", rx, tx)
	}
}

func fakeProc(t *testing.T, stat, mem, net string) string {
	t.Helper()
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "net"), 0o755)
	os.WriteFile(filepath.Join(dir, "stat"), []byte(stat), 0o644)
	os.WriteFile(filepath.Join(dir, "meminfo"), []byte(mem), 0o644)
	os.WriteFile(filepath.Join(dir, "loadavg"), []byte("1.00 0.50 0.25 1/1 1\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "uptime"), []byte("100.0 50.0\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "net", "dev"), []byte(net), 0o644)
	return dir
}

func TestCollectorComputesRatesBetweenSamples(t *testing.T) {
	dir := fakeProc(t, stat1, meminfo, netdev)
	c := &Collector{proc: dir, root: "/"}
	t0 := time.Unix(1000, 0)

	first, err := c.Sample(t0)
	if err != nil {
		t.Fatal(err)
	}
	if first.CPU != 0 || first.NetRx != 0 {
		t.Errorf("the first sample has nothing to compare against: %+v", first)
	}
	if first.MemUsed != (2048000-1024000)*1024 || first.SwapUsed != 256000*1024 {
		t.Errorf("memory: %+v", first)
	}

	// 10s later: 1000 jiffies elapsed, 500 of them idle (idle+iowait), so 50% busy.
	os.WriteFile(filepath.Join(dir, "stat"), []byte(stat2), 0o644)
	os.WriteFile(filepath.Join(dir, "net", "dev"), []byte(`
  eth0: 3000000  500    0    0    0     0          0         0  1400000  300    0    0    0     0       0          0
`), 0o644)
	second, err := c.Sample(t0.Add(10 * time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(second.CPU-50) > 0.01 {
		t.Errorf("cpu = %.2f, want 50", second.CPU)
	}
	if second.NetRx != 200000 || second.NetTx != 100000 {
		t.Errorf("net rates rx=%v tx=%v, want 200000/100000 per second", second.NetRx, second.NetTx)
	}
	if got := len(c.History()); got != 2 {
		t.Errorf("history has %d samples", got)
	}
}

func TestHistoryIsBounded(t *testing.T) {
	c := &Collector{proc: fakeProc(t, stat1, meminfo, netdev), root: "/"}
	for i := 0; i < HistoryLen+50; i++ {
		c.Sample(time.Unix(int64(i), 0))
	}
	h := c.History()
	if len(h) != HistoryLen || h[len(h)-1].Time != int64(HistoryLen+49) {
		t.Errorf("history len %d last %d", len(h), h[len(h)-1].Time)
	}
}

func TestCollectorOnThisMachine(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("no /proc")
	}
	c := NewCollector()
	s, err := c.Sample(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s.MemTotal == 0 || s.DiskTotal == 0 || s.Uptime <= 0 {
		t.Errorf("implausible readings from the real /proc: %+v", s)
	}
}

func TestUnitReader(t *testing.T) {
	dir := t.TempDir()
	// Stand-in systemctl: 2s of CPU time consumed between two readings.
	counter := filepath.Join(dir, "n")
	os.WriteFile(counter, []byte("0"), 0o644)
	script := "#!/bin/sh\nn=$(cat " + counter + ")\n" +
		"printf 'LoadState=loaded\\nActiveState=active\\nSubState=running\\nMemoryCurrent=52428800\\nCPUUsageNSec=%s\\nNRestarts=2\\nActiveEnterTimestamp=Thu 2026-09-24 10:00:00 UTC\\n' \"$n\"\n"
	os.WriteFile(filepath.Join(dir, "systemctl"), []byte(script), 0o755)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))

	r := NewUnitReader()
	r.minWindow = 0
	a := r.Read(context.Background(), "deployhelper-shop.service")
	if a.State != "active" || a.SubState != "running" || a.MemBytes != 52428800 || a.Restarts != 2 || a.CPU != 0 {
		t.Errorf("first reading: %+v", a)
	}
	time.Sleep(200 * time.Millisecond)
	os.WriteFile(counter, []byte("100000000"), 0o644) // 0.1s of CPU in ~0.2s
	b := r.Read(context.Background(), "deployhelper-shop.service")
	if b.CPU < 20 || b.CPU > 80 {
		t.Errorf("cpu = %.1f%%, want about 50%%", b.CPU)
	}

	os.WriteFile(filepath.Join(dir, "systemctl"), []byte("#!/bin/sh\necho LoadState=not-found\n"), 0o755)
	if s := r.Read(context.Background(), "nope.service"); s.State != "not-installed" {
		t.Errorf("missing unit: %+v", s)
	}
}
