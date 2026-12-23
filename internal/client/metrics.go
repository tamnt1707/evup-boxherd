package client

import (
	"context"
	"math"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"boxherd/internal/core"
)

// cpuSample is how long Linux CPU use is measured for.
const cpuSample = 200 * time.Millisecond

// collectMetrics takes a snapshot of this machine's load. Values that cannot be
// read stay zero: a partial report is better than none.
func collectMetrics(ctx context.Context) *core.Metrics {
	m := &core.Metrics{CPUs: runtime.NumCPU()}
	m.DiskTotalBytes, m.DiskFreeBytes = diskUsage(core.UserHome())
	if runtime.GOOS == "darwin" {
		darwinMetrics(ctx, m)
	} else {
		linuxMetrics(ctx, m)
	}
	m.CPUPercent = math.Round(min(max(m.CPUPercent, 0), 100)*10) / 10
	return m
}

func diskUsage(path string) (total, free uint64) {
	var st syscall.Statfs_t
	if syscall.Statfs(path, &st) != nil {
		return 0, 0
	}
	size := uint64(st.Bsize) // its type differs between Linux and macOS
	return st.Blocks * size, st.Bavail * size
}

func memoryGB() int {
	var total uint64
	if runtime.GOOS == "darwin" {
		total, _ = strconv.ParseUint(commandOutput(context.Background(), "/usr/sbin/sysctl", "-n", "hw.memsize"), 10, 64)
	} else {
		total, _ = parseMeminfo(readText("/proc/meminfo"))
	}
	return int(float64(total)/(1<<30) + 0.5)
}

func readText(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func commandOutput(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, name, args...).Output()
	return strings.TrimSpace(string(out))
}

func linuxMetrics(ctx context.Context, m *core.Metrics) {
	total, available := parseMeminfo(readText("/proc/meminfo"))
	m.MemTotalBytes = total
	if available <= total {
		m.MemUsedBytes = total - available
	}
	if f := strings.Fields(readText("/proc/loadavg")); len(f) > 0 {
		m.Load1, _ = strconv.ParseFloat(f[0], 64)
	}
	if f := strings.Fields(readText("/proc/uptime")); len(f) > 0 {
		up, _ := strconv.ParseFloat(f[0], 64)
		m.UptimeSeconds = int64(up)
	}
	busy1, all1 := parseProcStat(readText("/proc/stat"))
	select {
	case <-ctx.Done():
		return
	case <-time.After(cpuSample):
	}
	busy2, all2 := parseProcStat(readText("/proc/stat"))
	if all2 > all1 && busy2 >= busy1 {
		m.CPUPercent = 100 * float64(busy2-busy1) / float64(all2-all1)
	}
}

// parseMeminfo reads the total and available memory from /proc/meminfo.
func parseMeminfo(s string) (total, available uint64) {
	for line := range strings.Lines(s) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			available = kb * 1024
		}
	}
	return total, available
}

// parseProcStat reads the busy and total CPU ticks from /proc/stat.
func parseProcStat(s string) (busy, total uint64) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return 0, 0
	}
	// user nice system idle iowait irq softirq steal; guest time is already in user.
	for i, v := range f[1:min(len(f), 9)] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i != 3 && i != 4 { // idle, iowait
			busy += n
		}
	}
	return busy, total
}

// darwinMetrics uses the system's command line tools, to stay free of cgo.
func darwinMetrics(ctx context.Context, m *core.Metrics) {
	m.MemTotalBytes, _ = strconv.ParseUint(commandOutput(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize"), 10, 64)
	m.MemUsedBytes = min(parseVMStat(commandOutput(ctx, "/usr/bin/vm_stat")), m.MemTotalBytes)
	m.Load1 = parseLoadavg(commandOutput(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg"))
	if boot := parseBoottime(commandOutput(ctx, "/usr/sbin/sysctl", "-n", "kern.boottime")); boot > 0 {
		m.UptimeSeconds = time.Now().Unix() - boot
	}
	// ps reports each process relative to one CPU.
	m.CPUPercent = sumColumn(commandOutput(ctx, "/bin/ps", "-A", "-o", "%cpu=")) / float64(m.CPUs)
}

var (
	pageSizeRE = regexp.MustCompile(`page size of (\d+) bytes`)
	boottimeRE = regexp.MustCompile(`sec = (\d+)`)
)

// parseVMStat returns the memory in use as Activity Monitor counts it: app
// memory, wired memory and the compressor.
func parseVMStat(s string) uint64 {
	match := pageSizeRE.FindStringSubmatch(s)
	if match == nil {
		return 0
	}
	pageSize, _ := strconv.ParseUint(match[1], 10, 64)
	pages := map[string]uint64{}
	for line := range strings.Lines(s) {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(strings.Trim(value, " .\n"), 10, 64)
		if err == nil {
			pages[name] = n
		}
	}
	app := pages["Anonymous pages"] - min(pages["Pages purgeable"], pages["Anonymous pages"])
	return (app + pages["Pages wired down"] + pages["Pages occupied by compressor"]) * pageSize
}

// parseLoadavg reads the one minute load from "{ 1.23 1.10 1.00 }".
func parseLoadavg(s string) float64 {
	f := strings.Fields(strings.Trim(s, "{} "))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

// parseBoottime reads the seconds from "{ sec = 1700000000, usec = 0 } ...".
func parseBoottime(s string) int64 {
	match := boottimeRE.FindStringSubmatch(s)
	if match == nil {
		return 0
	}
	v, _ := strconv.ParseInt(match[1], 10, 64)
	return v
}

func sumColumn(s string) (sum float64) {
	for _, f := range strings.Fields(s) {
		v, _ := strconv.ParseFloat(strings.Replace(f, ",", ".", 1), 64)
		sum += v
	}
	return sum
}
