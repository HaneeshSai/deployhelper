// Package metrics samples host and per-service resource usage from /proc and
// systemd, and keeps a short in-memory history for the dashboard charts.
package metrics

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	SampleInterval = 5 * time.Second
	HistoryLen     = 720 // one hour at 5s
)

type Sample struct {
	Time      int64   `json:"t"`
	CPU       float64 `json:"cpu"` // percent of all cores, 0-100
	MemUsed   uint64  `json:"memUsed"`
	MemTotal  uint64  `json:"memTotal"`
	SwapUsed  uint64  `json:"swapUsed"`
	SwapTotal uint64  `json:"swapTotal"`
	Load1     float64 `json:"load1"`
	Load5     float64 `json:"load5"`
	Load15    float64 `json:"load15"`
	NetRx     float64 `json:"netRx"` // bytes per second
	NetTx     float64 `json:"netTx"`
	DiskUsed  uint64  `json:"diskUsed"`
	DiskTotal uint64  `json:"diskTotal"`
	Uptime    float64 `json:"uptime"` // seconds
}

// ---- /proc parsing (pure functions, tested against fixtures) ----

// parseCPU returns the idle and total jiffies from the aggregate "cpu" line.
func parseCPU(stat string) (idle, total uint64, err error) {
	for _, line := range strings.Split(stat, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		for i, v := range f[1:] {
			n, err := strconv.ParseUint(v, 10, 64)
			if err != nil {
				return 0, 0, err
			}
			// user nice system idle iowait irq softirq steal ...; guest time is
			// already inside user, so stop after steal (index 7).
			if i > 7 {
				break
			}
			total += n
			if i == 3 || i == 4 { // idle + iowait
				idle += n
			}
		}
		return idle, total, nil
	}
	return 0, 0, fmt.Errorf("no cpu line in /proc/stat")
}

func meminfoKB(s, key string) uint64 {
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, key+":") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				n, _ := strconv.ParseUint(f[1], 10, 64)
				return n * 1024
			}
		}
	}
	return 0
}

// parseMeminfo returns bytes: total, available, swap total, swap free.
func parseMeminfo(s string) (total, avail, swapTotal, swapFree uint64) {
	return meminfoKB(s, "MemTotal"), meminfoKB(s, "MemAvailable"), meminfoKB(s, "SwapTotal"), meminfoKB(s, "SwapFree")
}

func parseLoadavg(s string) (l1, l5, l15 float64) {
	f := strings.Fields(s)
	if len(f) >= 3 {
		l1, _ = strconv.ParseFloat(f[0], 64)
		l5, _ = strconv.ParseFloat(f[1], 64)
		l15, _ = strconv.ParseFloat(f[2], 64)
	}
	return
}

func parseUptime(s string) float64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// parseNetDev sums received and transmitted bytes over all non-loopback interfaces.
func parseNetDev(s string) (rx, tx uint64) {
	for _, line := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		rx += r
		tx += t
	}
	return
}

// MemoryTotals returns this machine's physical memory and swap in bytes, or
// zeros when /proc isn't available.
func MemoryTotals() (mem, swap uint64) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	total, _, swapTotal, _ := parseMeminfo(string(b))
	return total, swapTotal
}

// ---- collector ----

type Collector struct {
	proc string // /proc, overridable for tests
	root string // path whose filesystem is reported as "disk"

	mu      sync.Mutex
	history []Sample

	prevIdle, prevTotal uint64
	prevRx, prevTx      uint64
	prevTime            time.Time
	havePrev            bool
}

func NewCollector() *Collector { return &Collector{proc: "/proc", root: "/"} }

func (c *Collector) read(name string) string {
	b, _ := os.ReadFile(c.proc + "/" + name)
	return string(b)
}

