package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Photo is a picture taken on this day in an earlier year.
type Photo struct {
	ID   string `json:"id"`
	Year int    `json:"year"`
}

const photosPerYear = 6

// offered holds the photos the page was last told about. Only those can be
// fetched through this server, so a visitor cannot use it to browse the library.
var offered struct {
	sync.Mutex
	ids map[string]bool
}

// onThisDay asks Immich for its own "on this day" memories. The key needs
// memory.read, and asset.view for the pictures.
func onThisDay(a API, now func() time.Time) func(context.Context) (any, error) {
	return func(ctx context.Context) (any, error) {
		var memories []struct {
			Type string `json:"type"`
			Data struct {
				Year int `json:"year"`
			} `json:"data"`
			Assets []struct {
				ID         string `json:"id"`
				Type       string `json:"type"`
				Visibility string `json:"visibility"`
				IsTrashed  bool   `json:"isTrashed"`
			} `json:"assets"`
		}
		today := now()
		if err := a.get(ctx, "/api/memories?type=on_this_day&for="+today.Format(time.DateOnly), "x-api-key", a.Key, &memories); err != nil {
			return nil, err
		}
		photos, ids := []Photo{}, map[string]bool{}
		for _, m := range memories {
			if m.Type != "on_this_day" || m.Data.Year <= 0 || m.Data.Year >= today.Year() {
				continue
			}
			n := 0
			for _, p := range m.Assets {
				// Archived, hidden and locked pictures were put away on purpose.
				if p.Type != "IMAGE" || p.IsTrashed || (p.Visibility != "" && p.Visibility != "timeline") || !itemID.MatchString(p.ID) || n == photosPerYear {
					continue
				}
				n++
				photos, ids[p.ID] = append(photos, Photo{p.ID, m.Data.Year}), true
			}
		}
		offered.Lock()
		offered.ids = ids
		offered.Unlock()
		return photos, nil
	}
}

// Artwork the Jellyfin tile was told about, and nothing else.
var arts struct {
	sync.Mutex
	ids map[string]bool
}

func offerArt(id string) {
	arts.Lock()
	defer arts.Unlock()
	if arts.ids == nil || len(arts.ids) > 50 {
		arts.ids = map[string]bool{}
	}
	arts.ids[id] = true
}

// artHandler passes the backdrop of what Jellyfin is playing.
func artHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		a, id := cfg.Widgets.Jellyfin, r.PathValue("id")
		arts.Lock()
		ok := arts.ids[id]
		arts.Unlock()
		if err != nil || !a.set() || !a.Titles || !ok {
			http.NotFound(w, r)
			return
		}
		passImage(w, r, strings.TrimRight(a.URL, "/")+"/Items/"+url.PathEscape(id)+"/Images/Backdrop?maxWidth=1280&quality=85", "Authorization", `MediaBrowser Token="`+a.Key+`"`)
	}
}

// photoHandler passes an offered photo through, so the key stays on the server.
func photoHandler(configPath string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cfg, err := loadConfig(configPath)
		a, id := cfg.Widgets.Immich, r.PathValue("id")
		offered.Lock()
		ok := offered.ids[id]
		offered.Unlock()
		if err != nil || !a.set() || !a.Photos || !ok {
			http.NotFound(w, r)
			return
		}
		passImage(w, r, strings.TrimRight(a.URL, "/")+"/api/assets/"+url.PathEscape(id)+"/thumbnail?size=preview", "x-api-key", a.Key)
	}
}

// passImage fetches an image with the app's key and hands it to the visitor.
func passImage(w http.ResponseWriter, r *http.Request, target, header, value string) {
	req, err := http.NewRequestWithContext(r.Context(), "GET", target, nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if header != "" {
		req.Header.Set(header, value)
	}
	res, err := apiClient.Do(req)
	if err != nil {
		if r.Context().Err() == nil { // not just a visitor who left
			log.Printf("image: %v", err)
		}
		http.Error(w, "unavailable", http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	kind := res.Header.Get("Content-Type")
	// Raster images only: an SVG or HTML answer must not run on this origin.
	if res.StatusCode != http.StatusOK || !strings.HasPrefix(kind, "image/") || strings.Contains(kind, "svg") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", kind)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	io.Copy(w, io.LimitReader(res.Body, 8<<20))
}
