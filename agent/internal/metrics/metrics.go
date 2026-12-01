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

// virtualNet are interfaces whose traffic also passes through the server's real one
// (containers, bridges, VPN tunnels, bonds), so counting them would count it twice.
var virtualNet = []string{"veth", "docker", "podman", "br", "virbr", "lxc", "lxd", "vnet", "cni", "flannel", "cali",
	"tailscale", "wg", "tun", "tap", "zt", "bond", "team", "dummy", "ifb"}

func isVirtualNet(name string) bool {
	if strings.Contains(name, ".") { // a VLAN on top of another interface
		return true
	}
	for _, p := range virtualNet {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// parseNetDev sums received and transmitted bytes over the server's real network
// interfaces. If it seems to have none (unusual containers), all but loopback count.
func parseNetDev(s string) (rx, tx uint64) {
	var allRx, allTx uint64
	found := false
	defer func() {
		if !found {
			rx, tx = allRx, allTx
		}
	}()
	for _, line := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		r, _ := strconv.ParseUint(f[0], 10, 64)
		t, _ := strconv.ParseUint(f[8], 10, 64)
		allRx += r
		allTx += t
		if isVirtualNet(name) {
			continue
		}
		found = true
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
		// Like df: blocks reserved for root can't be used by apps, so they aren't
		// counted as space. Otherwise a full disk would show as about 95%.
		s.DiskUsed = (st.Blocks - st.Bfree) * uint64(st.Bsize)
		s.DiskTotal = s.DiskUsed + st.Bavail*uint64(st.Bsize)
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.havePrev {
		if dt := total - c.prevTotal; dt > 0 && total >= c.prevTotal {
			busy := dt - (idle - c.prevIdle)
			// iowait can run backwards a little, which must not read as over 100%.
			s.CPU = max(0, min(100, float64(int64(busy))/float64(dt)*100))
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
	prev map[string]unitCPU
	// minWindow is minCPUWindow, shortened by tests.
	minWindow time.Duration
}

type unitCPU struct {
	nanos uint64
	at    time.Time
	cpu   float64
}

const (
	// Readings closer together than this reuse the last figure, so a second open
	// tab doesn't turn it into noise.
	minCPUWindow = 2 * time.Second
	// A reading older than this would give an average over the gap, not "now".
	maxCPUWindow = time.Minute
)

// cpuSince turns a unit's CPU time into percent of one core, given its last reading.
func cpuSince(p unitCPU, ok bool, nanos uint64, now time.Time, minWindow time.Duration) unitCPU {
	gap := now.Sub(p.at)
	switch {
	case !ok || nanos < p.nanos || gap > maxCPUWindow:
		return unitCPU{nanos: nanos, at: now}
	case gap < minWindow:
		return p
	}
	return unitCPU{nanos: nanos, at: now, cpu: float64(nanos-p.nanos) / 1e9 / gap.Seconds() * 100}
}

// fileCache is how much of a unit's memory is cached file contents, which the kernel
// gives back whenever it is needed. 0 when it can't be read (cgroup v1).
func fileCache(root, cgroup string) uint64 {
	if cgroup == "" || strings.Contains(cgroup, "..") {
		return 0
	}
	b, err := os.ReadFile(root + cgroup + "/memory.stat")
	if err != nil {
		return 0
	}
	var n uint64
	for _, line := range strings.Split(string(b), "\n") {
		if f := strings.Fields(line); len(f) == 2 && (f[0] == "inactive_file" || f[0] == "active_file") {
			n += atoi64(f[1])
		}
	}
	return n
}

func NewUnitReader() *UnitReader {
	return &UnitReader{prev: map[string]unitCPU{}, minWindow: minCPUWindow}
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
		"-p", "ActiveState,SubState,MemoryCurrent,CPUUsageNSec,NRestarts,ActiveEnterTimestamp,LoadState,ControlGroup").Output()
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
	st.MemBytes -= min(fileCache("/sys/fs/cgroup", m["ControlGroup"]), st.MemBytes)
	st.Restarts = int(atoi64(m["NRestarts"]))
	st.Since = m["ActiveEnterTimestamp"]

	nanos, now := atoi64(m["CPUUsageNSec"]), time.Now()
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.prev[unit]
	next := cpuSince(p, ok, nanos, now, r.minWindow)
	r.prev[unit] = next
	st.CPU = next.cpu
	return st
}