// Sample reads the current values and appends them to the history. CPU and
// network rates are computed against the previous sample, so the first one
// reports zero for both.
func (c *Collector) Sample(now time.Time) (Sample, error) {
	idle, total, err := parseCPU(c.read("stat"))
	if err != nil {
		return Sample{}, err
	}
	memTotal, memAvail, swapTotal, swapFree := parseMeminfo(c.read("meminfo"))
	l1, l5, l15 := parseLoadavg(c.read("loadavg"))
	rx, tx := parseNetDev(c.read("net/dev"))

	s := Sample{
		Time: now.Unix(), MemTotal: memTotal, MemUsed: memTotal - min(memAvail, memTotal),
		SwapTotal: swapTotal, SwapUsed: swapTotal - min(swapFree, swapTotal),
		Load1: l1, Load5: l5, Load15: l15, Uptime: parseUptime(c.read("uptime")),
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(c.root, &st); err == nil {
		s.DiskTotal = st.Blocks * uint64(st.Bsize)
		s.DiskUsed = (st.Blocks - st.Bfree) * uint64(st.Bsize)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.havePrev {
		if dt := total - c.prevTotal; dt > 0 && total >= c.prevTotal {
			busy := dt - (idle - c.prevIdle)
			s.CPU = float64(busy) / float64(dt) * 100
		}
		if secs := now.Sub(c.prevTime).Seconds(); secs > 0 {
			if rx >= c.prevRx {
				s.NetRx = float64(rx-c.prevRx) / secs
			}
			if tx >= c.prevTx {
				s.NetTx = float64(tx-c.prevTx) / secs
			}
		}
	}
	c.prevIdle, c.prevTotal, c.prevRx, c.prevTx, c.prevTime, c.havePrev = idle, total, rx, tx, now, true

	c.history = append(c.history, s)
	if len(c.history) > HistoryLen {
		c.history = c.history[len(c.history)-HistoryLen:]
	}
	return s, nil
}

// Run samples every interval until ctx ends.
func (c *Collector) Run(ctx context.Context, interval time.Duration) {
	_, _ = c.Sample(time.Now())
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			_, _ = c.Sample(now)
		}
	}
}

func (c *Collector) History() []Sample {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]Sample(nil), c.history...)
}

func (c *Collector) Latest() (Sample, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.history) == 0 {
		return Sample{}, false
	}
	return c.history[len(c.history)-1], true
}

// ---- per-service stats from systemd ----

type UnitStats struct {
	State    string  `json:"state"`    // active | inactive | failed | unknown ...
	SubState string  `json:"subState"` // running | dead | exited ...
	MemBytes uint64  `json:"memBytes"`
	CPU      float64 `json:"cpu"` // percent of one core since the last reading
	Restarts int     `json:"restarts"`
	Since    string  `json:"since"`
	cpuNanos uint64
}

// UnitReader reads systemd unit stats and turns CPU time into a percentage by
// remembering each unit's previous reading.
type UnitReader struct {
	mu   sync.Mutex
	prev map[string]struct {
		nanos uint64
		at    time.Time
	}
}

func NewUnitReader() *UnitReader {
	return &UnitReader{prev: map[string]struct {
		nanos uint64
		at    time.Time
	}{}}
}

func parseShow(out string) map[string]string {
	m := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[k] = strings.TrimSpace(v)
		}
	}
	return m
}

func atoi64(v string) uint64 {
	n, err := strconv.ParseUint(v, 10, 64) // "[not set]" and "" fail and give 0
	if err != nil {
		return 0
	}
	return n
}

func (r *UnitReader) Read(ctx context.Context, unit string) UnitStats {
	st := UnitStats{State: "unknown"}
	if _, err := exec.LookPath("systemctl"); err != nil {
		return st
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "show", unit,
		"-p", "ActiveState,SubState,MemoryCurrent,CPUUsageNSec,NRestarts,ActiveEnterTimestamp,LoadState").Output()
	if err != nil {
		return st
	}
	m := parseShow(string(out))
	if m["LoadState"] == "not-found" {
		st.State = "not-installed"
		return st
	}
	st.State, st.SubState = m["ActiveState"], m["SubState"]
	st.MemBytes = atoi64(m["MemoryCurrent"])
	st.Restarts = int(atoi64(m["NRestarts"]))
	st.Since = m["ActiveEnterTimestamp"]

	nanos, now := atoi64(m["CPUUsageNSec"]), time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	if p, ok := r.prev[unit]; ok && nanos >= p.nanos {
		if secs := now.Sub(p.at).Seconds(); secs > 0 {
			st.CPU = float64(nanos-p.nanos) / 1e9 / secs * 100
		}
	}
	r.prev[unit] = struct {
		nanos uint64
		at    time.Time
	}{nanos, now}
	return st
}
