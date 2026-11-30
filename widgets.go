package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
)

type Stat struct {
	Label string `json:"label"`
	Value string `json:"value"`
	// Parts draws the stat as a split bar.
	Parts []Point `json:"parts,omitempty"`
}

type Point struct {
	Label string  `json:"label"`
	N     float64 `json:"n"`
	Text  string  `json:"text"`
}

type widget struct {
	ID, Name string
	Kind     string // which browser renderer draws it
	Every    int    // refresh interval in seconds
	Icon     string
	fetch    func(context.Context) (any, error)
}

func plain(f func(context.Context) ([]Stat, error)) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) { return f(ctx) }
}

// widgets lists what this config can show, in page order.
func widgets(c Config, m *Monitor) []widget {
	var list []widget
	if c.Docker.Read != "" {
		list = append(list, widget{"setup", "Setup check", "setup", 60, "", setupCheck(c)})
	}
	if a := c.Widgets.Audiobookshelf; a.set() {
		list = append(list, widget{"audiobookshelf", "Listening room", "listening", 60, iconURL("audiobookshelf"), listening(a)})
	}
	list = append(list, widget{"activity", "Activity", "activity", 30, "", func(context.Context) (any, error) { return m.events(), nil }})
	list = append(list, widget{"system", "Server room", "server", 5, "", vitals(c.Disks)})
	if c.Docker.Read != "" {
		list = append(list, widget{"memory", "Memory map", "memory", 20, "", containerMemory(c.Docker.Read)})
	}
	if a := c.Widgets.Immich; a.set() {
		list = append(list, widget{"immich", "Immich", "stats", 60, iconURL("immich"), plain(immich(a))})
	}
	if a := c.Widgets.Jellyfin; a.set() {
		list = append(list, widget{"jellyfin", "Jellyfin", "stats", 30, iconURL("jellyfin"), plain(jellyfin(a))})
	}
	return list
}

// widgetHandler serves one widget's numbers. The browser only asks for widgets
// that are switched on.
func widgetHandler(configPath string, m *Monitor) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		if err != nil {
			log.Print(err)
			http.Error(w, "config error", http.StatusInternalServerError)
			return
		}
		for _, wd := range widgets(cfg, m) {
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
