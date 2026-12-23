package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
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
	ID    string
	fetch func(context.Context) (any, error)
}

func plain(f func(context.Context) ([]Stat, error)) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) { return f(ctx) }
}

// live names the apps whose tile shows more than a link.
func (c Config) live() map[string]bool {
	return map[string]bool{
		"audiobookshelf": c.Widgets.Audiobookshelf.set(),
		"immich":         c.Widgets.Immich.set(),
		"jellyfin":       c.Widgets.Jellyfin.set(),
		"jellyseerr":     c.Widgets.Jellyseerr.set(),
	}
}

// widgets lists the data this config can serve.
func widgets(c Config, m *Monitor) []widget {
	list := []widget{
		{"system", vitals(c.Disks)},
		{"activity", func(context.Context) (any, error) { return m.events(), nil }},
	}
	if c.Docker.Read != "" {
		list = append(list, widget{"setup", setupCheck(c, m)}, widget{"memory", containerMemory(c.Docker.Read)})
	}
	if a := c.Widgets.Audiobookshelf; a.set() {
		list = append(list, widget{"audiobookshelf", listening(a)})
	}
	if a := c.Widgets.Immich; a.set() {
		list = append(list, widget{"immich", plain(immich(a))})
		if a.Photos {
			list = append(list, widget{"photos", onThisDay(a, time.Now)})
		}
	}
	if a := c.Widgets.Jellyfin; a.set() {
		list = append(list, widget{"jellyfin", plain(jellyfin(a))})
	}
	if a := c.Widgets.Jellyseerr; a.set() {
		list = append(list, widget{"jellyseerr", plain(seerrTile(a))}, widget{"requests", seerrRequests(a)})
	}
	return list
}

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
