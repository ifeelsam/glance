package main

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Disk struct {
	Path  string `json:"path"`
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

type Vitals struct {
	CPU       float64   `json:"cpu"`
	History   []float64 `json:"history"` // CPU over the last few minutes, oldest first, see cpuLog
	Cores     []float64 `json:"cores"`
	MemUsed   uint64    `json:"memUsed"`
	MemTotal  uint64    `json:"memTotal"`
	SwapUsed  uint64    `json:"swapUsed"`
	SwapTotal uint64    `json:"swapTotal"`
	Disks     []Disk    `json:"disks"`
	Rx        float64   `json:"rx"`   // bytes per second
	Tx        float64   `json:"tx"`   // bytes per second
	Temp      float64   `json:"temp"` // hottest sensor in °C, 0 if none
	Temps     []Sensor  `json:"temps"`
	Load      []string  `json:"load"`
	Uptime    float64   `json:"uptime"` // seconds
}

type ticks struct{ total, idle uint64 }

const (
	logEvery = 5 * time.Second
	logKeep  = 120 // ten minutes
)

// cpuLog remembers how busy the server was, so its graph is full as soon as the
// page opens. It reads one small file every few seconds.
var cpuLog = struct {
	sync.Mutex
	last   ticks
	values []float64
}{}

// noteCPU adds one reading of /proc/stat to the log.
func noteCPU(stat string) error {
	t, err := parseCPU(stat)
	if err != nil {
		return err
	}
	cpuLog.Lock()
	defer cpuLog.Unlock()
	if cpuLog.last.total > 0 {
		cpuLog.values = append(cpuLog.values, math.Round(busy(cpuLog.last, t[0])*10)/10)
		if n := len(cpuLog.values); n > logKeep {
			cpuLog.values = slices.Clone(cpuLog.values[n-logKeep:])
		}
	}
	cpuLog.last = t[0]
	return nil
}

func recentCPU() []float64 {
	cpuLog.Lock()
	defer cpuLog.Unlock()
	return append([]float64{}, cpuLog.values...)
}

// watchCPU keeps the log until ctx ends, or at once where there is no /proc.
func watchCPU(ctx context.Context) {
	tick := time.NewTicker(logEvery)
	defer tick.Stop()
	for {
		b, err := os.ReadFile("/proc/stat")
		if err == nil {
			err = noteCPU(string(b))
		}
		if err != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// parseCPU returns ticks for all CPUs together, then for each core.
func parseCPU(stat string) ([]ticks, error) {
	var out []ticks
	for line := range strings.Lines(stat) {
		f := strings.Fields(line)
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		// user nice system idle iowait irq softirq steal; guest is already in user.
		var t ticks
		for i, s := range f[1:9] {
			n, err := strconv.ParseUint(s, 10, 64)
			if err != nil {
				return nil, err
			}
			t.total += n
			if i == 3 || i == 4 {
				t.idle += n
			}
		}
		out = append(out, t)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("unexpected /proc/stat")
	}
	return out, nil
}

func busy(a, b ticks) float64 {
	if b.total <= a.total {
		return 0
	}
	return min(100, max(0, 100*(1-float64(int64(b.idle-a.idle))/float64(b.total-a.total))))
}

// parseMem returns /proc/meminfo in bytes.
func parseMem(info string) (map[string]uint64, error) {
	m := map[string]uint64{}
	for line := range strings.Lines(info) {
		if f := strings.Fields(line); len(f) >= 2 {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			m[strings.TrimSuffix(f[0], ":")] = n * 1024
		}
	}
	if m["MemTotal"] == 0 || m["MemAvailable"] > m["MemTotal"] {
		return nil, fmt.Errorf("unexpected /proc/meminfo")
	}
	return m, nil
}

// parseNet sums bytes received and sent on real interfaces, skipping loopback
// and the virtual ones Docker creates.
func parseNet(dev string) (rx, tx uint64) {
	for line := range strings.Lines(dev) {
		name, rest, ok := strings.Cut(line, ":")
		name = strings.TrimSpace(name)
		if !ok || name == "lo" || slices.ContainsFunc([]string{"veth", "docker", "br-", "virbr"}, func(p string) bool { return strings.HasPrefix(name, p) }) {
			continue
		}
		if f := strings.Fields(rest); len(f) >= 9 {
			r, _ := strconv.ParseUint(f[0], 10, 64)
			t, _ := strconv.ParseUint(f[8], 10, 64)
			rx, tx = rx+r, tx+t
		}
	}
	return rx, tx
}

func diskUsage(path string) (Disk, error) {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return Disk{}, err
	}
	size := uint64(s.Bsize)
	used := (uint64(s.Blocks) - uint64(s.Bfree)) * size
	// Like df: space reserved for root counts as neither used nor free.
	return Disk{path, used, used + uint64(s.Bavail)*size}, nil
}

// Sensor is one temperature worth watching.
type Sensor struct {
	Label string  `json:"label"`
	C     float64 `json:"c"`
	Limit float64 `json:"limit,omitempty"` // where the chip says it is too hot, 0 if it does not say
}

// chips says how to name the temperature chips the kernel knows about, and which
// reading stands for the chip: the first label that starts with one of pick, else
// the hottest. A CPU has a reading per core and one for the whole package.
var chips = map[string]struct {
	label string
	pick  []string
}{
	"coretemp": {"CPU", []string{"Package"}}, "k10temp": {"CPU", []string{"Tctl", "Tdie"}}, "zenpower": {"CPU", []string{"Tdie", "Tctl"}},
	"cpu_thermal": {"CPU", nil}, "cpu-thermal": {"CPU", nil}, "x86_pkg_temp": {"CPU", nil}, "soc_thermal": {"CPU", nil},
	"nvme": {"NVMe", []string{"Composite"}}, "drivetemp": {"Drive", nil},
	"amdgpu": {"GPU", []string{"edge"}}, "radeon": {"GPU", nil}, "nouveau": {"GPU", nil},
	"acpitz": {"Board", nil}, "pch_skylake": {"Chipset", nil}, "pch_cannonlake": {"Chipset", nil},
}

// sensors reads the chips under dir (/sys/class/hwmon): one entry per chip, in a
// steady order, named so a person knows what is hot.
func sensors(dir string) []Sensor {
	out := []Sensor{}
	seen := map[string]int{}
	paths, _ := filepath.Glob(filepath.Join(dir, "hwmon*"))
	sort.Slice(paths, func(i, j int) bool { // hwmon2 before hwmon10
		a, b := strings.TrimPrefix(filepath.Base(paths[i]), "hwmon"), strings.TrimPrefix(filepath.Base(paths[j]), "hwmon")
		x, _ := strconv.Atoi(a)
		y, _ := strconv.Atoi(b)
		return x < y
	})
	num := func(path string) float64 {
		b, err := os.ReadFile(path)
		if err != nil {
			return 0
		}
		n, _ := strconv.ParseFloat(strings.TrimSpace(string(b)), 64)
		return n / 1000
	}
	text := func(path string) string {
		b, _ := os.ReadFile(path)
		return strings.TrimSpace(string(b))
	}
	for _, chip := range paths {
		name := text(filepath.Join(chip, "name"))
		info, known := chips[name]
		if !known {
			if name == "" {
				continue
			}
			info.label = strings.ToUpper(name[:1]) + strings.ReplaceAll(name[1:], "_", " ")
		}
		var best Sensor
		var picked, found bool
		inputs, _ := filepath.Glob(filepath.Join(chip, "temp*_input"))
		for _, in := range inputs {
			c := num(in)
			if c <= 0 || c >= 150 { // a sensor that is not wired reads 0 or nonsense
				continue
			}
			base := strings.TrimSuffix(in, "_input")
			r := Sensor{text(base + "_label"), c, num(base + "_crit")}
			if r.Limit == 0 {
				r.Limit = num(base + "_max")
			}
			wanted := false
			for _, p := range info.pick {
				wanted = wanted || strings.HasPrefix(r.Label, p)
			}
			if !found || (wanted && !picked) || (wanted == picked && r.C > best.C) {
				best, found, picked = r, true, picked || wanted
			}
		}
		if !found {
			continue
		}
		seen[info.label]++
		best.Label = info.label
		if n := seen[info.label]; n > 1 {
			best.Label = fmt.Sprintf("%s %d", info.label, n)
		}
		out = append(out, best)
	}
	return out
}

func hottest() (temp float64) {
	files, _ := filepath.Glob("/sys/class/hwmon/hwmon*/temp*_input")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if n, err := strconv.ParseFloat(strings.TrimSpace(string(b)), 64); err == nil && n/1000 < 150 {
			temp = max(temp, n/1000)
		}
	}
	return temp
}

func vitals(disks []string) func(context.Context) (any, error) {
	return func(context.Context) (any, error) {
		var failed error
		read := func(path string) string {
			b, err := os.ReadFile(path)
			if err != nil {
				failed = err
			}
			return string(b)
		}
		const window = 500 * time.Millisecond
		stat1, net1 := read("/proc/stat"), read("/proc/net/dev")
		time.Sleep(window)
		stat2, net2 := read("/proc/stat"), read("/proc/net/dev")
		info, up, load := read("/proc/meminfo"), read("/proc/uptime"), read("/proc/loadavg")
		if failed != nil {
			return nil, failed
		}
		a, err := parseCPU(stat1)
		if err != nil {
			return nil, err
		}
		b, err := parseCPU(stat2)
		if err != nil {
			return nil, err
		}
		mem, err := parseMem(info)
		if err != nil {
			return nil, err
		}
		v := Vitals{
			CPU: busy(a[0], b[0]), History: recentCPU(), Cores: []float64{}, Disks: []Disk{},
			MemTotal: mem["MemTotal"], MemUsed: mem["MemTotal"] - mem["MemAvailable"],
			SwapTotal: mem["SwapTotal"], SwapUsed: mem["SwapTotal"] - mem["SwapFree"],
			Temp: hottest(), Temps: sensors("/sys/class/hwmon"),
		}
		for i := 1; i < min(len(a), len(b)); i++ {
			v.Cores = append(v.Cores, busy(a[i], b[i]))
		}
		rx1, tx1 := parseNet(net1)
		rx2, tx2 := parseNet(net2)
		if rx2 >= rx1 && tx2 >= tx1 {
			v.Rx, v.Tx = float64(rx2-rx1)/window.Seconds(), float64(tx2-tx1)/window.Seconds()
		}
		if len(disks) == 0 {
			disks = []string{"/"}
		}
		for _, path := range disks {
			if d, err := diskUsage(path); err == nil {
				v.Disks = append(v.Disks, d)
			}
		}
		if f := strings.Fields(load); len(f) >= 3 {
			v.Load = f[:3]
		}
		first, _, _ := strings.Cut(up, " ")
		v.Uptime, _ = strconv.ParseFloat(first, 64)
		return v, nil
	}
}

type ContainerMem struct {
	Name  string `json:"name"`
	Bytes uint64 `json:"bytes"`
}

// containerMemory reads each running container's memory through the read-only
// Docker proxy, largest first.
func containerMemory(read string) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		api := API{URL: read}
		var list []struct {
			ID    string `json:"Id"`
			Names []string
		}
		if err := api.get(ctx, "/containers/json", "", "", &list); err != nil {
			return nil, err
		}
		out := []ContainerMem{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		limit := make(chan struct{}, 8)
		for _, c := range list {
			wg.Go(func() {
				limit <- struct{}{}
				defer func() { <-limit }()
				var s struct {
					Memory struct {
						Usage uint64            `json:"usage"`
						Stats map[string]uint64 `json:"stats"`
					} `json:"memory_stats"`
				}
				if err := api.get(ctx, "/containers/"+c.ID+"/stats?stream=false&one-shot=true", "", "", &s); err != nil || len(c.Names) == 0 {
					return
				}
				// Subtract reclaimable file cache, as `docker stats` does.
				used := s.Memory.Usage
				if cache := s.Memory.Stats["inactive_file"]; cache < used {
					used -= cache
				}
				mu.Lock()
				defer mu.Unlock()
				out = append(out, ContainerMem{strings.TrimPrefix(c.Names[0], "/"), used})
			})
		}
		wg.Wait()
		sort.Slice(out, func(i, j int) bool { return out[i].Bytes > out[j].Bytes })
		return out, nil
	}
}
