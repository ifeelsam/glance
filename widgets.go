package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type Stat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	// Optional extras that change how the stat is drawn.
	Percent *float64 `json:"percent,omitempty"` // ring gauge
	Bars    []Point  `json:"bars,omitempty"`    // column chart
	Parts   []Point  `json:"parts,omitempty"`   // split bar
}

type Point struct {
	Label string  `json:"label"`
	N     float64 `json:"n"`
	Text  string  `json:"text"`
}

type widget struct {
	ID, Name string
	Every    int // refresh interval in seconds
	fetch    func(context.Context) ([]Stat, error)
	Icon     string
}

// widgets lists what this config can show.
func widgets(c Config) []widget {
	list := []widget{{"system", "Server", 5, systemStats, ""}}
	if a := c.Widgets.Audiobookshelf; a.set() {
		list = append(list, widget{"audiobookshelf", "Audiobookshelf", 60, audiobookshelf(a), iconURL("audiobookshelf")})
	}
	if a := c.Widgets.Immich; a.set() {
		list = append(list, widget{"immich", "Immich", 60, immich(a), iconURL("immich")})
	}
	if a := c.Widgets.Jellyfin; a.set() {
		list = append(list, widget{"jellyfin", "Jellyfin", 30, jellyfin(a), iconURL("jellyfin")})
	}
	return list
}

// widgetHandler serves one widget's numbers. The browser only asks for widgets
// that are switched on.
func widgetHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		for _, wd := range widgets(cfg) {
			if wd.ID != r.PathValue("id") {
				continue
			}
			stats, err := wd.fetch(r.Context())
			if err != nil {
				log.Printf("widget %s: %v", wd.ID, err)
				http.Error(w, "unavailable", http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			json.NewEncoder(w).Encode(stats)
			return
		}
		http.NotFound(w, r)
	}
}

// parseCPU returns total and idle ticks from the first line of /proc/stat.
func parseCPU(stat string) (total, idle uint64, err error) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 9 || f[0] != "cpu" {
		return 0, 0, fmt.Errorf("unexpected /proc/stat line %q", line)
	}
	// user nice system idle iowait irq softirq steal; guest is already in user.
	for i, s := range f[1:9] {
		n, err := strconv.ParseUint(s, 10, 64)
		if err != nil {
			return 0, 0, err
		}
		total += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return total, idle, nil
}

// parseMem returns total and used bytes from /proc/meminfo.
func parseMem(info string) (total, used uint64, err error) {
	kb := map[string]uint64{}
	for line := range strings.Lines(info) {
		if f := strings.Fields(line); len(f) >= 2 {
			kb[strings.TrimSuffix(f[0], ":")], _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	t, a := kb["MemTotal"], kb["MemAvailable"]
	if t == 0 || a > t {
		return 0, 0, fmt.Errorf("unexpected /proc/meminfo")
	}
	return t * 1024, (t - a) * 1024, nil
}

func readCPU() (uint64, uint64, error) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, err
	}
	return parseCPU(string(b))
}

func systemStats(ctx context.Context) ([]Stat, error) {
	t1, i1, err := readCPU()
	if err != nil {
		return nil, err
	}
	time.Sleep(250 * time.Millisecond)
	t2, i2, err := readCPU()
	if err != nil {
		return nil, err
	}
	cpu := 0.0
	if t2 > t1 {
		cpu = max(0, 100*(1-float64(int64(i2-i1))/float64(t2-t1)))
	}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return nil, err
	}
	total, used, err := parseMem(string(b))
	if err != nil {
		return nil, err
	}
	b, err = os.ReadFile("/proc/uptime")
	if err != nil {
		return nil, err
	}
	first, _, _ := strings.Cut(string(b), " ")
	up, err := strconv.ParseFloat(first, 64)
	if err != nil {
		return nil, err
	}
	ram := 100 * float64(used) / float64(total)
	return []Stat{
		{Label: "CPU", Value: fmt.Sprintf("%.0f%%", cpu), Percent: &cpu},
		{Label: "RAM", Value: fmt.Sprintf("%s of %s", bytesText(float64(used)), bytesText(float64(total))), Percent: &ram},
		{Label: "Uptime", Value: fmt.Sprintf("%dd %dh", int(up)/86400, int(up)%86400/3600)},
	}, nil
}

// bytesText formats a byte count with binary units.
func bytesText(n float64) string {
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	i := 0
	for n >= 1024 && i < len(units)-1 {
		n /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", n)
	}
	return fmt.Sprintf("%.1f %s", n, units[i])
}
